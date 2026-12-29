# Patch Siap Pakai untuk Repo Teammate (`SolvioAI-Backend` & `solvio-ai`)

Karena repo referensi dipertahankan *read-only*, gunakan patch ringkas ini saat membuat PR di masing-masing repo.

## 1. `kai-zenn/SolvioAI-Backend` (`43c3e4a`)

### A. Production startup blocker — `src/config/configuration.ts:23`
```diff
-  if (!raw || !/^\d$/.test(raw)) {
+  if (!raw || !/^\d+$/.test(raw)) {
```

### B. Guard status pada `rejectProposal` — `src/modules/proposals/proposals.service.ts:756`
```diff
       if (!proposal) {
         throw AppException.notFound('Proposal not found');
       }
+      if (proposal.status !== ProposalStatus.PENDING_APPROVAL) {
+        throw AppException.conflict(
+          ErrorCode.PROPOSAL_ALREADY_DECIDED,
+          `Proposal is not pending approval (${proposal.status})`,
+        );
+      }
```

### C. RBAC `closeCase` — `src/modules/cases/cases.controller.ts:41`
```diff
   @Post(':caseId/close')
+  @Roles(UserRole.SUPERVISOR)
   @HttpCode(HttpStatus.OK)
```

### D. Cegah dispatch timeout menimpa run `RUNNING` — `src/modules/agent-runs/agent-runs.service.ts:227`
```diff
-        await tx.agentRun.update({
-          where: { id: createdRun.id },
+        const updated = await tx.agentRun.updateMany({
+          where: { id: createdRun.id, status: AgentRunStatus.QUEUED },
           data: {
             status: AgentRunStatus.FAILED,
             failureCode: 'DISPATCH_FAILED',
             failureMessage: message,
             finishedAt: now,
             lastActivityAt: now,
           },
         });
+        if (updated.count === 0) return;
```

---

## 2. `faith-prog/solvio-ai` (`4097f93`)

### A. Tambah `vercel.json` di root repo (cegah 404 saat refresh `/cases/:id`)
```json
{
  "rewrites": [{ "source": "/(.*)", "destination": "/index.html" }]
}
```

### B. Fix hover sidebar — `src/index.css:225`
```diff
-  .work-rail nav[aria-label='Navigasi utama'] .work-nav:not([aria-current]):hover { background: rgb(255 226 184 / .12); }
+  .work-rail nav[aria-label='Main navigation'] .work-nav:not([aria-current]):hover { background: rgb(255 226 184 / .12); }
```

### C. Fix keyword mock Inggris — `src/api/mockEngine.ts:663`
```diff
-              target.description.toLowerCase().includes('kunci')
+              /kunci|lock|key/.test(target.description.toLowerCase())
```
