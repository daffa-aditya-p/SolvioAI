# Solvio.AI — KITO AI Agent Harness (`solvio-agent`)

Service AI Agent **stateless** untuk platform after-sales furnitur modular B2B **Solvio.AI**, dibangun dengan **Go `1.26.11+` (`toolchain go1.26.12`) + Google ADK Go (`google.golang.org/adk v1.11.0`) + Gemini (`google.golang.org/genai v1.57.0`)**.

> **Status Kesesuaian Spec**: Mengikuti `README.md`, `AI-AGENT-TECH-SPEC.md`, `CORE-BACKEND-TECH-SPEC.md`, `FRONTEND-TECH-SPEC.md`, dan sinkron dengan live repo [`faith-prog/solvio-ai`](https://github.com/faith-prog/solvio-ai) (`4097f93`) serta [`kai-zenn/SolvioAI-Backend`](https://github.com/kai-zenn/SolvioAI-Backend) (`43c3e4a`). Kedua repo referensi dibiarkan utuh (*read-only*); patch dan temuan bug keduanya didokumentasikan lengkap di [`docs/INTEGRATION_GUIDE.md`](docs/INTEGRATION_GUIDE.md).

---

## Ringkasan Arsitektur

```text
[Browser: solvio-ai] --(JWT, /api/v1/*, polling)--> [Core Backend: SolvioAI-Backend]
                                                        |                     ^
   POST /internal/v1/agent-runs (X-Core-Service-Key)    |                     | 9 allowlisted endpoints
   { runId, caseId } -> 202 Accepted (immediate)        v                     | (X-Agent-Service-Key)
                                              [KITO Harness: solvio-agent]
                                              (Go + ADK v1.11.0, stateless)
                                                        |
                                                        v
                                              [Gemini via model/gemini]
```

### Prinsip & Batasan Wajib
- **Single bounded agent (`kito`)**: Bukan chatbot bebas, bukan multi-agent, tanpa CV/OCR, tanpa database, tanpa Redis/Kafka/queue eksternal.
- **Tepat 9 tools allowlisted (`snake_case`)**:
  1. `get_case_context` — konteks bebas PII, BOM aktif, metadata bukti.
  2. `get_evidence_status` — gate bukti (`DAMAGED_COMPONENT` wajib `DAMAGE_PHOTO`).
  3. `evaluate_warranty` — otoritas final garansi ada di Core Backend.
  4. `search_inventory` — kirim `includeAlternatives` eksplisit; filter defensif `canFulfill == true`.
  5. `search_service_slots` — window default `[now, now+45d]` UTC (mencakup seed slot `19–23 Jan 2027`); filter `availableCapacity > 0`.
  6. `request_additional_evidence` — meminta bukti ke CS → run menjadi `NEEDS_INPUT`, case `WAITING_FOR_EVIDENCE`.
  7. `record_agent_event` — event semantik (`FACT_IDENTIFIED`, `REPLANNING_STARTED`, `REPLANNING_COMPLETED`, `AGENT_NOTE`).
  8. `submit_resolution_proposal` — validasi ketat `validator/v10` + discriminator + exact-key + `RunState` guard + max 1 *corrective pass*; menerima HTTP `200`/`201` (toleran field `duplicate: bool`) → run menjadi `COMPLETED`, case `AWAITING_APPROVAL`.
  9. `update_agent_run_status` — eskalasi LLM dibatasi ke `NEEDS_MANUAL_REVIEW` atau `FAILED` (tidak boleh `QUEUED`, `CANCELLED`, `RUNNING`, atau `COMPLETED`/`NEEDS_INPUT` tanpa tool pemiliknya).
- **Guardrail berlapis (di kode Go, bukan cuma prompt)**:
  - **Idempotency dispatch** (`sync.Map` `LoadOrStore` per `runId` sebelum spawn goroutine).
  - **Concurrency limiter** (`semaphore.NewWeighted(AGENT_MAX_CONCURRENCY)`).
  - **Budget terpisah** (`AGENT_MAX_ITERATIONS=12` model turns, `AGENT_MAX_TOOL_CALLS=24` tool calls) agar *replanning* tidak berhenti prematur.
  - **Serialisasi tool per run** (`RunState.ToolExecutionMu`) karena ADK v1.11 menjalankan multi-tool secara paralel.
  - **Anti-prompt-injection & cross-case guard**: menolak tool di luar allowlist (mencatat `TOOL_CALL_FAILED`) dan menolak `caseId`/`runId` berbeda dari run aktif.
  - **Hard deadline `180s`** vs **Core watchdog `240s`**, ditambah **heartbeat `RUNNING -> RUNNING` setiap `60s`** yang berhenti sinkron sebelum callback final.
  - **Manual retry saja** di `coreapi.Client` (max 2x untuk timeout/reset/`429`/`5xx`, menghormati `Retry-After`; nol retry untuk `4xx` bisnis/validasi/keamanan).
  - **Redaksi otomatis** untuk API key, JWT, Bearer token, shared secret, email, nomor telepon, kunci CoT (`thought`, `rawPrompt`, dsb.), dan URL storage.
  - **Read-only Ops Console** (`GET /` + `GET /api/meta`): Vanilla HTML/CSS/JS tema WoodCraft/KITO yang di-embed dengan `go:embed`, tanpa rahasia, tanpa PII, tanpa unauthenticated dispatch.

---

## Struktur Proyek

```text
├── cmd/agent/main.go               # Entrypoint utama container (async 202 + SIGINT/SIGTERM drain)
├── main.go                         # Entrypoint Vercel Standalone Go Server (lihat catatan Vercel!)
├── internal/
│   ├── app/app.go                  # Composition root bersama
│   ├── config/config.go            # 18 env spec + AGENT_MAX_TOOL_CALLS + AGENT_EXECUTION_MODE + GEMINI_BASE_URL
│   ├── schemas/                    # Wire DTOs, 12 enum, 29 ErrorCode, strict discriminated-union validator
│   ├── coreapi/                    # Single net/http client (10s/3s/7s), typed errors, manual retry, redaction
│   ├── tools/                      # Tepat 9 ADK functiontool.New + BOM/evidence/warranty/warehouse/slot guards
│   ├── agent/                      # Prompts, RunState, IterationGuard, Idempotency, Metrics, EventMapper, Runner, Orchestrator
│   ├── httpapi/                    # Pure http.ServeMux handler (dispatch, health, meta, ops console)
│   └── web/                        # Embedded WoodCraft/KITO read-only status console
├── contracts/                      # Snapshot solvio-v1.yaml + catatan diff OpenAPI & quirk live backend
├── tests/
│   ├── unit/                       # Unit tests (config, schemas, coreapi, redact, tools, agent, httpapi)
│   ├── integration/                # Full ADK Runner + fake model.LLM + httptest Core mock
│   └── e2e/                        # Opaque-box HTTP E2E harness (Node 22 stdlib, zero npm deps)
├── Dockerfile                      # Multi-stage golang:1.26.12-alpine -> alpine:3.21 non-root
├── fly.toml                        # Always-on container config (rekomendasi utama)
├── vercel.json                     # Vercel Standalone Go config (baca batasan async di bawah)
└── docs/
    ├── INTEGRATION_GUIDE.md        # Temuan mendalam backend/frontend, daftar bug & patch recipe
    └── ADK_DEPLOYMENT_COMPARISON.md# Perbandingan ADK Go v1.11 vs alternatif & Vercel vs container
```

---

## Konfigurasi Environment (`.env.example`)

Salin `.env.example` menjadi `.env` (jangan pernah commit `.env`):

```bash
cp .env.example .env
```

Variabel wajib untuk status `ready`:
- `GEMINI_API_KEY` — API key Google Gemini (jangan isi placeholder `replace_me`).
- `GEMINI_MODEL` — ID model Gemini aktif (mis. `gemini-2.5-flash`).
- `AGENT_TO_CORE_SHARED_SECRET` — secret outbound (`X-Agent-Service-Key`), harus sama dengan milik Core Backend.
- `CORE_TO_AGENT_SHARED_SECRET` — secret inbound (`X-Core-Service-Key`), harus sama dengan milik Core Backend (berbeda dari `AGENT_TO_CORE_SHARED_SECRET`).
- `CORE_BACKEND_BASE_URL` — origin Core Backend **tanpa** suffix `/api/v1` (mis. `http://localhost:3000`).

> Tanpa API key pun server tetap bisa menyala dengan aman: `GET /health/live` mengembalikan `200`, `GET /health/ready` mengembalikan `503` berisi daftar variabel yang belum diisi (tanpa membocorkan nilai rahasia), `POST /internal/v1/agent-runs` menolak dengan `503` (setelah lolos `X-Core-Service-Key`), dan `GET /` menampilkan ops console status konfigurasi.

---

## Menjalankan Secara Lokal

Prasyarat: **Go `1.26.11+`** (teruji dengan `go1.26.12`) dan **Node.js `22+`** (hanya untuk menjalankan suite E2E opsional).

```bash
# 1. Build & cek statis
make build
make vet

# 2. Unit + integration tests dengan race detector
make race

# 3. Build Docker image
make docker-build

# 4. Jalankan server lokal
set -a && source .env && set +a
./bin/solvio-agent
# Ops Console: http://localhost:8000/
# Health:      http://localhost:8000/health/live | /health/ready
# Telemetry:   http://localhost:8000/api/meta

# 5. Opaque-box E2E tests (memakai binary terkompilasi + mock wire-protocol HTTP)
SOLVIO_AGENT_BIN=$PWD/bin/solvio-agent make e2e
```

---

## Dual-Target Deployment (Penting soal Vercel!)

| Target | Entrypoint | Async `202`? | Rekomendasi |
|---|---|---|---|
| **Fly.io / Railway / VPS / Cloud Run** (`--no-cpu-throttling`) | `cmd/agent/main.go` + `Dockerfile` | **YA (penuh)** | **Wajib untuk produksi** — mendukung goroutine `180s`, `sync.Map` idempotency, heartbeat `60s`, dan graceful `SIGTERM` drain. |
| **Vercel Standalone Go Server** | `main.go` + `vercel.json` | **TIDAK** | Vercel Go **tidak memiliki `waitUntil()`**; goroutine setelah response `202` akan dibekukan/dimatikan. Pakai Vercel hanya untuk ops console/health check, atau set eksplisit `AGENT_EXECUTION_MODE=sync` untuk preview di bawah batas Fluid Compute (`300s` Hobby / `800s` Pro). |

Detail lengkap alasan teknis & perbandingan framework Go AI ada di [`docs/ADK_DEPLOYMENT_COMPARISON.md`](docs/ADK_DEPLOYMENT_COMPARISON.md).

---

## Keterkaitan dengan Frontend & Backend

- **Frontend (`faith-prog/solvio-ai`)** TIDAK pernah memanggil service ini langsung. Browser hanya memanggil Core Backend (`/api/v1/*`) dengan JWT dan melakukan polling `800–900ms`.
- **Core Backend (`kai-zenn/SolvioAI-Backend`)** men-dispatch `POST ${AGENT_SERVICE_BASE_URL}/internal/v1/agent-runs` dengan header `X-Core-Service-Key` dan wajib menerima HTTP `202` (< 5 detik).
- **Perilaku stale proposal (terkunci)**: Jika approval mendeteksi stok/slot basi, Core menandai proposal `STALE`, case kembali `OPEN`, dan mengembalikan `409 PROPOSAL_STALE`. Run lama tetap `COMPLETED`. CS memulai `runId` baru secara eksplisit (tidak ada resume run lama atau auto-dispatch).
- **Daftar bug backend & gap frontend beserta patch recipe**: baca [`docs/INTEGRATION_GUIDE.md`](docs/INTEGRATION_GUIDE.md).
