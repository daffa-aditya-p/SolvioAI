# Deploy Guide: Vercel (All-in-One) & Google Cloud Run (`Solvio.AI`)

## Ringkasan Arsitektur Vercel vs Cloud Run

Monorepo ini sekarang mendukung **deploy penuh 3 service di Vercel** **tanpa melanggar PRD / OpenAPI** (tetap 100% kompatibel juga dengan Cloud Run):

- **All-on-Vercel (`frontend` + `backend` + `agent`):**
  1. `backend` (NestJS Native + Fluid Compute `300s`) menerima `POST /api/v1/cases/:caseId/agent-runs`, mengirim `X-Solvio-Hold-Stream: true` ke `agent`, langsung mengembalikan **HTTP `202`** ke frontend, lalu menahan stream response dari Go agent menggunakan `@vercel/functions` `waitUntil()`.
  2. `agent` (`agent/main.go` + Fluid Compute `300s`) tetap memakai `AGENT_EXECUTION_MODE=async`: mem-flush **HTTP `202` JSON** segera lalu men-stream keepalive newline tiap `10s` sampai investigasi ADK (`180s` timeout, `12` iterasi) selesai — sehingga instance Go **tidak dibekukan** sebelum callbacks ke Core tuntas.
  3. Evidence file (`backend`) otomatis memakai **Vercel Blob (`access: 'private'`)** saat store terhubung (hanya `storageKey` + metadata disimpan di DB, akses download tetap wajib JWT via `/api/v1/evidences/:id`), dengan fallback `/tmp` bila Blob belum dipasang.
  4. Stale run (`240s`) dibersihkan secara **lazy reaping** saat read/dispatch + endpoint internal `GET /internal/v1/cron/reap-stale-runs`.
- **Google Cloud Run (`--no-cpu-throttling`):** Tetap didukung penuh lewat `agent/Dockerfile` dan `backend/Dockerfile` bila butuh zero timeout scaling atau upload evidence 10 MB langsung.

---

## 1. Langkah Deploy All-on-Vercel (3 Project dari 1 Repo)

### Prasyarat Database (Wajib Sekali)
Siapkan PostgreSQL managed gratis (misal **Neon** atau **Supabase**), lalu jalankan migrasi & seed dari laptop:
```bash
cd backend
DATABASE_URL="postgresql://USER:PASS@HOST/DB?sslmode=require" npx prisma migrate deploy
DATABASE_URL="postgresql://USER:PASS@HOST/DB?sslmode=require" npx prisma db seed
```

### Project A: `solvio-agent` (Root Directory: `agent`)
1. Import repo `daffa-aditya-p/SolvioAI` di Vercel → **Root Directory = `agent`** (Framework terdeteksi otomatis sebagai `Go`, `agent/vercel.json` mengaktifkan `fluid: true`).
2. Isi Environment Variables (`Settings → Environment Variables`):
   - `APP_ENV=production`
   - `AGENT_EXECUTION_MODE=async`
   - `CORE_BACKEND_BASE_URL=https://<domain-backend>.vercel.app`
   - `CORE_TO_AGENT_SHARED_SECRET` & `AGENT_TO_CORE_SHARED_SECRET` (acak >=32 karakter, **berbeda satu sama lain**)
   - LLM keys (`GEMINI_API_KEY`, `GEMINI_MODEL=gemini-3.5-flash-lite`, `GROQ_API_KEY`, `GROQ_MODEL=qwen/qwen3.8-27b`, `GEMINI_API_KEY_2`, `GEMINI_MODEL_2=gemini-3.5-flash-lite`, `NVIDIA_API_KEY`, `NVIDIA_MODEL=nvidia/nemotron-3.5-lightning-30b-a3b`)
3. **PENTING (`Settings → Deployment Protection`):** Matikan **Vercel Authentication** untuk Production agar `solvio-backend` dapat memanggil `POST /internal/v1/agent-runs`.
4. Verifikasi `curl -fsS https://<domain-agent>.vercel.app/health/ready`.

### Project B: `solvio-backend` (Root Directory: `backend`)
1. Import repo yang sama → **Root Directory = `backend`** (`backend/vercel.json` otomatis menjalankan `npx prisma generate && npm run build`).
2. Hubungkan **Vercel Blob Store** (`Storage → Create → Blob → Private`) ke project `solvio-backend` (otomatis mengisi `BLOB_READ_WRITE_TOKEN`).
3. Isi Environment Variables:
   - `NODE_ENV=production`
   - `DATABASE_URL` (PostgreSQL Neon/Supabase)
   - `JWT_ACCESS_SECRET` (acak >=32 karakter, **unik**)
   - `CORE_TO_AGENT_SHARED_SECRET` & `AGENT_TO_CORE_SHARED_SECRET` (**persis sama** dengan `solvio-agent`)
   - `AGENT_SERVICE_BASE_URL=https://<domain-agent>.vercel.app`
   - `CORS_ORIGINS=https://<domain-frontend>.vercel.app` (tanpa trailing slash, jangan `*`)
   - `EVIDENCE_STORAGE_DRIVER=vercel-blob`
   - `CRON_SECRET` (acak >=32 karakter)
4. **PENTING (`Settings → Deployment Protection`):** Matikan **Vercel Authentication** untuk Production agar preflight CORS dari frontend dan callback dari `solvio-agent` tidak terhadang halaman login Vercel.

### Project C: `solvio-frontend` (Root Directory: `frontend`)
1. Import repo yang sama → **Root Directory = `frontend`**.
2. Set Environment Variable:
   - `VITE_API_BASE_URL=https://<domain-backend>.vercel.app` (tanpa trailing slash).
3. Deploy dan buka URL frontend → Sign In dengan mode **Live Core** (akun seeded ada di `backend/prisma/seed.ts`).

> **Catatan Hobby Plan Vercel:** Batas payload request serverless Vercel Hobby adalah **4.5 MB** (gunakan foto evidence `<= 4.5 MB` di Vercel Hobby, sementara limit validasi backend tetap 10 MB sesuai spec).

---

## 2. Alternatif Google Cloud Run (`--no-cpu-throttling`)

```bash
gcloud run deploy solvio-agent \
  --source ./agent \
  --region asia-southeast2 \
  --allow-unauthenticated \
  --no-cpu-throttling \
  --port 8080 \
  --memory 512Mi \
  --cpu 1 \
  --timeout 300 \
  --max-instances 5
```

> **Wajib `--no-cpu-throttling`** di Cloud Run agar background goroutine investigasi `180s` setelah HTTP `202` tidak dicekik CPU-nya.
