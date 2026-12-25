# Project: SolvioAI — KITO AI Agent Harness (Go + Google ADK Go v1.11.0)

## Architecture

Solvio.AI is a B2B furniture after-sales component-resolution platform composed of 3 services:
1. **Frontend** (`faith-prog/solvio-ai`, cloned read-only at `/home/antigravity/solvio-ai`): React 19 + Vite 6 + TypeScript + Tailwind v4 SPA (`WoodCraft` theme). Calls ONLY Core Backend `/api/v1/*` with JWT and polls every 800–2000ms (no SSE/WebSockets).
2. **Core Backend** (`kai-zenn/SolvioAI-Backend`, cloned read-only at `/home/antigravity/SolvioAI-Backend`): NestJS 12 + Prisma 7 + PostgreSQL modular monolith. Sole owner of DB, deterministic warranty/inventory/slot rules, RBAC, approvals, reservations/bookings, independent verification, audit logs, and evidence binaries.
3. **AI Agent Service — KITO** (`daffa-aditya-p/SolvioAI`, **target deliverable of this project**): Stateless **Go + Google ADK Go (`google.golang.org/adk v1.11.0`) + `google.golang.org/genai v1.57.0`** service implementing the single bounded component-resolution agent (`"kito"`), zero DB, zero direct stock/approval/execution mutations, zero CV/OCR, dual static shared-secret auth (`X-Core-Service-Key` inbound, `X-Agent-Service-Key` outbound), dual-target deployment (primary always-on container + Vercel standalone Go adapter), and a clean, secret-free, read-only WoodCraft/KITO operational status console (`web/`, embedded via `go:embed`).

### Data & Control Flow
```text
[Browser: solvio-ai] --(JWT, /api/v1/*, polling)--> [Core Backend: SolvioAI-Backend]
                                                        |                     ^
     POST /internal/v1/agent-runs (X-Core-Service-Key)  |                     | 9 allowlisted endpoints
     { runId, caseId } -> 202 Accepted (immediate)      v                     | (X-Agent-Service-Key)
                                              [KITO Harness: Go + ADK v1.11.0]
                                                        |
                                                        v
                                              [Gemini LLM via model/gemini]
```

