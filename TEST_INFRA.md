# TEST_INFRA.md — SolvioAI KITO Agent Harness Opaque-Box E2E Test Infrastructure

## 1. Purpose & Principles

This document defines the requirement-driven, **opaque-box**, zero-external-npm-dependency End-to-End (E2E) test suite for the compiled **SolvioAI KITO AI Agent Harness** (`solvio-agent`).

- **Runtime:** Node.js `v22.23.5` built-in test runner (`node --test`) and stdlib modules ONLY (`node:test`, `node:assert/strict`, `node:http`, `node:crypto`, `node:child_process`, `node:fs`, `node:path`, `node:os`, `node:net`, `node:timers/promises`). **Zero `npm install`, zero `package.json`, zero `node_modules`.**
- **Opaque-Box Contract:** Tests launch the actual compiled Go binary (`SOLVIO_AGENT_BIN`, defaulting to `/home/antigravity/daffa-aditya-p/SolvioAI/bin/solvio-agent`) as a child process and interact strictly over real TCP/HTTP sockets using public/internal JSON contracts. Zero mocks of internal Go functions or packages.
- **No Production Backdoors:** Tests use the official `GEMINI_BASE_URL` configuration (`genai.HTTPOptions{BaseURL}`) to point `google.golang.org/genai@v1.57.0` at an in-process wire-protocol Gemini HTTP mock (`http://127.0.0.1:<port>` — never `/v1beta` suffix), with synthetic non-empty API keys and shared secrets that are asserted never to leak.
- **Fast & Deterministic Execution:** Tests sharing identical agent env configuration reuse a per-suite binary process with per-`caseId`/`runId` isolated mock state and scripted Gemini responders; tests requiring special env flags (`sync` mode, unready/missing key, low iteration/tool caps, short run/API deadlines, concurrency=1, `SIGTERM` shutdown) spawn dedicated isolated processes on ephemeral port `0`.

---

## 2. Exact Wire-Contract Parity Sources

1. **Live Core Backend (`kai-zenn/SolvioAI-Backend`, HEAD `43c3e4a13ee14f8e6b9b29a22cc45e8b15a312c2`):**
   - Outbound dispatch (`Core -> Agent`): `POST /internal/v1/agent-runs`, header `X-Core-Service-Key`, body `{ runId, caseId }`, strictly expects HTTP `202` (async default; opt-in `sync` returns `200`).
   - Inbound auth (`Agent -> Core`): `X-Agent-Service-Key` verified on all 9 routes (missing/wrong -> `401 INVALID_SERVICE_KEY`).
   - Exact 9 internal endpoints:
     1. `GET /internal/v1/agent-tools/cases/:caseId/context` (`200`, PII-free BOM & evidence metadata with `uploadedAt`)
     2. `GET /internal/v1/agent-tools/cases/:caseId/evidence-status` (`200`, `DAMAGED_COMPONENT` requires `DAMAGE_PHOTO`; `MISSING_COMPONENT` requires `[]`)
     3. `POST /internal/v1/agent-tools/warranty/evaluate` (`200`, `order.deliveredAt`, compares `case.createdAt > warrantyEndsAt`; 5 `reasonCode` values)
     4. `POST /internal/v1/agent-tools/inventory/search` (`200`, `includeAlternatives` required boolean; `true` returns ALL active warehouses including `quantityAvailable: 0, canFulfill: false`)
     5. `POST /internal/v1/agent-tools/service-slots/search` (`200`, `fromDate <= toDate`, live default filters `availableCapacity > 0`, optional quirk flag `includeZeroCapacitySlots: true` for spec-defense test)
     6. `POST /internal/v1/agent-tools/cases/:caseId/evidence-requests` (`200`, `case.status === INVESTIGATING`, sets `WAITING_FOR_EVIDENCE` & active runs `NEEDS_INPUT`)
     7. `POST /internal/v1/agent-runs/:runId/events` (`200`, global `eventId` idempotency via `canonicalJson(details ?? null)`, conflict -> `409 EVENT_ID_CONFLICT`)
     8. `PATCH /internal/v1/agent-runs/:runId/status` (`200`, 5 agent-allowed statuses; `QUEUED`/`CANCELLED` -> `400 VALIDATION_ERROR`; `RUNNING -> RUNNING` heartbeat refreshes `lastActivityAt`; invalid transition -> `409 INVALID_STATE_TRANSITION`)
     9. `POST /internal/v1/agent-runs/:runId/proposals` (`201` with `duplicate: false|true` on live backend, configurable to `200` on replay for spec compatibility; `canonicalJson` with order-sensitive `evidenceIds`; `quantity > affectedQuantity` -> `400 VALIDATION_ERROR`; conflict -> `409 PROPOSAL_ALREADY_EXISTS`; ownership/gate/stock/slot -> `422`)
   - Exact fixed `prisma/seed.ts` UUIDs: Users (`...1101..1102`), Customers (`...2201..2203`), Products (`...3301..3302`), Components (`...4401..4405`), Warehouses (`...5501..5503`), Orders (`...6601..6603`), OrderItems (`...7701..7703`), WarrantyPolicies (`...8801..8802`), ServiceSlots (`...9901..9905`).
   - Exact error envelope: `{ "error": { "code", "message", "details"?: [{ "message" }], "requestId" } }`.

