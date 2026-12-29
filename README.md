# Solvio.AI Monorepo

Single repository uniting all three Solvio.AI services (after-sales furniture component resolution with **KITO** AI Agent):

| Folder | Service | Stack | Origin |
| --- | --- | --- | --- |
| [`frontend/`](./frontend) | Operations Workspace UI | React 19 + Vite 6 + TypeScript + Tailwind v4 | Merged from `faith-prog/solvio-ai` (`4097f93` + `vercel.json` SPA rewrite & i18n cleanup) |
| [`backend/`](./backend) | Core API Backend | NestJS 12 + Prisma 7 + PostgreSQL | Merged from `kai-zenn/SolvioAI-Backend` (`43c3e4a` + 4 production bug fixes) |
| [`agent/`](./agent) | KITO AI Agent Harness | Go 1.26 + Google ADK Go `v1.11.0` | `daffa-aditya-p/SolvioAI` (`3ebe191`, multi-provider LLM rotation + emergency NVIDIA NIM fallback) |

## Architecture

```text
frontend/ (React + Vite)
    │  REST API (JWT)
    ▼
backend/ (NestJS Core API + PostgreSQL + Prisma)
    │  POST /internal/v1/agent-runs  (expects HTTP 202 <= 5s)
    ▼
agent/ (Go ADK Harness — KITO)
    ├── Tool callbacks & events back to backend/
    └── Multi-LLM rotation: Gemini 1 -> Groq -> Gemini 2 (+ emergency NVIDIA NIM)
```

## Included Patches in This Monorepo

- **`backend/`**:
  - Fixed `validatePositiveIntegerEnv` regex (`/^\d$/` → `/^\d+$/`) in `src/config/configuration.ts`.
  - Guarded `rejectProposal` against `STALE` and non-`PENDING_APPROVAL` proposals in `src/modules/proposals/proposals.service.ts`.
  - Added `@Roles(UserRole.SUPERVISOR)` to `POST /api/v1/cases/:caseId/close` in `src/modules/cases/cases.controller.ts`.
  - Fixed `dispatchToAgent` catch race with `updateMany({ where: { id, status: QUEUED } })` in `src/modules/agent-runs/agent-runs.service.ts`.
- **`frontend/`**:
  - Added `frontend/vercel.json` SPA rewrite (`/(.*) -> /index.html`).
  - Fixed CSS selector `.work-rail nav[aria-label='Main navigation']` in `src/index.css`.
  - Updated BOM keyword matching (`/kunci|lock|key/`) in `src/api/mockEngine.ts`.
  - Translated remaining Indonesian UI/error labels to English.
- **`agent/`**:
  - Multi-provider primary rotation (`gemini-1` → `groq` → `gemini-2`, sticky per run) with circuit-breaker cooldowns and error detection (`429`, `503`/`529` high demand, `401`/`403`, timeouts, malformed JSON, empty responses).
  - Emergency-only fallback to NVIDIA NIM (`nvidia/nemotron-3.5-lightning-30b-a3b`).

## Quick Start

### 1. Core Backend (`backend/`)
```bash
cd backend
cp .env.example .env
pnpm install
pnpm exec prisma generate
pnpm run start:dev
```

### 2. AI Agent Harness (`agent/`)
```bash
cd agent
cp .env.example .env
# Set at least one LLM provider key (GEMINI_API_KEY / GROQ_API_KEY / GEMINI_API_KEY_2 / NVIDIA_API_KEY)
# plus CORE_BACKEND_BASE_URL, AGENT_TO_CORE_SHARED_SECRET, and CORE_TO_AGENT_SHARED_SECRET.
go test -race ./...
go run ./cmd/agent
```

### 3. Frontend (`frontend/`)
```bash
cd frontend
cp .env.example .env
npm ci
npm run dev
```

## Deployment Notes

Set the **Root Directory** per service when connecting this monorepo to your hosting platform:

- **`frontend/` → Vercel** (Root Directory: `frontend`; SPA rewrite included via `frontend/vercel.json`).
- **`agent/` → Google Cloud Run** (recommended) using `agent/Dockerfile` and `agent/deploy/cloud-run.yaml`. Keep `--no-cpu-throttling` enabled so async `202` background goroutines finish cleanly.
- **`backend/` → Google Cloud Run / container host** using `backend/Dockerfile` (easiest, supports 10 MB uploads & `@Cron` without refactor) or **Vercel** with Root Directory `backend` after migrating evidence storage to object storage (S3/R2), using presigned URLs for >4.5 MB uploads, running `prisma migrate deploy` externally, and replacing `@Cron(EVERY_MINUTE)` with an external scheduler.

> **Security:** Never commit `.env` files or real API keys. Use environment variables / Secret Manager in deployment.

See each service's own README for detailed docs:
- [`agent/README.md`](./agent/README.md) · [`agent/docs/DEPLOY_VERCEL_CLOUDRUN.md`](./agent/docs/DEPLOY_VERCEL_CLOUDRUN.md)
- [`backend/README.md`](./backend/README.md)
- [`frontend/README.md`](./frontend/README.md)