### Spec Bug & Live-Backend Reconciliations (Locked Decisions)
1. **ADK Go Version & Toolchain**: `google.golang.org/adk v1.11.0` (v1 import path, **NOT** `/v2`) with `go 1.26.11` and `toolchain go1.26.12` explicitly pinned in `go.mod` so `@vercel/go` never maps `1.26` → `1.26.8`.
2. **ADK Callback Types (Spec Bug Fix)**: `BeforeModelCallback` and `BeforeToolCallback` are imported from **`google.golang.org/adk/agent/llmagent`**, NOT `google.golang.org/adk/agent`.
3. **IterationGuard Budget (Spec Gap G1 Fix)**: Track **model turns** (`BeforeModel`, cap `AGENT_MAX_ITERATIONS=12`) and **tool calls** (`BeforeTool`, cap `AGENT_MAX_TOOL_CALLS=24`) separately in `RunState` so the missing-component replanning golden path never prematurely hits `ErrIterationLimit` before submitting a proposal.
4. **Dual Ownership Resolution (Spec Gap G2 Fix)**: Register all **9 exact `snake_case` ADK tools** via `functiontool.New`, while enforcing state-guarded ownership in `RunState`:
   - Orchestrator owns `RUNNING`, `RUN_STARTED`, automatic `TOOL_CALL_STARTED`/`TOOL_CALL_SUCCEEDED`/`TOOL_CALL_FAILED`, periodic `RUNNING -> RUNNING` heartbeat (every 60s to refresh Core's `lastActivityAt` before the 240s watchdog), and final fallback `NEEDS_MANUAL_REVIEW`/`FAILED`/`RUN_STATUS_CHANGED`.
   - `record_agent_event` tool lets KITO emit semantic domain events (`FACT_IDENTIFIED`, `REPLANNING_STARTED`, `REPLANNING_COMPLETED`, `AGENT_NOTE`).
   - `submit_resolution_proposal` tool validates (`ValidateResolutionProposal`, max 1 corrective model pass on schema error), accepts HTTP **`200` and `201`** (tolerating live backend's `duplicate: bool`), keeps `evidenceIds` order deterministic, enforces `action.quantity <= case.affectedQuantity`, and marks `proposalSubmitted=true` / `terminalStatus="COMPLETED"` so orchestrator never overwrites it.
   - `request_additional_evidence` tool posts to Core and marks `evidenceRequested=true` / `terminalStatus="NEEDS_INPUT"`.
   - `update_agent_run_status` tool restricts LLM-callable statuses to `NEEDS_MANUAL_REVIEW`/`FAILED` (rejecting `QUEUED`/`CANCELLED`, rejecting `COMPLETED` without proposal, rejecting `NEEDS_INPUT` without evidence request).
5. **Live `SolvioAI-Backend` Compatibility**:
   - Outbound dispatch inbound auth uses `X-Core-Service-Key` verified via `crypto/subtle.ConstantTimeCompare` (NO HMAC).
   - Outbound Core API calls use `X-Agent-Service-Key` (NO HMAC, NO evidence binary downloads).
   - `search_inventory` always sends explicit boolean `includeAlternatives` and always filters `candidate.CanFulfill == true` (live backend returns 0-stock warehouses on `includeAlternatives: true`).
   - `search_service_slots` defaults window to `[now, now+45d]` UTC (covers seeded `2027-01-19..23` slots) and defensively filters `availableCapacity > 0`.
   - `evaluate_warranty` treats Core's deterministic result as final authority (handles live `deliveredAt`/`createdAt` rule transparently).
   - All emitted `AgentEvent.details` include `"runId": runID` so `solvio-ai` can discover active runs across reloads, with concise English summaries matching `CaseWorkspacePage.tsx` attention-icon keywords.
6. **Dual-Target Deployment (Addressing Vercel Request Honestly)**:
   - `internal/httpapi` exports pure `NewHandler(...) http.Handler`.
   - **Primary target (100% spec-compliant async `202`)**: `cmd/agent/main.go` + multi-stage `Dockerfile` + `fly.toml` / `railway.json` / Cloud Run (`--no-cpu-throttling`) runbook.
   - **Secondary target (Vercel Standalone Go Server)**: `main.go` (auto-detected by `@vercel/go`, `supportsResponseStreaming: true`, unlike buffering legacy `api/*.go`) + `vercel.json` with explicit `go 1.26.11` / `toolchain go1.26.12`. Clearly documents that Vercel Go has **no `waitUntil()`**, so default `AGENT_EXECUTION_MODE=async` is unsafe on Vercel serverless; an explicit opt-in `AGENT_EXECUTION_MODE=sync` mode (executing within the HTTP request lifecycle under Fluid Compute's 300s/800s limit) is supported strictly for serverless previews when configured intentionally, while production async `202` MUST run on an always-on container host.
7. **Read-Only Ops Status Console (`/web-app-development`)**:
   - Vanilla HTML/CSS/JS embedded via `go:embed` at `GET /` (plus read-only `GET /api/meta` exposing zero secrets, zero PII, zero unauth dispatch).
   - Calm WoodCraft operational palette (`#F1E2CB`, `#FFFAF1`, `#2B1B12`, `#675541`, `#9B3D2E`, `#4C612E`), `Plus Jakarta Sans` + `Georgia`, locked KITO beaver inline SVG (`#B57644`, `#F6E8D5`, `#F5B82E`, `#475569`, `#1E242B`), semantic HTML, single `<h1>`, unique IDs, responsive, zero cliché tropes, zero Tailwind.
8. **Reference Repos Untouched**: `/home/antigravity/solvio-ai` and `/home/antigravity/SolvioAI-Backend` remain clean read-only clones. Exact bugs & integration patches for both repos are documented in `docs/INTEGRATION_GUIDE.md` (Indonesian) + `README.md`.

## Code Layout

```text
/home/antigravity/daffa-aditya-p/SolvioAI/
├── go.mod / go.sum                      # module solvio-agent, go 1.26.11, toolchain go1.26.12, adk v1.11.0
├── main.go                              # Thin Vercel standalone Go server entrypoint (wraps internal/app)
├── cmd/agent/main.go                    # Primary long-running HTTP server entrypoint (SIGINT/SIGTERM, WaitGroup)
├── internal/
│   ├── app/app.go                       # Shared composition root (config, runner bootstrap, httpapi, metrics, shutdown)
│   ├── config/config.go                 # 18 spec env vars + execution mode/max tool calls validation
│   ├── schemas/                         # Wire DTOs, 12 enums, ResolutionProposal + validator/v10 discriminated union
│   │   ├── enums.go
│   │   ├── agent_run.go
│   │   ├── agent_event.go
│   │   ├── proposal.go
│   │   ├── tool_io.go
│   │   └── validate.go
│   ├── coreapi/                         # Single net/http client (10s/3s/7s), typed errors, manual retry (max 2x), redaction
│   │   ├── client.go
│   │   ├── errors.go
│   │   └── retry.go
│   ├── tools/                           # Exact 9 allowlisted ADK functiontool.New definitions + ToolExecutionMu serialization
│   │   ├── registry.go
│   │   ├── case_tools.go
│   │   ├── evidence_tools.go
│   │   ├── warranty_tools.go
│   │   ├── inventory_tools.go
│   │   ├── service_tools.go
│   │   ├── event_tools.go
│   │   ├── proposal_tools.go
│   │   └── status_tools.go
│   ├── agent/                           # Singleton ADK Runner, RunState, IterationGuard, Idempotency, Orchestrator, EventMapper
│   │   ├── prompts.go
│   │   ├── state.go
│   │   ├── idempotency.go
│   │   ├── event_mapper.go
│   │   ├── metrics.go
│   │   ├── adk_runner.go
│   │   └── orchestrator.go
│   ├── httpapi/                         # Pure stdlib http.ServeMux handler (dispatch, health, meta, ops console)
│   │   ├── server.go
│   │   ├── auth_middleware.go
│   │   ├── dispatch_handler.go
│   │   ├── health_handler.go
│   │   └── meta_handler.go
│   └── web/                             # go:embed read-only WoodCraft/KITO ops console (Vanilla HTML/CSS/JS)
│       ├── embed.go
│       └── static/{index.html, styles.css, app.js}
├── contracts/
│   ├── solvio-v1.yaml                   # OpenAPI snapshot (from Backend 43c3e4a)
│   └── README.md                        # Checksums & 3-hunk diff vs Frontend 4097f93 + upload
├── tests/
│   ├── unit/                            # Schema, validator, retry, errors, state, event_mapper, idempotency, prompts
│   ├── integration/                     # Full ADK Runner + fake model.LLM + httptest Core mock (golden paths, race, shutdown)
│   └── e2e/                             # Opaque-box HTTP E2E harness (Tiers 1-4, created by E2E Testing Track)
├── Dockerfile                           # Multi-stage golang:1.26.12-alpine -> static distroless/alpine nonroot
├── .dockerignore
├── vercel.json                          # Vercel standalone Go server configuration + honest async note
├── fly.toml                             # Fly.io always-on container config
├── .env.example                         # All env vars with safe placeholder values
├── Makefile                             # build, test, race, vet, docker-build, e2e targets
├── README.md                            # Clear Indonesian + English quickstart, architecture, deployment matrix
└── docs/
    ├── INTEGRATION_GUIDE.md             # Deep Indonesian guide: repo findings, backend bugs, frontend gaps, patch recipes
    └── ADK_DEPLOYMENT_COMPARISON.md     # ADK Go v1.11 vs v2/Eino/Genkit/go-genai + Vercel vs Fly/Railway/Cloud Run
```

## Feature Inventory

Every Survey feature assigned to a milestone (none unassigned).

| # | Feature | Description | Milestone | Source |
|---|---------|-------------|-----------|--------|
| F1 | Project Skeleton, Go 1.26 & ADK v1.11 Pin | `go.mod` (`go 1.26.11`, `toolchain go1.26.12`, `google.golang.org/adk v1.11.0`, `genai v1.57.0`), `contracts/` snapshot + README diff, `.env.example`, `Makefile` | M1 | AI Spec §3.1-3.2, §17.3; Survey |
| F2 | Config & Fail-Safe Validation | Parse & validate all 18 spec env vars + `AGENT_MAX_TOOL_CALLS` + `AGENT_EXECUTION_MODE` (`async`/`sync`); never log secrets | M1 | AI Spec §18; Explorer |
| F3 | Complete Wire Schemas & 12 Locked Enums | All request/response structs & 12 enums synced 1:1 with `solvio-v1.yaml` and live Backend `43c3e4a` (incl. `duplicate` tolerance, `json.RawMessage` `SupportingFact.Value`) | M1 | AI Spec §9, §15; Backend Spec |
| F4 | Discriminated-Union Proposal Validator | `validator/v10` + JSON raw check + `action.type` peek + cross-field `proposalType == action.type` + `evidenceIds` UUID + `quantity <= affectedQuantity` | M1 | AI Spec §9, §13.3; Backend Repo |
| F5 | `coreapi.Client` (Timeouts & Typed Errors) | Single `net/http.Client` (10s total / 3s dial / 7s header), `X-Agent-Service-Key`, `X-Request-Id`, UUID checks, standard error envelope parsing, 4 typed errors + `IdempotentSuccess` | M2 | AI Spec §10.4.1, §11.1-11.2 |
| F6 | Manual Retry Engine (Transient Only) | Max 2 retries on timeout/reset/`5xx`/`429` honoring `Retry-After` bounded by run deadline; zero retries on 4xx business/validation/security errors; no ADK auto-retry | M2 | AI Spec §3.3.1 #3, §10.4.1 |
| F7 | All 9 Core API Client Methods | Typed wrappers for 6 internal tools + 3 callbacks (`200`/`201` proposal replay tolerance, `200` event replay vs `409 EVENT_ID_CONFLICT`) | M2 | AI Spec §8, §10.2-10.4; Backend Repo |
| F8 | Secret & PII Redaction Helpers | Scrub secrets, API keys, JWTs, customer PII, binary URLs, CoT from logs, `AgentEvent.summary`, and `details` | M2 | AI Spec §4.4, §7.4, §13.2 |
| F9 | Exact 9 ADK `functiontool.New` Tools | `get_case_context`, `get_evidence_status`, `evaluate_warranty`, `search_inventory` (`canFulfill` filter + explicit `includeAlternatives`), `search_service_slots` (`[now, now+45d]` + `capacity>0`), `request_additional_evidence`, `record_agent_event`, `submit_resolution_proposal`, `update_agent_run_status` | M3 | AI Spec §8; Backend Repo |
| F10 | Tool Allowlist & Sequential Execution Guard | Reject unlisted tool calls (log `TOOL_CALL_FAILED`); serialize tool execution via `RunState.ToolExecutionMu`; G2 ownership guards inside lifecycle tools | M3 | AI Spec §7.2, §16; Gap G2 |
| F11 | `RunState` Registry & `IterationGuard` | Thread-safe `sync.Map`/`StateMu` per `runId`/`SessionID`; `llmagent.BeforeModelCallback` (12 model turns) & `BeforeToolCallback` (24 tool calls) returning `ErrIterationLimit` | M3 | AI Spec §3.3, §7.3; Gap G1 |
| F12 | System Prompt & Prompt-Injection Isolation | `prompts.SystemInstruction` + untrusted-data framing for case text/evidence metadata; BOM-only rule; no CV/OCR; no warranty math; English/consistent operational copy | M3 | AI Spec §5.2, §6, §13.1-13.2 |
| F13 | Dispatch Idempotency & Concurrency Limiter | `sync.Map` `LoadOrStore` by `runId` before goroutine (`alreadyRunning: true` no-op); `semaphore.NewWeighted(AGENT_MAX_CONCURRENCY)` | M4 | AI Spec §3.3.1 #1, §14 |
| F14 | Singleton ADK Runner Bootstrap | `gemini.NewModel`, `llmagent.New("kito")`, `session.InMemoryService()`, `runner.New(AutoCreateSession: true)`, `StreamingModeNone`, injectable `model.LLM` factory for clean unit/integration testing | M4 | AI Spec §3.3, §7.1 |
| F15 | Orchestrator & Adaptive Workflow Engine | 180s `context.WithTimeout`, `RUNNING` + `RUN_STARTED`, periodic 60s `RUNNING` heartbeat, `MISSING_COMPONENT` intra-run replanning, `DAMAGED_COMPONENT` evidence gate & technician/stock fallback, ambiguous → `NEEDS_MANUAL_REVIEW`, 1 corrective proposal retry, timeout ≠ zero stock, stale policy = new run only | M4 | AI Spec §5, §6, §14, §20 |
| F16 | ADK Event Mapper & Telemetry Sanitizer | Map `*session.Event` to 11 canonical `AgentEventType`s; always attach `metadata.runId`; never emit raw ADK events or hidden CoT | M4 | AI Spec §3.3.1 #4, §7.4, §12 |
| F17 | Pure `httpapi` Dispatch & Auth Middleware | `POST /internal/v1/agent-runs` with constant-time `X-Core-Service-Key`, UUID validation, immediate `202` async (or opt-in `sync`), `503` when unready, standard JSON error envelope | M5 | AI Spec §10.1, §14 |
| F18 | Health Endpoints & Aggregate Metrics | `GET /health/live` (`200`), `GET /health/ready` (`200`/`503`, no secrets), `GET /api/meta` (public aggregate run counters & non-secret config summary) | M5 | AI Spec §10.1; Survey |
| F19 | Dual-Target Entrypoints & Graceful Shutdown | `cmd/agent/main.go` (`SIGINT`/`SIGTERM`, `sync.WaitGroup`, `AGENT_SHUTDOWN_TIMEOUT_SECONDS=10`) + root `main.go` Vercel standalone Go server | M5 | AI Spec §14; Vercel Survey |
| F20 | Read-Only WoodCraft/KITO Ops Console (`web/`) | Vanilla HTML/CSS/JS embedded via `go:embed` at `GET /` honoring `web-app-development/SKILL.md` & locked KITO mascot colors; live polling of `/health/ready` & `/api/meta`, tool allowlist & deployment matrix view | M5 | ORIGINAL_REQUEST; SKILL.md |
| F21 | Container, Vercel, Fly.io Configs & Docs | Multi-stage `Dockerfile`, `.dockerignore`, `vercel.json`, `fly.toml`, `README.md`, `docs/INTEGRATION_GUIDE.md` (deep study of both repos + backend bug list + frontend gap list + Indonesia guide), `docs/ADK_DEPLOYMENT_COMPARISON.md` | M6 | ORIGINAL_REQUEST; Survey |
| F22 | Opaque-Box E2E Test Suite (Tiers 1–4) | Independent HTTP/contract/workflow/boundary/pairwise/real-world scenario suite against running compiled binary + mock Core + fake LLM test harness (`TEST_INFRA.md` → `TEST_READY.md`) | E2E | Project Pattern Dual Track |
| F23 | Final Milestone: E2E Pass + Tier 5 Hardening | Pass 100% of Tiers 1–4 E2E tests, then white-box adversarial Tier 5 hardening + whole-project Forensic Audit | M7 | Project Pattern Final |

*(Note: Frontend `solvio-ai` edits & Backend `agent-bridge` TS/NestJS PR are NOT performed against the cloned reference repos; they are thoroughly documented with exact file:line patches in `docs/INTEGRATION_GUIDE.md` per F21.)*

## Milestones

| # | Name | Scope | Dependencies | Status |
|---|------|-------|-------------|--------|
| M0 | Toolchain Preflight | Verify Go `1.26.12` / Docker `golang:1.26.12-alpine` + `proxy.golang.org` reachability | none | DONE (userspace Go `1.26.12` at `/home/antigravity/.local/go1.26.12/bin/go`, `adk@v1.11.0` cached in `/go/pkg/mod`, `golang:1.26.12-alpine` pulled) |
| M1 | Foundation, Config, Contracts & Schemas | F1, F2, F3, F4 (`go.mod`, `contracts/`, `internal/config`, `internal/schemas`, unit tests) | M0 | IN_PROGRESS (`sub_orch_m1_m2`) |
| M2 | Core API Client, Retry & Redaction | F5, F6, F7, F8 (`internal/coreapi`, redaction helpers, unit + `httptest` tests) | M1 | IN_PROGRESS (`sub_orch_m1_m2`) |
| M3 | ADK Tools, RunState, IterationGuard & Prompts | F9, F10, F11, F12 (`internal/tools`, `internal/agent/{prompts,state}.go`, unit tests) | M2 | PLANNED |
| M4 | ADK Runner, Orchestrator, EventMapper & Idempotency | F13, F14, F15, F16 (`internal/agent/{idempotency,event_mapper,metrics,adk_runner,orchestrator}.go`, unit + integration tests w/ fake `model.LLM`) | M3 | PLANNED |
| M5 | HTTP API, Dual-Target Entrypoints & Ops Console | F17, F18, F19, F20 (`internal/httpapi`, `internal/app`, `internal/web`, `cmd/agent/main.go`, `main.go`) | M4 | PLANNED |
| M6 | Deployment Artifacts & Comprehensive Docs | F21 (`Dockerfile`, `.dockerignore`, `vercel.json`, `fly.toml`, `README.md`, `docs/INTEGRATION_GUIDE.md`, `docs/ADK_DEPLOYMENT_COMPARISON.md`) | M5 | PLANNED |
| E2E | E2E Testing Track (`TEST_INFRA.md` → `TEST_READY.md`) | F22 (opaque-box Tiers 1–4 test runner & cases via Node 22 `node:test`) | M0 (interfaces locked) | IN_PROGRESS (`sub_orch_e2e`) |
| M7 | Final Milestone (Tiers 1–4 Pass + Tier 5 Hardening) | F23 (pass 100% E2E + adversarial hardening + whole-project audit) | M6, E2E | PLANNED |

## Interface Contracts

### Toolchain Contract (from M0)
- **Primary local Go toolchain** (`go build`, `go vet`, `go test -race ./...`): `export PATH="/home/antigravity/.local/go1.26.12/bin:$PATH"` (`gcc 13.3.0`, `CGO_ENABLED=1`, `GOMODCACHE=/go/pkg/mod`, `google.golang.org/adk@v1.11.0` pre-cached).
- **Static container build toolchain**: `golang:1.26.12-alpine` (`CGO_ENABLED=0`, no `gcc` — do not use for `-race`).
- **Optional `GEMINI_BASE_URL` env var**: Default empty (connects to official Google Gemini API). When non-empty, passed via `genai.ClientConfig{APIKey: cfg.GeminiAPIKey, HTTPOptions: genai.HTTPOptions{BaseURL: cfg.GeminiBaseURL}}` for proxies/gateways and genuine opaque-box E2E wire-protocol testing against the compiled `solvio-agent` binary (still requires non-empty `GEMINI_API_KEY`; zero fake/mock LLM logic inside production code).
- **Note on `AGENT_EXECUTION_MODE`**: Default `async` (100% spec-compliant immediate `202` + detached goroutine). Explicit opt-in `sync` runs inline within HTTP request lifecycle (for serverless previews with Fluid Compute 300s/800s maxDuration when intentionally configured), returning `200 { accepted, runId, alreadyRunning: false, status }`.

### Core Backend (`SolvioAI-Backend`) ↔ KITO Harness (`solvio-agent`)
- **Inbound Dispatch (`Core → Agent`)**:
  - `POST /internal/v1/agent-runs`
  - Auth: `X-Core-Service-Key: <CORE_TO_AGENT_SHARED_SECRET>` (constant-time compare; missing/wrong → `401 INVALID_SERVICE_KEY`)
  - Body: `{ "runId": "<uuid>", "caseId": "<uuid>" }` (invalid → `400 VALIDATION_ERROR`)
  - Unready (missing Gemini key / runner not initialized): `503 SERVICE_UNAVAILABLE`
  - Response (async default): `202 { "accepted": true, "runId": "<uuid>", "alreadyRunning": <bool> }`
  - Response (opt-in `AGENT_EXECUTION_MODE=sync` only): runs inline under `runCtx`, returns `200 { "accepted": true, "runId": "<uuid>", "alreadyRunning": false, "status": "<terminal>" }`
- **Outbound Core Tools (`Agent → Core`)**, all with `X-Agent-Service-Key: <AGENT_TO_CORE_SHARED_SECRET>`:
  1. `GET /internal/v1/agent-tools/cases/{caseId}/context` → `CaseContext` (PII-free)
  2. `GET /internal/v1/agent-tools/cases/{caseId}/evidence-status` → `EvidenceStatusResponse`
  3. `POST /internal/v1/agent-tools/warranty/evaluate` `{ caseId }` → `WarrantyEvaluateResponse`
  4. `POST /internal/v1/agent-tools/inventory/search` `{ caseId, componentId, quantity, preferredWarehouseId?, includeAlternatives }` → `InventorySearchResponse` (client filters `canFulfill == true`)
  5. `POST /internal/v1/agent-tools/service-slots/search` `{ caseId, serviceAreaCode, fromDate, toDate, skillCode? }` → `ServiceSlotSearchResponse` (default `[now, now+45d]`; filter `availableCapacity > 0`)
  6. `POST /internal/v1/agent-tools/cases/{caseId}/evidence-requests` `{ requestType, messageForCustomerService }` → `200 { recorded, caseStatus, requestedEvidenceType }` (sets Core Run → `NEEDS_INPUT`)
- **Outbound Core Callbacks (`Agent → Core`)**, all with `X-Agent-Service-Key`:
  7. `POST /internal/v1/agent-runs/{runId}/events` `{ eventId, eventType, toolName?, summary, details? }` → `200 AgentEvent` (conflict → `409 EVENT_ID_CONFLICT`)
  8. `POST /internal/v1/agent-runs/{runId}/proposals` `ProposalSubmitRequest` → **`200` OR `201`** `ProposalDetail` (tolerates `duplicate?: bool`; conflict → `409 PROPOSAL_ALREADY_EXISTS`; sets Core Run → `COMPLETED`)
  9. `PATCH /internal/v1/agent-runs/{runId}/status` `{ status, failureCode?, failureMessage? }` → `200 AgentRunSummary` (only `RUNNING|COMPLETED|NEEDS_INPUT|NEEDS_MANUAL_REVIEW|FAILED`; `RUNNING->RUNNING` refreshes `lastActivityAt`)
- **Error Envelope**: `{ "error": { "code": "<ErrorCode>", "message": "<string>", "details": [{ "field"?: "<string>", "message": "<string>" }], "requestId": "<uuid>" } }`
- **Public Ops Endpoints (Zero Secrets, Zero PII)**:
  - `GET /health/live` → `200 { "status": "ok" }`
  - `GET /health/ready` → `200 { "status": "ready", ... }` or `503 { "status": "not_ready", "missing": [...] }`
  - `GET /api/meta` → `200` non-secret runtime metadata, tool catalog, aggregate counters
  - `GET /` → embedded WoodCraft/KITO read-only status console

### Internal Go Package Interfaces
- `coreapi.Client` interface (implemented by `*coreapi.HTTPClient`, mocked via `httptest.Server` in integration/E2E tests).
- `agent.ModelFactory func(ctx context.Context, cfg config.Config) (adkmodel.LLM, error)` (production uses `gemini.NewModel`; test binary/harness injects deterministic fake `adkmodel.LLM` for zero-API-key offline verification — NEVER as a production fallback!).
- `httpapi.NewHandler(deps httpapi.Dependencies) http.Handler` shared by `cmd/agent/main.go`, `main.go` (Vercel), and `httptest.NewServer`.
