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

## Included Patches & Vercel Adaptations in This Monorepo

- **`backend/`**:
  - Vercel Fluid Compute + NestJS native support (`backend/vercel.json`, `attachDatabasePool(pool)` for `pg.Pool`).
  - HTTP `202` dispatch with `@vercel/functions` `waitUntil()` + `X-Solvio-Hold-Stream: true` so `POST /api/v1/cases/:caseId/agent-runs` still returns `202` immediately while the Go agent finishes asynchronously inside Fluid Compute (`300s` Hobby / `800s` Pro), plus interruption cleanup if a stream resets prematurely.
  - Private Vercel Blob storage (`access: 'private'`, auto-enabled when Blob store / `BLOB_READ_WRITE_TOKEN` is linked, binary stays behind JWT `GET /api/v1/evidences/:evidenceId`), with `/tmp/solvio-evidence` fallback on `VERCEL=1` when unlinked.
  - Internal `@Cron` skipped on `VERCEL=1` in favor of lazy stale-run reaping (`240s`) on run/case endpoints + protected `GET /internal/v1/cron/reap-stale-runs`.
  - Fixed `validatePositiveIntegerEnv` regex (`/^\d+$/`), `rejectProposal` `STALE` guard, `@Roles(UserRole.SUPERVISOR)` on `closeCase`, and `dispatchToAgent` failure race.
- **`frontend/`**:
  - Wired full **Live Core Mode** for `/cases/:caseId` (`CaseWorkspacePage` connected to all 17 public Core OpenAPI routes: investigations, polling, evidence upload/download, proposals, approvals/rejections, fulfillment completion, close case) while preserving demo mock mode.
  - Added `frontend/vercel.json` SPA rewrite (`/(.*) -> /index.html`), CSS rail fix, BOM keyword matching, and English UI labels.
- **`agent/`**:
  - Go `1.26` + Google ADK Go `v1.11.0` with HTTP `202` streaming keepalive hold (`AGENT_HOLD_STREAM`, auto-enabled on `VERCEL=1` in `async` mode or via `X-Solvio-Hold-Stream: true`) while preserving immediate `202` response + background goroutine, 9 allowlisted tools, 12 iterations, and 180s budget.
  - Multi-provider primary rotation (`gemini-1` → `groq` → `gemini-2`, sticky per run) with cooldowns and emergency-only fallback to NVIDIA NIM (`nvidia/nemotron-3.5-lightning-30b-a3b`).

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

## Deploy All-on-Vercel (3 Projects from One Repo)

Import `daffa-aditya-p/SolvioAI` into **3 separate Vercel projects** and set **Root Directory** per project:

| Vercel Project | Root Directory | Key Requirements |
| --- | --- | --- |
| **1. `solvio-agent`** | `agent` | Fluid Compute enabled (`agent/vercel.json`). Disable **Deployment Protection** on Production so `solvio-backend` can POST to `/internal/v1/agent-runs`. |
| **2. `solvio-backend`** | `backend` | Connect external PostgreSQL (Neon/Supabase) + Private **Vercel Blob Store**. Run `npx prisma migrate deploy && npx prisma db seed` once against `DATABASE_URL`. Disable **Deployment Protection** on Production so browser CORS & `solvio-agent` callbacks work. |
| **3. `solvio-frontend`** | `frontend` | Set `VITE_API_BASE_URL=https://<your-backend>.vercel.app`. Sign in choosing **Live Core**. |

> **Vercel Hobby Limits & Security:**
> - Keep `CORS_ORIGINS` set to your exact `https://<your-frontend>.vercel.app` URL (no `*`, no trailing slash).
> - Vercel Function request body limit is `4.5 MB` on Hobby (keep live evidence uploads `<= 4.5 MB` when deploying on Vercel Hobby).
> - Cloud Run (`--no-cpu-throttling`) via `agent/Dockerfile` and `backend/Dockerfile` also remains 100% supported.
> - **Never commit `.env` files or real API keys.** Configure secrets in Vercel Environment Variables / Secret Manager.

See detailed guides:
- [`agent/docs/DEPLOY_VERCEL_CLOUDRUN.md`](./agent/docs/DEPLOY_VERCEL_CLOUDRUN.md)
- [`agent/README.md`](./agent/README.md) · [`backend/README.md`](./backend/README.md) · [`frontend/README.md`](./frontend/README.md)