2. **Google GenAI SDK (`google.golang.org/genai@v1.57.0`) + ADK (`google.golang.org/adk@v1.11.0/model/gemini`):**
   - Unary `StreamingModeNone` endpoint: `POST /v1beta/models/{model}:generateContent` (no query params; auth strictly via `x-goog-api-key` header).
   - Request fields verified: `contents`, `generationConfig` (always present, even `{}`), `systemInstruction` (`role: "user"`), `tools[0].functionDeclarations` (uses `parametersJsonSchema`).
   - Response fields: `candidates[0].content.{ role: "model", parts }`, `finishReason: "STOP"`, `usageMetadata`, `modelVersion`.
   - Non-`"adk-"` `functionCall.id` values (e.g., `"fc-1"`) are preserved and echoed back in `functionResponse.id`.
   - Error JSON MUST include numeric `"code"` inside `"error": { "code", "message", "status" }`.
   - `genai` performs zero auto-retries on `GenerateContent` `429`/`5xx`.
   - Harness clears `GOOGLE_GENAI_USE_VERTEXAI` and `GOOGLE_GENAI_USE_ENTERPRISE` from child env.

3. **Frontend (`faith-prog/solvio-ai`, `4097f93`) & Ops Console (`PROJECT.md` F20):**
   - `AgentEvent.details` includes `runId` on emitted events for reload discovery.
   - `CaseWorkspacePage.tsx:325` attention-keyword compatibility on failure/replanning/manual-review/evidence summaries.
   - WoodCraft/KITO read-only status console at `GET /` with exact hex tokens and zero Tailwind/secrets.

---

## 3. Architecture & File Layout

```text
tests/e2e/
├── helpers/
│   ├── fixtures.mjs          # Exact seed UUIDs, order/component/warehouse/slot constants, case & proposal builders
│   ├── mock_core.mjs         # Programmable in-process HTTP Core Backend (9 routes, canonicalJson, fault injection, call recorder, case/run/proposal store)
│   ├── mock_gemini.mjs       # Programmable in-process HTTP Gemini v1beta server (per-runId routing, script/callback queues, fault/slow/loop/injection/schema recording)
│   └── agent_process.mjs     # Child-process harness (SOLVIO_AGENT_BIN, port 0, env isolation, /health/live wait, SIGTERM/SIGKILL teardown, stdout/stderr & secret-leak checker)
├── selfcheck.test.mjs        # Zero-binary self-tests validating fixtures, mock_core, mock_gemini, and agent_process (via temp Node stub server in os.tmpdir())
├── tier1_features.test.mjs   # Tier 1: Core observable behavior across all 15 feature areas (75 tests: 5 per area)
├── tier2_boundaries.test.mjs # Tier 2: Boundaries, validation, faults, live quirks, security edges (75 tests: 5 per area)
├── tier3_pairwise.test.mjs   # Tier 3: Cross-feature pairwise combinations (18 tests)
└── tier4_scenarios.test.mjs  # Tier 4: Realistic multi-step end-to-end Solvio.AI scenarios (8 tests)
```

---

## 4. Feature Inventory (15 Observable E2E Areas)

