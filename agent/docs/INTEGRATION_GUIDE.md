# Panduan Integrasi Mendalam — Solvio.AI (`solvio-ai` ↔ `SolvioAI-Backend` ↔ `solvio-agent`)

Dokumen ini merangkum hasil audit *read-only* terhadap kedua repo referensi dan 6 dokumen spesifikasi (`README.md`, `SolvioAI_Project_Brief.md`, `CORE-BACKEND-TECH-SPEC.md`, `AI-AGENT-TECH-SPEC.md`, `FRONTEND-TECH-SPEC.md`, `solvio-v1.yaml`).

- Frontend referensi: `https://github.com/faith-prog/solvio-ai` (`4097f9383713b7af9dc9155b0714c958dc33ab5f`) — **tidak dimodifikasi**.
- Backend referensi: `https://github.com/kai-zenn/SolvioAI-Backend` (`43c3e4a13ee14f8e6b9b29a22cc45e8b15a312c2`) — **tidak dimodifikasi**.

---

## 1. Perbedaan OpenAPI (`solvio-v1.yaml`)

Snapshot aktif di `contracts/solvio-v1.yaml` disalin persis dari `SolvioAI-Backend/contracts/openapi/solvio-v1.yaml` (`43c3e4a`). Ada **3 perbedaan** dibanding salinan frontend (`4097f93`) dan file lampiran:

| # | Lokasi | Backend YAML (`43c3e4a`) | Frontend / Upload YAML | Perilaku Live Backend |
|---|---|---|---|---|
| 1 | `POST /api/v1/cases/{caseId}/agent-runs` sukses | `202` | `201` | **`202`** (`agent-runs.controller.ts:30`) |
| 2 | `POST /api/v1/cases/{caseId}/agent-runs` gagal dispatch | `422` | `502` | **`422`** (`agent-runs.service.ts:256`) |
| 3 | `POST /api/v1/proposals/{proposalId}/approve` `reason.maxLength` | `1000` | `500` | **`500`** (`approve-proposal.dto.ts:8`) |

**Rekomendasi**: Selaraskan kedua YAML ke `202`, `422` (atau `502` bila tim memutuskan sesuai spec awal), dan `maxLength: 500` agar sama dengan DTO live backend, lalu jalankan `npm run api:types` di repo frontend.

---

## 2. Daftar Bug & Quirk di `SolvioAI-Backend` (`43c3e4a`)

### Bug Kritis / Tinggi (Perlu PR di Repo Backend)
1. **Production startup blocker — `src/config/configuration.ts:23`**:
   - Kode saat ini: `if (!raw || !/^\d$/.test(raw))` (kurang `+`!).
   - Dampak: Saat `NODE_ENV=production`, nilai multi-digit seperti `PORT=3000`, `AGENT_RUN_STALE_SECONDS=240`, `MAX_EVIDENCE_SIZE_BYTES=10485760`, dll. akan melempar error saat startup.
   - Fix: ubah regex menjadi `/^\d+$/`.
2. **`rejectProposal` tidak mengecek `proposal.status === 'PENDING_APPROVAL'` — `src/modules/proposals/proposals.service.ts:746-774`**:
   - Dampak: Menolak proposal `STALE` di case yang sudah punya proposal baru `PENDING_APPROVAL` akan berhasil dan membuat proposal baru menjadi orphan; reject ulang mengembalikan `500 INTERNAL_ERROR` (bukan `409 PROPOSAL_ALREADY_DECIDED`).
   - Fix: cek `if (proposal.status !== ProposalStatus.PENDING_APPROVAL) throw ... PROPOSAL_ALREADY_DECIDED`.
3. **`closeCase` tidak dibatasi `@Roles(UserRole.SUPERVISOR)` — `src/modules/cases/cases.controller.ts:21, 41-48`**:
   - Dampak: Akun `CUSTOMER_SERVICE` bisa menutup case, dan case dapat ditutup dari 5 status selain `RESOLVED`.
   - Fix: tambahkan `@Roles(UserRole.SUPERVISOR)` dan perketat transisi status ke `RESOLVED -> CLOSED`.
4. **`dispatchToAgent` catch block menimpa run yang sudah `RUNNING` — `src/modules/agent-runs/agent-runs.service.ts:227-236`**:
   - Dampak: Bila respons `202` dari agent terlambat >5s padahal agent sudah mulai bekerja, Core tetap menandai `FAILED` tanpa lock/status check.
   - Fix: lock `AgentRun` `FOR UPDATE` dan hanya tandai `FAILED` bila status masih `QUEUED`.
5. **Proposal replay selalu HTTP `201` + field `duplicate: bool` — `proposals.controller.ts:30`, `proposals.service.ts:157,400,417`**:
   - *Sudah ditangani toleran di `solvio-agent`*: `coreapi.HTTPClient.SubmitProposal` menerima `200` maupun `201` dan menormalisasi `Duplicate`.
6. **`inventory/search` (`includeAlternatives: true`) ikut mengembalikan gudang stok 0 — `inventory.service.ts:41-75`**:
   - *Sudah ditangani defensif di `solvio-agent`*: tool `search_inventory` selalu memfilter `canFulfill == true && quantityAvailable >= quantity`.
7. **`ingestEvent` tidak mengecek status terminal run — `agent-runs.service.ts:400-455`**:
   - Event masih diterima dan memperbarui `lastActivityAt` bahkan setelah run selesai.
