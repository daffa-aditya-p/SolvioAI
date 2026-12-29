# Evaluasi Framework Go AI Agent & Arsitektur Deployment

## 1. Kenapa `google.golang.org/adk v1.11.0`?

| Kriteria | **ADK Go `v1.11.0`** (dipilih) | ADK Go `v2.11.0` | CloudWeGo Eino `v0.9` | Firebase Genkit Go `v1.15` | Direct `go-genai` |
|---|---|---|---|---|---|
| Sesuai `AI-AGENT-TECH-SPEC.md` | **Ya (dikunci spec)** | Tidak (`/v2` beda path & breaking) | Tidak | Tidak | Tidak |
| Versi Go minimum | `1.26.11` (pin `toolchain go1.26.12`) | `1.26.12` | `1.18–1.24` | `1.25.0` | `1.25.0` |
| Tool calling + `OutputSchema` | Native `functiontool.New` | Native | Bagus | Bagus | Manual loop |
| Callback guardrail | `llmagent.BeforeModelCallback` & `BeforeToolCallback` | Beda signature | Middleware | Hooks | Manual |
| Multi-provider | Gemini + Apigee | + OpenAI & Anthropic | Multi-provider | Multi-provider | Gemini only |
| Ukuran biner & cold start | Sedang (gRPC/OTel/GCP deps) | Sedang | Ringan-sedang | Sedang | **Terkecil** |

**Temuan penting ADK Go `v1.11.0`**:
1. `BeforeModelCallback` dan `BeforeToolCallback` di-export oleh **`google.golang.org/adk/agent/llmagent`**, bukan `google.golang.org/adk/agent` (bug ketikan pada spec).
2. `MaxLLMCalls` bawaan ADK hanya berlaku di Live bidirectional streaming — **tidak berlaku** di `runner.Run` biasa. Karena itu `IterationGuard` kustom wajib dipasang.
3. Error dari `BeforeToolCallback` dikonversi ADK menjadi `functionResponse {"error": ...}` ke model (tidak langsung menghentikan loop). Harness ini menyimpan `abortErr` pada `RunState` dan menghentikannya deterministik di `BeforeModelCallback`.
4. Ketika model mengeluarkan >1 `functionCall` dalam satu turn, ADK mengeksekusinya dalam goroutine paralel (`sync.WaitGroup`). Karena itu `RunState.ToolExecutionMu` wajib untuk serialisasi per run.
5. `Instruction` memproses `{placeholder}` sebagai variabel session state. Harness ini memakai `InstructionProvider` agar teks bebas brace tidak pernah memicu error template.

---

## 2. Mengapa Dual-Target Deployment (Container vs Vercel)?

Permintaan awal menyebut *“mudah di deploy di vercel maybe”*. Setelah audit sumber `@vercel/go` dan dokumentasi resmi Vercel:

- **Vercel Go (`@vercel/go`, Beta)** memiliki dua mode:
  1. **Standalone Go Server** (auto-detect root `main.go`, `cmd/api/main.go`, `cmd/server/main.go`; **`supportsResponseStreaming: true`**).
  2. **Legacy `api/*.go`** (`go-bridge` dengan buffer `bytes.Buffer`, tanpa streaming).
- **Wajib pin patch version Go** (`go 1.26.11` + `toolchain go1.26.12`) di `go.mod`: jika hanya menulis `go 1.26`, `@vercel/go` memetakan ke `1.26.8` yang **tidak bisa** mengompilasi `adk v1.11.0`!
- **Batasan struktural Vercel untuk async `202`**:
  - Vercel Go **tidak memiliki `waitUntil()`**. Goroutine latar belakang yang di-spawn setelah mengembalikan `202 Accepted` akan dibekukan/dimatikan oleh platform saat request selesai.
  - `sync.Map` idempotency dan `semaphore.NewWeighted` bersifat per-instance serverless (tidak terjamin lintas invocation).

### Pilihan Arsitektur yang Diimplementasikan
1. **Utama (Produksi — 100% sesuai spec async `202`)**:
   - `cmd/agent/main.go` + `Dockerfile` + `fly.toml`.
   - Cocok untuk **Fly.io** (`auto_stop_machines = "off"`), **Railway**, **VPS/Docker Compose**, atau **Google Cloud Run** (**wajib `--no-cpu-throttling`** / instance-based billing agar goroutine `180s` tidak dicekik setelah `202`).
2. **Sekunder (Vercel Preview / Ops Console)**:
   - Root `main.go` + `vercel.json` (`framework: "go"`, `maxDuration: 300`).
   - Aman untuk `GET /`, `GET /health/*`, `GET /api/meta`.
   - Untuk eksekusi dispatch di Vercel preview, set eksplisit **`AGENT_EXECUTION_MODE=sync`** (dijalankan inline di dalam lifecycle HTTP request di bawah limit Fluid Compute `300s` Hobby / `800s` Pro). Jangan gunakan `async` di Vercel!