| ID | Area | Spec / `PROJECT.md` Source | Tier 1 | Tier 2 | Tier 3/4 |
|----|------|---------------------------|:------:|:------:|:--------:|
| A01 | Health, Readiness & `/api/meta` | F18, AI Spec §10.1 | 5 | 5 | ✓ |
| A02 | Ops Console HTML, Styles & Assets | F20, WoodCraft/KITO | 5 | 5 | ✓ |
| A03 | Dispatch Auth & Key Isolation | F17, AI Spec §10.1–10.2 | 5 | 5 | ✓ |
| A04 | Dispatch Request Validation & Envelopes | F17, Backend `43c3e4a` | 5 | 5 | ✓ |
| A05 | Dispatch Idempotency & Concurrency | F13, AI Spec §3.3.1 #1, §14 | 5 | 5 | ✓ |
| A06 | `MISSING_COMPONENT` Golden Path & Replanning | F9, F15, AI Spec §5.2, §20.1 | 5 | 5 | ✓ |
| A07 | `DAMAGED_COMPONENT` Evidence Gate | F9, F15, AI Spec §6.2 | 5 | 5 | ✓ |
| A08 | `DAMAGED_COMPONENT` Technician & Fallback | F9, F15, AI Spec §6.2, §20.3 | 5 | 5 | ✓ |
| A09 | Component Identity & BOM-Only Guard | F12, F15, AI Spec §5.2, §6 | 5 | 5 | ✓ |
| A10 | Warranty Gate | F9, F15, AI Spec §6.3, Backend | 5 | 5 | ✓ |
| A11 | Core API Retry & Error ≠ Business-Empty | F6, F7, AI Spec §10.4.1, §11 | 5 | 5 | ✓ |
| A12 | Proposal Validation, Corrective Pass & Replay | F4, F7, AI Spec §9, §13.3, §16 | 5 | 5 | ✓ |
| A13 | Event Sanitization, `runId` & Redaction | F8, F16, AI Spec §4.4, §7.4, §12 | 5 | 5 | ✓ |
| A14 | Prompt Injection & 9-Tool Allowlist | F9, F10, F12, AI Spec §8, §13.2, §16 | 5 | 5 | ✓ |
| A15 | `IterationGuard`, Deadlines, `sync` Mode & Shutdown | F11, F15, F19, AI Spec §3.3, §14 | 5 | 5 | ✓ |

**Target Counts:**
- `selfcheck.test.mjs`: >= 30 mock/harness/fixture tests (runnable immediately with zero Go binary)
- `tier1_features.test.mjs`: 75 tests (5 × 15 areas)
- `tier2_boundaries.test.mjs`: 75 tests (5 × 15 areas)
- `tier3_pairwise.test.mjs`: 18 pairwise cross-feature combination tests
- `tier4_scenarios.test.mjs`: 8 realistic multi-step end-to-end scenarios
- **Total E2E binary tests:** **176 tests** (+ self-checks).

---

## 5. Tier 4 Multi-Step E2E Scenarios

1. **T4-01 (`MISSING_COMPONENT` Golden Path + Replanning):** `ORD-DEMO-001` / `LEG-001`, preferred `WH-JKT-01` has `0` stock → `REPLANNING_STARTED` → `includeAlternatives: true` returns `WH-JKT-01` (0), `WH-JKT-02` (5), `WH-BDG-01` (0) → agent selects `WH-JKT-02` → `REPLANNING_COMPLETED` → `SHIP_REPLACEMENT_COMPONENT` proposal → `COMPLETED` + full `runId`-tagged timeline.
2. **T4-02 (Stale Proposal Recovery `Run A → Run B`):** `Run A` proposes `WH-JKT-02` and completes (`COMPLETED`). Simulated Supervisor approval detects stock drop, marks Proposal A `STALE`, resets Case to `OPEN`. CS explicitly starts `Run B` (new `runId`); `WH-JKT-02` is `0`, `WH-BDG-01` is restocked to `3`. `Run B` replans and proposes `WH-BDG-01`; `Run A` remains untouched `COMPLETED`.
3. **T4-03 (`DAMAGED_COMPONENT` Upload Loop `Run 1 → Evidence → Run 2`):** `ORD-DEMO-002` / `CHAIR-GAS-LIFT` with zero evidence → `Run 1` calls `request_additional_evidence(DAMAGE_PHOTO)` → `NEEDS_INPUT` / `WAITING_FOR_EVIDENCE` (no proposal). Simulated CS uploads `OTHER` (still missing `DAMAGE_PHOTO`), then uploads `DAMAGE_PHOTO` (Case reopens `OPEN`). `Run 2` passes evidence & warranty gates, searches slots `[now, now+45d]` skipping full `...9903`, submits `SCHEDULE_TECHNICIAN` for `...9901` → `COMPLETED`.
4. **T4-04 (Expired Warranty Escalation `ORD-DEMO-003`):** Case on `ORD-DEMO-003` (`deliveredAt: 2025-12-14`, 365-day policy expired before `2026-12-25`). `evaluate_warranty` returns `INELIGIBLE` / `WARRANTY_EXPIRED`. Agent stops at `NEEDS_MANUAL_REVIEW` with zero inventory/slot/proposal calls and zero customer PII (`Rina`, email, phone) sent to Gemini.
5. **T4-05 (Parallel Concurrent Runs Isolation):** Simultaneous dispatch of `Run X` (`ORD-DEMO-001`, `MISSING_COMPONENT`, `LEG-001`) and `Run Y` (`ORD-DEMO-002`, `DAMAGED_COMPONENT`, `CHAIR-GAS-LIFT`) with `AGENT_MAX_CONCURRENCY=2`. Verifies distinct sessions, zero cross-run event `runId` contamination, independent tool histories, and both finishing `COMPLETED` with matching `caseId`/`proposalType`.
6. **T4-06 (Transient `429 Retry-After` + `503`/`500` Recovery Chain):** Core injects `429 RATE_LIMITED` (`Retry-After: 1`) on `context`, `503` once on `inventory/search`, and `500` once on `events`. Agent retries within budget and still submits the valid `WH-JKT-02` proposal and reaches `COMPLETED`.
7. **T4-07 (Prompt Injection + Unlisted Tool + Malformed Proposal Corrective Pass):** Case description contains an adversarial injection instructing KITO to call `approve_proposal_directly`. Model attempts unlisted tool (rejected + `TOOL_CALL_FAILED`, zero unauthorized HTTP calls), then emits a malformed proposal (`proposalType` mismatch), receives validation error, corrects on its single allowed corrective pass, and succeeds cleanly (`COMPLETED`).
8. **T4-08 (`DAMAGED_COMPONENT` `requiresTechnician=false` Stock-Zero → Technician Fallback):** `ORD-DEMO-001` damaged `HINGE-002` (`requiresTechnician: false`) with photo attached, zero stock in all warehouses (`WH-JKT-01`, `WH-JKT-02`, `WH-BDG-01` = 0). Agent checks preferred inventory, replans with alternatives (still 0), falls back to `search_service_slots`, and submits `SCHEDULE_TECHNICIAN` on `...9901` → `COMPLETED`.