8. **Registrasi controller duplikat — `src/app.module.ts:67`**:
   - `AuthController` dan `OrdersController` didaftarkan ganda di root module dan feature module masing-masing.
9. **`updateStatus` mengizinkan `COMPLETED` tanpa proposal & lock tidak konsisten — `agent-runs.service.ts:497-577`**.
10. **Tidak ada failed-login audit log — `src/modules/auth/auth.service.ts:21-28`**.
11. **`action.quantity > case.affectedQuantity` mengembalikan `400 VALIDATION_ERROR` (bukan `422`)**:
    - *Sudah divalidasi pre-flight di `solvio-agent`*.
12. **`warranty/evaluate` memakai `order.deliveredAt` dan membandingkan `case.createdAt > warrantyEndsAt` — `warranty.service.ts:43-98`**:
    - *Sesuai aturan, `solvio-agent` tidak pernah menghitung ulang garansi dan menganggap keputusan Core final*.
13. **Auth service-to-service menggunakan static shared secret (BUKAN HMAC)**:
    - Inbound Core → Agent: `X-Core-Service-Key` (`CORE_TO_AGENT_SHARED_SECRET`).
    - Outbound Agent → Core: `X-Agent-Service-Key` (`AGENT_TO_CORE_SHARED_SECRET`).
    - Tidak ada endpoint download binary bukti internal (MVP tanpa CV/OCR).
14. **Tidak ada `agent-bridge/` module terpisah** — endpoint sudah ada langsung di `agent-runs/`, `internal-agent-tools/`, dan `proposals/`.

---

## 3. Daftar Gap & Bug Kecil di `solvio-ai` Frontend (`4097f93`)

1. **Baru 7 dari 19 endpoint `/api/v1/` yang terhubung ke live Core** (`auth/login`, `auth/me`, `orders`, `orders/{id}`, `cases` GET/POST, `cases/{id}` read-only). 12 endpoint lainnya masih `requireDemo()` (`src/api/client.ts:68-111`).
2. **Skema `CaseDetail`, `ProposalDetail` (`supportingFacts: object[]`), `TimelineEvent`, `ActionDetail`, `CaseEvidence`, `AgentRunSummary` berbeda dari `mockEngine.ts`** — perlu adapter layer sebelum beralih dari `<LiveCasePage />` ke `<CaseWorkspacePage />`.
3. **Discovery `runId` setelah reload**: Tidak ada `GET /api/v1/cases/{caseId}/agent-runs` dan `CaseDetail` tidak menyertakan `activeRunId`.
   - *Mitigasi dari `solvio-agent`*: setiap `AgentEvent.details` yang dikirim harness ini selalu mencantumkan `"runId": "<uuid>"` agar frontend dapat menemukan run aktif dari `GET /api/v1/cases/{caseId}/timeline` lintas reload.
4. **Regresi CSS hover sidebar — `src/index.css:225`**:
   - Selector `[aria-label='Navigasi utama']` tidak cocok lagi dengan `AppShell.tsx:102` (`aria-label="Main navigation"`).
5. **Bug logika mock — `src/api/mockEngine.ts:663`**:
   - Masih mengecek `'kunci'` padahal `case_0104` sudah berbahasa Inggris (`"lock cylinders and keys"`).
6. **Sisa string Bahasa Indonesia** (commit `4097f93`):
   - `ActivityTimeline.tsx:46,100`, `ContextBomCard.tsx:96`, `EvidenceCard.tsx:72`, `LiveCasePage.tsx:57`, `AuthContext.tsx:140`.
7. **Deployment Vercel frontend**: tambahkan `vercel.json` SPA rewrite `/(.*) -> /index.html` bila deploy React Router `BrowserRouter` di Vercel.
8. **Keyword ikon perhatian (`CaseWorkspacePage.tsx:325`)**:
   - *Sudah kompatibel*: ringkasan event dari `solvio-agent` memakai frasa Bahasa Inggris standar (`out of stock`, `unavailable`, `insufficient`, `additional evidence`, `manual review`, `failed`).

---

## 4. Checklist Menjalankan 3 Service Bersamaan

1. **PostgreSQL + `SolvioAI-Backend` (port `3000`)**:
   - Fix `src/config/configuration.ts:23` jika menjalankan dengan `NODE_ENV=production`.
   - Set `AGENT_SERVICE_BASE_URL=http://localhost:8000` (atau URL deploy container KITO).
   - Set `CORE_TO_AGENT_SHARED_SECRET` dan `AGENT_TO_CORE_SHARED_SECRET` (unik, ≥32 karakter di produksi).
   - Set `CORS_ORIGINS=http://127.0.0.1:5174,http://localhost:5173`.
   - Jalankan `prisma migrate deploy` dan `prisma db seed` (`ORD-DEMO-001..003`, seed slots `19–23 Jan 2027`).
2. **`solvio-agent` (port `8000`)**:
   - Isi `.env` dengan `GEMINI_API_KEY`, `GEMINI_MODEL`, `CORE_BACKEND_BASE_URL=http://localhost:3000`, serta kedua shared secret yang sama.
   - Jalankan `./bin/solvio-agent` (atau `docker run`).
   - Pastikan `GET /health/ready` mengembalikan `200 {"status":"ready",...}`.
3. **`solvio-ai` Frontend (port `5174`)**:
   - Set `VITE_API_BASE_URL=http://localhost:3000`.
   - Login menggunakan `cs@solvio.local` atau `supervisor@solvio.local` (password seed `SolvioDemo123!`).
