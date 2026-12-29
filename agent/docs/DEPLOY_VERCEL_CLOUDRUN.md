# Deploy Guide: Google Cloud Run vs Vercel (`solvio-agent`)

## Ringkasan Jujur
- **Google Cloud Run (`--no-cpu-throttling`) — DIREKOMENDASIKAN (100% kompatibel produksi):**
  - Mendukung penuh kontrak **`POST /internal/v1/agent-runs` → HTTP `202`**, goroutine latar belakang `180s`, heartbeat `60s`, `sync.Map` idempotency, dan graceful `SIGTERM` drain.
  - Langsung kompatibel dengan `SolvioAI-Backend` (yang mewajibkan status tepat `202` dalam `< 5s`).
- **Vercel Standalone Go (`main.go` + `vercel.json`) — HANYA untuk Ops Console / Preview Sync:**
  - Vercel Go **tidak memiliki `waitUntil()`**: goroutine setelah `202` akan dibekukan/dimatikan.
  - Mode `AGENT_EXECUTION_MODE=sync` mengembalikan HTTP `200` setelah run selesai (`> 5s`), sehingga **tidak kompatibel** dengan `SolvioAI-Backend` saat ini (`agent-runs.service.ts:741-745` mewajibkan `202` dalam `5s`).
  - Pakai Vercel jika hanya menampilkan ops console (`GET /`, `/health/*`, `/api/meta`) atau testing manual `sync`.

---

## 1. Deploy ke Google Cloud Run (Paling Aman & Cepat)

Jalankan dari root repo `daffa-aditya-p/SolvioAI`:

```bash
gcloud run deploy solvio-agent \
  --source . \
  --region asia-southeast2 \
  --allow-unauthenticated \
  --no-cpu-throttling \
  --port 8080 \
  --memory 512Mi \
  --cpu 1 \
  --timeout 300 \
  --max-instances 5 \
  --set-env-vars "APP_ENV=production,HOST=0.0.0.0,AGENT_EXECUTION_MODE=async,GEMINI_MODEL=gemini-2.5-flash,CORE_BACKEND_BASE_URL=https://YOUR-CORE-BACKEND.example.com,AGENT_MAX_ITERATIONS=12,AGENT_MAX_TOOL_CALLS=24,AGENT_RUN_TIMEOUT_SECONDS=180,AGENT_MAX_CONCURRENCY=2,AGENT_SHUTDOWN_TIMEOUT_SECONDS=10" \
  --set-secrets "GEMINI_API_KEY=gemini-api-key:latest,AGENT_TO_CORE_SHARED_SECRET=agent-to-core-secret:latest,CORE_TO_AGENT_SHARED_SECRET=core-to-agent-secret:latest"
```

Atau gunakan manifest deklaratif [`deploy/cloud-run.yaml`](../deploy/cloud-run.yaml) dengan `gcloud run services replace deploy/cloud-run.yaml`.

> **Wajib `--no-cpu-throttling`**! Tanpa flag ini, Cloud Run mencekik CPU setelah HTTP `202` dikirim sehingga investigasi `180s` macet dan di-reap watchdog Core (`240s`).

### Verifikasi setelah deploy
```bash
curl -fsS https://YOUR-CLOUD-RUN-URL/health/live
curl -fsS https://YOUR-CLOUD-RUN-URL/health/ready
```
Set di Core Backend (`SolvioAI-Backend`):
- `AGENT_SERVICE_BASE_URL=https://YOUR-CLOUD-RUN-URL` (tanpa trailing `/`)
- `CORE_TO_AGENT_SHARED_SECRET` & `AGENT_TO_CORE_SHARED_SECRET` (nilai identik & berbeda satu sama lain, minimal 32 karakter).

*(Tip: `min-instances=0` hemat biaya, `min-instances=1` menghilangkan cold start saat Core dispatch timeout 5s.)*

---

## 2. Deploy ke Vercel (Ops Console / Preview Sync)

1. Import repo `https://github.com/daffa-aditya-p/SolvioAI` di Vercel.
2. Framework preset otomatis terdeteksi sebagai **Go** (`main.go` + `go.mod` dengan pin `go 1.26.11` & `toolchain go1.26.12`).
3. Set Environment Variables di Vercel Dashboard:
   - `APP_ENV=production`
   - `AGENT_EXECUTION_MODE=sync` *(jangan `async` di Vercel!)*
   - `GEMINI_API_KEY`, `GEMINI_MODEL`, `CORE_BACKEND_BASE_URL`, `AGENT_TO_CORE_SHARED_SECRET`, `CORE_TO_AGENT_SHARED_SECRET`
4. Atur **Function Max Duration** ke `300` detik di Vercel Project Settings → Functions (Hobby max `300s`, Pro max `800s`).
5. Verifikasi `GET /`, `GET /health/live`, `GET /health/ready`, dan `GET /api/meta`.
