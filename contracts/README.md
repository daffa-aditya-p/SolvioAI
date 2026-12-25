# Contract Snapshot — `solvio-v1.yaml`

This directory holds the synchronized OpenAPI 3.1.0 contract consumed by the Solvio.AI KITO AI Agent Harness (`solvio-agent`).

## Source of Truth & Provenance

| Artifact | Repository / Path | Commit SHA | SHA-256 |
|---|---|---|---|
| **Active snapshot** (`contracts/solvio-v1.yaml`) | `SolvioAI-Backend/contracts/openapi/solvio-v1.yaml` | `43c3e4a13ee14f8e6b9b29a22cc45e8b15a312c2` | `0f5b7e92d8b007122e895ae94a2a0e46e0dad8ea578863c91e1631ae262d136f` |
| Frontend contract copy | `solvio-ai/contracts/solvio-v1.yaml` | `4097f9383713b7af9dc9155b0714c958dc33ab5f` | `af8dc3ceed234d3a8a1742ddfe37698c91255fbdba58bf0cfb8cc3926b38713e` |
| Attached upload | `upload/.../solvio-v1.yaml` | byte-identical to Frontend | `af8dc3ceed234d3a8a1742ddfe37698c91255fbdba58bf0cfb8cc3926b38713e` |

Per `AI-AGENT-TECH-SPEC.md` §0 and §17.3, `SolvioAI-Backend/contracts/openapi/solvio-v1.yaml` is the single source of truth; `contracts/solvio-v1.yaml` is copied byte-for-byte from commit `43c3e4a13ee14f8e6b9b29a22cc45e8b15a312c2`.

## Exact OpenAPI Diffs (Backend vs Frontend / Upload)

Three differences exist between `SolvioAI-Backend/contracts/openapi/solvio-v1.yaml` and `solvio-ai/contracts/solvio-v1.yaml` (which matches the uploaded YAML byte-for-byte):

1. **`POST /api/v1/cases/{caseId}/agent-runs` success status**:
   - Backend YAML: `'202'` (matches live NestJS controller `HttpStatus.ACCEPTED`).
   - Frontend / Upload YAML: `'201'`.
2. **`POST /api/v1/cases/{caseId}/agent-runs` dispatch failure status & `AgentDispatchFailed` response description**:
   - Backend YAML: `'422'` (and `AgentDispatchFailed.description: 422`, matching live service behavior returning `422 AGENT_DISPATCH_FAILED`).
   - Frontend / Upload YAML: `'502'` (and `AgentDispatchFailed.description: 502`).
3. **`POST /api/v1/proposals/{proposalId}/approve` `reason.maxLength`**:
   - Backend YAML: `maxLength: 1000`.
   - Frontend / Upload YAML: `maxLength: 500`.
   - Live Backend DTO (`src/modules/proposals/dto/approve-proposal.dto.ts:8`) actually enforces `@MaxLength(500)`.

## Live Backend Quirks Affecting the Agent Harness

These behaviors were observed directly in `SolvioAI-Backend` at commit `43c3e4a13ee14f8e6b9b29a22cc45e8b15a312c2` and are handled explicitly by `internal/schemas` and `internal/coreapi`:

1. **`POST /internal/v1/agent-runs/:runId/proposals` status code & `duplicate` field**:
   - OpenAPI specifies `201` on creation and `200` on idempotent replay.
   - Live `proposals.controller.ts` lacks `@HttpCode`, so NestJS returns HTTP `201` on both creation and idempotent replay, and `proposals.service.ts` attaches an undocumented boolean `duplicate` field (`true` on replay, `false` on create).
   - **Harness handling**: `coreapi.HTTPClient.SubmitProposal` accepts both `200` and `201`, and normalizes `ProposalDetail.Duplicate` to `true` when either HTTP `200` is returned or `duplicate: true` is present.
2. **`POST /internal/v1/agent-tools/inventory/search` zero-stock candidates**:
   - When `includeAlternatives: true`, the live backend returns zero-stock warehouses alongside fulfillable warehouses.
   - **Harness handling**: `SearchInventory` always sends an explicit boolean `includeAlternatives` (never omitted). Tool wrappers (M3) filter `canFulfill == true` before exposing actionable candidates.
3. **`action.quantity > case.affectedQuantity` status code**:
   - Live `proposals.service.ts:268` rejects `quantity > case.affectedQuantity` with `400 VALIDATION_ERROR` (not `422`).
   - **Harness handling**: `schemas.ValidateResolutionProposal` validates `quantity <= maxAffectedQty` pre-flight when `maxAffectedQty > 0`.
4. **`evidenceIds` omitted from `ProposalDetail` response**:
   - `evidenceIds` is required on `POST /internal/v1/agent-runs/:runId/proposals` and persisted on the proposal row, but omitted from the enriched `ProposalDetail` response schema and live response.
   - **Harness handling**: `ResolutionProposal.EvidenceIDs` omits `omitempty` and is normalized to `[]string{}` when `nil` so `[]` is always sent on the wire; `ProposalDetail` does not expect `evidenceIds` back.
5. **`POST /internal/v1/agent-runs/:runId/events` canonical JSON comparison on `details`**:
   - Live `agent-runs.service.ts:125` compares `canonicalJson(existing.details ?? null) === canonicalJson(dto.details ?? null)`, meaning `{}` and `null` are treated as distinct payloads and trigger `409 EVENT_ID_CONFLICT` if swapped on retry.
   - **Harness handling**: `AgentEventCreate.Details` uses `omitempty` and redaction is deterministic so retries emit identical JSON.
