# AGENT.md — Solvio.AI Monorepo Guide

This file provides essential project context, architecture invariants, local development commands, and deployment rules for AI coding agents working in `SolvioAI`.

## 1. Repository Structure

Solvio.AI is an after-sales modular furniture resolution workspace powered by **KITO** (a bounded AI investigation agent).

| Directory | Service | Stack | Default Local Port |
| --- | --- | --- | --- |
| [`frontend/`](./frontend) | Operations Workspace & Storefront UI | React 19, Vite 6, TypeScript, Tailwind CSS v4 | `http://127.0.0.1:5174` |
| [`backend/`](./backend) | Core API Backend | NestJS 12 (pure ESM), Prisma 7, PostgreSQL | `http://127.0.0.1:3000` |
| [`agent/`](./agent) | KITO AI Agent Harness (`solvio-agent`) | Go 1.26+ (tested Go 1.27), Google ADK Go `v1.11.0`, `genai v1.57.0` | `http://127.0.0.1:8000` |

## 2. System Architecture & Non-Negotiable Boundaries

```text
Browser (frontend)
   │  REST + JWT (/api/v1/*) + polling (800–900ms)
   ▼
Core API (backend — NestJS + PostgreSQL + Vercel Blob)
   │  POST /internal/v1/agent-runs (X-Core-Service-Key, X-Solvio-Hold-Stream: true on Vercel)
   │  Returns HTTP 202 immediately; holds stream inside waitUntil() on Vercel Fluid Compute
   ▼
KITO Agent Harness (agent — Go + ADK, stateless)
   ├── Calls back Core via 9 allowlisted internal tools (X-Agent-Service-Key)
   └── Multi-LLM rotation: gemini-1 -> groq -> gemini-2 (+ emergency nvidia-nim)
```

### Core Invariants
- **Frontend never calls `agent/` directly.** The frontend only requires `VITE_API_BASE_URL` pointing to `backend/`.
- **Core Backend is the sole source of truth** for auth (JWT + `CUSTOMER_SERVICE` / `SUPERVISOR` RBAC), warranty evaluation, stock/slot checks, proposal approval/rejection, fulfillment actions, and audit logs.
- **KITO Agent is single-agent, stateless, and bounded**:
  - Exactly 9 allowlisted `snake_case` tools (`get_case_context`, `get_evidence_status`, `evaluate_warranty`, `search_inventory`, `search_service_slots`, `request_additional_evidence`, `record_agent_event`, `submit_resolution_proposal`, `update_agent_run_status`).
  - Hard caps: `AGENT_MAX_ITERATIONS=12`, `AGENT_MAX_TOOL_CALLS=24`, `AGENT_RUN_TIMEOUT_SECONDS=180` (vs Core watchdog `240s`), `60s` heartbeat.
  - Dual static shared secrets: `CORE_TO_AGENT_SHARED_SECRET` and `AGENT_TO_CORE_SHARED_SECRET` must be distinct (`>= 32` chars) and match between `backend` and `agent`.
- **Stale proposal behavior**: If stock/slot becomes stale on approval, Core marks the proposal `STALE`, returns `409 PROPOSAL_STALE`, and reopens the case (`OPEN`). Operators explicitly start a new `runId`.
- **Evidence handling**:
  - Client-side auto-compression to WebP (`frontend/src/api/evidenceImage.ts`, max `1600px`, quality `0.82`) before upload to stay well within Vercel Hobby's `4.5 MB` request body limit while backend validates up to `10 MB` and checks magic bytes (`JPEG`, `PNG`, `WebP`).
  - Stored in Private Vercel Blob (`access: 'private'`) on Vercel, always served behind JWT `GET /api/v1/evidences/:evidenceId`.