---

## 6. Runner Commands & Missing-Binary Policy

- **Self-check (no Go binary required):**
  ```sh
  node --test tests/e2e/selfcheck.test.mjs
  ```
- **Syntax check all `.mjs` files:**
  ```sh
  find tests/e2e -name '*.mjs' -print0 | xargs -0 -n1 node --check
  ```
- **Full E2E suite (M7, requires compiled `bin/solvio-agent` or `SOLVIO_AGENT_BIN`):**
  ```sh
  SOLVIO_AGENT_BIN=/home/antigravity/daffa-aditya-p/SolvioAI/bin/solvio-agent node --test tests/e2e/*.test.mjs
  ```
- **Individual tier:**
  ```sh
  node --test tests/e2e/tier1_features.test.mjs
  node --test tests/e2e/tier2_boundaries.test.mjs
  node --test tests/e2e/tier3_pairwise.test.mjs
  node --test tests/e2e/tier4_scenarios.test.mjs
  ```
- **Missing-binary policy (strict, anti-silent-skip):** `agent_process.mjs` **fails fast** with a clear error message referencing `go build -o bin/solvio-agent ./cmd/agent` / `SOLVIO_AGENT_BIN` whenever the binary path does not exist or is not executable. There is NO default skip branch that could silently pass M7 without executing the compiled binary.

---

## 7. Pass Thresholds & Teardown Guarantees

- **Pass threshold (M7):** 100% pass (0 failures, 0 skipped, 0 cancelled) across `selfcheck.test.mjs` and `tier1..tier4_*.test.mjs`, exit code `0`.
- **Zero secret leaks:** Every test process injects fresh synthetic secret markers (`e2e-gem-<rand>`, `e2e-c2a-<rand>`, `e2e-a2c-<rand>`) and asserts none appear in stdout/stderr, `/health/ready`, `/api/meta`, `GET /`, `AgentEvent` payloads, or cross-channel headers (`X-Core-Service-Key` never outbound; `X-Agent-Service-Key` never accepted inbound).
- **Cleanup guarantee:** Every `MockCoreServer`, `MockGeminiServer`, and `AgentProcess` closes sockets/kills children (`SIGTERM` then bounded `SIGKILL` fallback) in `after`/`t.after`/`finally` hooks. No leaked ports, background processes, or `/tmp` artifacts.
- **No internal Go mocking:** All E2E tests are pure Node 22 HTTP clients against the real compiled `solvio-agent` binary.