- **NestJS 12 ESM + Vercel compatibility (`backend/`)**:
  - `backend/` is `"type": "module"` (`module: nodenext`). Relative imports must keep `.js` extensions.
  - Avoid CommonJS-only NestJS packages that `require('@nestjs/common')` (fails with `ERR_REQUIRE_ESM` on Vercel Node 24). Rate limiting uses the pure-ESM `RateLimitGuard` (`backend/src/common/guards/rate-limit.guard.ts`).
  - `helmet@9` is imported with ESM/CJS-safe middleware typing in `backend/src/main.ts` to satisfy Vercel's TypeScript builder.
  - Also read `backend/AGENTS.md` for NestJS-specific guidance.

## 3. Local Development & Testing

### Prerequisites & Windows Notes
- Node.js (v24+ recommended for Prisma 7 compatibility), `pnpm`, Go `1.26+`.
- On Windows PowerShell with restricted script execution policy, run `npm.cmd` / `pnpm.cmd` (or `cmd /c "..."`).
- Local PostgreSQL can be started without Docker via Prisma's bundled local Postgres:
  ```bash
  cd backend
  pnpm exec prisma dev -n solvio
  ```

### Running Services Locally
1. **Backend (`backend/`)**:
   ```bash
   cd backend
   pnpm install
   pnpm exec prisma generate
   pnpm exec prisma migrate deploy
   pnpm exec prisma db seed
   pnpm run start:dev
   ```
2. **Agent (`agent/`)**:
   ```bash
   cd agent
   go build -o bin/solvio-agent.exe ./cmd/agent
   # Load agent/.env into process env, then run ./bin/solvio-agent.exe (or `go run ./cmd/agent`)
   ```
3. **Frontend (`frontend/`)**:
   ```bash
   cd frontend
   npm ci
   npm run dev
   ```
   - Supports **Demo data** mode (`mockEngine`, no backend required) and **Live Core** mode (`VITE_API_BASE_URL` in `.env` / `.env.local`).

### Seeded Live Core Accounts (`backend/prisma/seed.ts`)
- Supervisor: `supervisor@solvio.local` / `SolvioDemo123!`
- Customer Service: `cs@solvio.local` / `SolvioDemo123!`

## 4. Verification Commands

| Service | Commands |
| --- | --- |
| `frontend/` | `npm run test:contract && npm run build` (`npm run api:types` after OpenAPI snapshot changes) |
| `backend/` | `pnpm run build && pnpm run test` |
| `agent/` | `go vet ./... && go test ./...` (`go test -race ./...` when CGO/gcc is available) |

## 5. Production Deployment (All-on-Vercel)

Three separate Vercel projects from this monorepo:
- **`solvio-agent`** (`agent/`): Framework `go`, Fluid Compute enabled (`agent/vercel.json`), Deployment Protection **disabled**.
  - Production URL: `https://solvio-agent.vercel.app`
  - Health checks: `/health/live`, `/health/ready`, `/api/meta`
- **`solvio-backend`** (`backend/`): Framework `nestjs`, Node `24.x`, Fluid Compute enabled (`backend/vercel.json`), Deployment Protection **disabled**.
  - Production URL: `https://solvio-backend-one.vercel.app`
  - Connected to Neon PostgreSQL (`solvio-db`, region `sin1`) and Private Vercel Blob Store (`solvio-evidence`, region `sin1`).
  - `CORS_ORIGINS` must list explicit frontend origin(s) without `*` or trailing slashes.
- **`solvio-frontend`** (`frontend/`): Framework `vite`, SPA rewrite in `frontend/vercel.json`.
  - Required env: `VITE_API_BASE_URL=https://solvio-backend-one.vercel.app`.

Detailed deployment instructions live in `agent/docs/DEPLOY_VERCEL_CLOUDRUN.md`.

## 6. Security & Hygiene Rules
- **Never commit `.env`, `.env.local`, `.vercel/`, real API keys, or secrets.**
- Keep `.vercelignore` in `agent/` and `backend/` so local `.env`, `bin/`, and `storage/` are excluded from CLI deploys.
- Do not fabricate upstream contract SHAs or invent inventory/stock numbers in frontend adapters.
