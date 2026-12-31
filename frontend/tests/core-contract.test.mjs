import assert from 'node:assert/strict';
import { after, before, test } from 'node:test';
import { createServer } from 'vite';

let vite;
let createCoreApi;
let views;
let safeReturnTo;
let evidenceImages;
let mockEngine;

before(async () => {
  vite = await createServer({
    configFile: false,
    optimizeDeps: { noDiscovery: true, include: [] },
    server: { middlewareMode: true, ws: false },
  });
  ({ createCoreApi } = await vite.ssrLoadModule('/src/api/core.ts'));
  views = await vite.ssrLoadModule('/src/api/viewModels.ts');
  ({ safeReturnTo } = await vite.ssrLoadModule('/src/utils/returnTo.ts'));
  evidenceImages = await vite.ssrLoadModule('/src/api/evidenceImage.ts');
  ({ mockEngine } = await vite.ssrLoadModule('/src/api/mockEngine.ts'));
});

after(async () => { await vite?.close(); });

const baseUrl = 'http://localhost:3000';
test('login return path stays inside case workspace routes', () => {
  for (const path of ['/cases', '/cases/new', '/cases/case_0102']) assert.equal(safeReturnTo(path), path);
  for (const path of [null, 'https://evil.test', '//evil.test', '/cases/../../evil', '/cases?next=evil', '/login', '/']) {
    assert.equal(safeReturnTo(path), '/cases');
  }
  assert.equal(safeReturnTo('/cases/case_0102', 'live'), '/cases');
  assert.equal(safeReturnTo('/cases/case_0102', 'mock'), '/cases/case_0102');
  assert.equal(
    safeReturnTo('/cases/00000000-0000-4000-8000-000000000002', 'live'),
    '/cases/00000000-0000-4000-8000-000000000002',
  );
  assert.equal(safeReturnTo('/cases/00000000-0000-4000-8000-000000000002', 'mock'), '/cases');
  assert.equal(safeReturnTo('/cases/new', 'live'), '/cases/new');
});
const orderId = '00000000-0000-4000-8000-000000000001';
const caseId = '00000000-0000-4000-8000-000000000002';
const session = { accessToken: 'test-core-token' };
const user = { id: 'u1', email: 'cs@example.test', fullName: 'CS Fixture', role: 'CUSTOMER_SERVICE' };
const json = (data, status = 200) => Response.json(data, { status });

test('login sends JSON without a Bearer token; auth/me uses the restored token', async () => {
  const calls = [];
  const api = createCoreApi(`${baseUrl}/`, async (request) => {
    calls.push(new URL(request.url).pathname);
    assert.equal(request.redirect, 'error');
    if (calls.length === 1) {
      assert.equal(request.method, 'POST');
      assert.equal(request.headers.get('Authorization'), null);
      assert.deepEqual(await request.json(), { email: user.email, password: 'fixture-only' });
      return json({ ...session, user, expiresAt: '2027-01-01T00:00:00.000Z' });
    }
    assert.equal(request.method, 'GET');
    assert.equal(request.headers.get('Authorization'), 'Bearer test-core-token');
    assert.equal(request.headers.get('X-Agent-Service-Key'), null);
    return json(user);
  });
  const loggedIn = await api.login({ email: user.email, password: 'fixture-only' });
  assert.deepEqual(await api.getMe(loggedIn), user);
  assert.deepEqual(calls, ['/api/v1/auth/login', '/api/v1/auth/me']);
});

test('preserves Core error codes, validation details and request ID', async () => {
  const details = [{ field: 'email', message: 'Invalid' }];
  const api = createCoreApi(baseUrl, async () => json({
    error: { code: 'VALIDATION_ERROR', message: 'Invalid request', details, requestId: 'test-id' },
  }, 400));
  await assert.rejects(api.login({ email: '', password: '' }), (error) => {
    assert.equal(error.status, 400);
    assert.equal(error.code, 'VALIDATION_ERROR');
    assert.equal(error.requestId, 'test-id');
    assert.deepEqual(error.details, details);
    return true;
  });
});

test('uses the HTTP 401 fallback when an upstream response has no API envelope', async () => {
  const api = createCoreApi(baseUrl, async () => new Response('Unauthorized', { status: 401 }));
  await assert.rejects(api.getMe(session), { status: 401, code: 'UNAUTHENTICATED' });
});

test('maps Core case pagination and leaves unreturned demo columns absent', async () => {
  const item = { id: 'case-1', caseNumber: 'CASE-1', caseType: 'MISSING_COMPONENT', status: 'OPEN', createdAt: '2026-12-15T00:00:00Z' };
  const api = createCoreApi(baseUrl, async (request) => {
    const url = new URL(request.url);
    assert.equal(url.pathname, '/api/v1/cases');
    assert.equal(url.searchParams.get('status'), 'OPEN');
    assert.equal(url.searchParams.get('q'), 'CASE 1');
    assert.equal(url.searchParams.get('page'), '2');
    assert.equal(request.headers.get('Authorization'), 'Bearer test-core-token');
    return json({ items: [item], page: 2, limit: 5, total: 11, hasNext: true });
  });
  const result = views.toCasePage(await api.listCases(session, { status: 'OPEN', q: ' CASE 1 ', page: 2, limit: 5 }));
  assert.deepEqual(result, { items: [item], page: 2, limit: 5, totalItems: 11, totalPages: 3, hasNext: true });
  assert.equal(result.items[0].affectedQuantity, undefined);
});

test('search sends only nonblank trimmed terms and order detail does not invent stock', async () => {
  const calls = [];
  const order = { id: orderId, orderNumber: 'ORD-1', customerName: 'Fixture', purchasedAt: '2026-12-15T00:00:00Z' };
  const api = createCoreApi(baseUrl, async (request) => {
    const url = new URL(request.url);
    calls.push(url.pathname);
    if (calls.length === 1) {
      assert.equal(url.searchParams.get('query'), 'ORD 1');
      return json([{ ...order, itemCount: 1 }]);
    }
    return json({
      ...order,
      serviceAreaCode: 'TEST',
      items: [{ id: 'i1', quantity: 2, product: { sku: 'P1', name: 'Desk' }, components: [
        { id: 'c1', sku: 'C1', name: 'Hinge', quantityPerProduct: 4, requiresTechnician: true },
      ] }],
    });
  });
  assert.deepEqual(await api.searchOrders(session, '  '), []);
  assert.equal(views.toOrderSummary((await api.searchOrders(session, ' ORD 1 '))[0]).customerCompany, 'Fixture');
  const detail = views.toOrderDetail(await api.getOrderDetail(session, order.id));
  assert.deepEqual(calls, ['/api/v1/orders', `/api/v1/orders/${orderId}`]);
  assert.equal(detail.items[0].bomComponents[0].warehouseStockTotal, undefined);
  assert.equal(detail.items[0].bomComponents[0].replaceability, 'TECHNICIAN_REQUIRED');
});

test('creates a case and retrieves detail over the public Core routes', async () => {
  const body = { orderId, orderItemId: '00000000-0000-4000-8000-000000000003', caseType: 'MISSING_COMPONENT', affectedQuantity: 1, description: 'Hinge missing', componentId: null };
  const detail = {
    id: caseId, caseNumber: 'CASE-1', caseType: body.caseType, status: 'OPEN',
    description: body.description, affectedQuantity: body.affectedQuantity,
    order: { id: body.orderId, orderNumber: 'ORD-1', purchasedAt: '2026-12-15T00:00:00Z', customerName: 'Fixture', itemCount: 1 },
    orderItem: { id: body.orderItemId }, requestedEvidenceType: null, evidences: [], createdAt: '2026-12-15T00:00:00Z',
  };
  const api = createCoreApi(baseUrl, async (request) => {
    const url = new URL(request.url);
    assert.equal(request.headers.get('Authorization'), 'Bearer test-core-token');
    if (request.method === 'POST') {
      assert.equal(url.pathname, '/api/v1/cases');
      assert.deepEqual(await request.json(), body);
      return json(detail, 201);
    }
    assert.equal(url.pathname, `/api/v1/cases/${caseId}`);
    return json(detail);
  });
  assert.equal((await api.createCase(session, body)).id, caseId);
  assert.equal((await api.getCase(session, caseId)).caseNumber, 'CASE-1');
});

test('rejects invalid live resource IDs before sending requests', async () => {
  const api = createCoreApi(baseUrl, async () => assert.fail('No HTTP request expected'));
  await assert.rejects(api.getCase(session, 'CASE-2026-0102'), { status: 400, code: 'VALIDATION_ERROR' });
  await assert.rejects(api.getOrderDetail(session, ''), { status: 400, code: 'VALIDATION_ERROR' });
});

const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2ioAAAAASUVORK5CYII=', 'base64');

test('evidence validation checks header bytes, MIME and size', async () => {
  const { validateEvidenceImage, MAX_UPLOAD_BYTES } = evidenceImages;
  await validateEvidenceImage(new Blob([png], { type: 'image/png' }));
  await assert.rejects(validateEvidenceImage(new Blob(['not an image'], { type: 'image/png' })), { status: 415 });
  await assert.rejects(validateEvidenceImage(new Blob([png], { type: 'image/jpeg' })), { status: 415 });
  await assert.rejects(validateEvidenceImage(new Blob([new Uint8Array(MAX_UPLOAD_BYTES + 1)], { type: 'image/png' })), { status: 413 });
});

test('restores only an image matching its stored type and size', async () => {
  const { readStoredEvidenceImage } = evidenceImages;
  const stored = `data:image/png;base64,${png.toString('base64')}`;
  const image = await readStoredEvidenceImage(stored, 'image/png', png.length);
  assert.deepEqual(Buffer.from(await image.arrayBuffer()), png);
  assert.equal(await readStoredEvidenceImage(stored, 'image/png', png.length + 1), null);
  assert.equal(await readStoredEvidenceImage(stored, 'image/jpeg', png.length), null);
  assert.equal(await readStoredEvidenceImage('', 'image/png', png.length), null);
});

test('demo preview checks case ownership and does not fabricate missing uploads', async (t) => {
  const storage = () => {
    const entries = new Map();
    return {
      getItem: (key) => entries.get(key) ?? null,
      setItem: (key, value) => entries.set(key, value),
    };
  };
  const original = ['localStorage', 'sessionStorage'].map((key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)]);
  for (const [key] of original) Object.defineProperty(globalThis, key, { value: storage(), configurable: true });
  t.after(() => {
    for (const [key, descriptor] of original) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else delete globalThis[key];
    }
  });
  const demo = { ...session, user, expiresAt: '2099-01-01T00:00:00Z' };
  await mockEngine.resetDemoData();
  const seedCase = await mockEngine.getCaseDetail(demo, 'case_0102');
  const seedId = seedCase.evidences[0].id;
  assert.equal((await mockEngine.fetchEvidenceBlob(demo, seedCase.id, seedId)).type, 'image/svg+xml');
  await assert.rejects(mockEngine.fetchEvidenceBlob(demo, 'case_0104', seedId), { status: 404 });
  const db = JSON.parse(localStorage.getItem('solvio_mock_db_v1'));
  db.cases.find((c) => c.id === seedCase.id).evidences.push({ id: 'missing-photo', mimeType: 'image/png', sizeBytes: png.length });
  localStorage.setItem('solvio_mock_db_v1', JSON.stringify(db));
  await assert.rejects(mockEngine.fetchEvidenceBlob(demo, seedCase.id, 'missing-photo'), { status: 404 });
});

test('live Core workspace methods hit public OpenAPI endpoints and adapt without inventing stock', async () => {
  const runId = '00000000-0000-4000-8000-000000000004';
  const evidenceId = '00000000-0000-4000-8000-000000000005';
  const proposalId = '00000000-0000-4000-8000-000000000006';
  const actionId = '00000000-0000-4000-8000-000000000007';
  const compId = '00000000-0000-4000-8000-000000000008';
  const whId = '00000000-0000-4000-8000-000000000009';

  const seen = [];
  const api = createCoreApi(baseUrl, async (request) => {
    const url = new URL(request.url);
    seen.push(`${request.method} ${url.pathname}`);
    assert.equal(request.headers.get('Authorization'), 'Bearer test-core-token');

    if (request.method === 'POST' && url.pathname === `/api/v1/cases/${caseId}/evidences`) {
      const form = await request.formData();
      assert.equal(form.get('evidenceType'), 'DAMAGE_PHOTO');
      assert.ok(form.get('file'));
      return json({ id: evidenceId, caseId, evidenceType: 'DAMAGE_PHOTO', originalFileName: 'photo.png', mimeType: 'image/png', fileSizeBytes: png.length, uploadedAt: '2026-12-29T00:00:00Z' }, 201);
    }
    if (request.method === 'GET' && url.pathname === `/api/v1/evidences/${evidenceId}`) {
      return new Response(png, { status: 200, headers: { 'Content-Type': 'image/png' } });
    }
    if (request.method === 'POST' && url.pathname === `/api/v1/cases/${caseId}/agent-runs`) {
      return json({ runId, caseId, status: 'QUEUED', accepted: true, createdAt: '2026-12-29T00:00:00Z' }, 202);
    }
    if (request.method === 'GET' && url.pathname === `/api/v1/agent-runs/${runId}`) {
      return json({ id: runId, caseId, status: 'COMPLETED', startedAt: '2026-12-29T00:00:01Z', finishedAt: '2026-12-29T00:00:05Z', failureCode: null, failureMessage: null, createdAt: '2026-12-29T00:00:00Z' });
    }
    if (request.method === 'POST' && url.pathname === `/api/v1/proposals/${proposalId}/approve`) {
      assert.deepEqual(await request.json(), {});
      return json({ proposalStatus: 'EXECUTED', caseStatus: 'ACTION_IN_PROGRESS', actionId });
    }
    if (request.method === 'POST' && url.pathname === `/api/v1/proposals/${proposalId}/reject`) {
      assert.deepEqual(await request.json(), { reason: 'Stock mismatch' });
      return json({
        id: proposalId, caseId, agentRunId: runId, proposalType: 'SHIP_REPLACEMENT_COMPONENT', status: 'REJECTED',
        summary: 'Ship hinge', rationale: 'In warranty', supportingFacts: [{ key: 'Stock', value: 4, source: 'Core' }],
        action: { type: 'SHIP_REPLACEMENT_COMPONENT', componentId: compId, componentName: 'Hinge', quantity: 1, sourceWarehouseId: whId, warehouseName: 'WH-JKT-01', quantityAvailable: 4 },
        customerMessageDraft: null, createdAt: '2026-12-29T00:00:00Z',
      });
    }
    if (request.method === 'POST' && url.pathname === `/api/v1/actions/${actionId}/mark-completed`) {
      return json({
        id: actionId, caseId, proposalId, actionType: 'SHIP_REPLACEMENT_COMPONENT', status: 'COMPLETED', executedAt: '2026-12-29T00:00:06Z', completedAt: '2026-12-29T00:00:08Z',
        replacementRequest: { id: 'req-1', status: 'DELIVERED', componentId: compId, warehouseId: whId, quantity: 1 },
        serviceBooking: null,
      });
    }
    if (request.method === 'POST' && url.pathname === `/api/v1/cases/${caseId}/close`) {
      return json({
        id: caseId, caseNumber: 'CASE-1', caseType: 'MISSING_COMPONENT', status: 'CLOSED', description: 'Hinge missing', affectedQuantity: 1,
        order: { id: orderId, orderNumber: 'ORD-1', purchasedAt: '2026-12-15T00:00:00Z', customerName: 'Fixture', itemCount: 1 },
        orderItem: { id: 'oi-1', quantity: 1, product: { id: 'p-1', sku: 'P1', name: 'Desk', category: 'Office' }, components: [{ id: compId, sku: 'C1', name: 'Hinge', quantityPerProduct: 2, requiresTechnician: false }] },
        evidences: [], createdAt: '2026-12-15T00:00:00Z', requestedEvidenceType: null,
      });
    }
    throw new Error(`Unexpected call: ${request.method} ${url.pathname}`);
  });

  const ev = await api.uploadEvidence(session, caseId, new Blob([png], { type: 'image/png' }), 'DAMAGE_PHOTO');
  assert.equal(ev.id, evidenceId);
  const downloaded = await api.downloadEvidence(session, evidenceId);
  assert.deepEqual(Buffer.from(await downloaded.arrayBuffer()), png);
  const started = await api.startAgentRun(session, caseId);
  assert.equal(started.runId, runId);
  const runSummary = await api.getAgentRun(session, runId);
  assert.equal(runSummary.status, 'COMPLETED');
  const approved = await api.approveProposal(session, proposalId);
  assert.equal(approved.actionId, actionId);
  const rejected = await api.rejectProposal(session, proposalId, '  Stock mismatch  ');
  assert.equal(rejected.status, 'REJECTED');
  const completed = await api.markActionCompleted(session, actionId);
  assert.equal(completed.status, 'COMPLETED');
  const closed = await api.closeCase(session, caseId);
  assert.equal(closed.status, 'CLOSED');

  const workspace = views.toCaseDetailWorkspace(
    closed,
    [{ id: 't1', type: 'AGENT_EVENT', subType: 'RUN_STARTED', occurredAt: '2026-12-29T00:00:01Z', title: 'RUN_STARTED', summary: 'Started', actorType: 'AI_AGENT', actorName: 'KITO', metadata: { runId } }],
    [rejected],
    [completed],
    runSummary,
  );
  assert.equal(views.extractLatestRunIdFromTimeline([{ id: 't1', type: 'AGENT_EVENT', occurredAt: '2026-12-29T00:00:01Z', title: 'RUN_STARTED', actorType: 'AI_AGENT', metadata: { runId } }]), runId);
  assert.equal(workspace.latestRun?.id, runId);
  assert.equal(workspace.order.items[0].bomComponents[0].warehouseStockTotal, undefined);
  assert.equal(workspace.proposal?.supportingFacts[0], 'Stock: 4 (Core)');
  assert.equal(workspace.resolutionAction?.replacementRequest?.componentName, 'Hinge');
  assert.equal(workspace.resolutionAction?.replacementRequest?.warehouseName, 'WH-JKT-01');
  assert.equal(seen.length, 8);
});

test('createCase forwards Idempotency-Key header only when provided', async () => {
  const seenKeys = [];
  const body = {
    orderId,
    orderItemId: '00000000-0000-4000-8000-000000000003',
    caseType: 'MISSING_COMPONENT',
    affectedQuantity: 1,
    description: 'Missing screw kit',
    componentId: null,
  };
  const detail = {
    id: caseId,
    caseNumber: 'CASE-IDEM-1',
    caseType: body.caseType,
    status: 'OPEN',
    description: body.description,
    affectedQuantity: body.affectedQuantity,
    order: { id: body.orderId, orderNumber: 'ORD-1', purchasedAt: '2026-12-15T00:00:00Z', customerName: 'Fixture', itemCount: 1 },
    orderItem: { id: body.orderItemId },
    requestedEvidenceType: null,
    evidences: [],
    createdAt: '2026-12-15T00:00:00Z',
  };
  const api = createCoreApi(baseUrl, async (request) => {
    seenKeys.push(request.headers.get('Idempotency-Key'));
    return json(detail, 201);
  });

  await api.createCase(session, body);
  await api.createCase(session, body, { idempotencyKey: 'idem-key-123' });
  assert.deepEqual(seenKeys, [null, 'idem-key-123']);
});

test('interrupted Live submissions survive edits and reloads until acknowledged', async (t) => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'sessionStorage');
  const entries = new Map();
  Object.defineProperty(globalThis, 'sessionStorage', {
    configurable: true,
    value: {
      getItem: (key) => entries.get(key) ?? null,
      setItem: (key, value) => entries.set(key, value),
      removeItem: (key) => entries.delete(key),
    },
  });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, 'sessionStorage', original);
    else delete globalThis.sessionStorage;
  });
  const { submitLiveCase } = await vite.ssrLoadModule('/src/api/caseSubmission.ts');
  const draft = {
    orderId,
    orderItemId: 'item-1',
    caseType: 'MISSING_COMPONENT',
    componentId: null,
    affectedQuantity: 1,
    description: 'Missing handle',
  };
  let interruptedKey;
  await assert.rejects(submitLiveCase(user.id, draft, async (key) => {
    interruptedKey = key;
    assert.ok([...entries.values()].includes(key));
    throw new TypeError('Failed to fetch');
  }), /Failed to fetch/);
  assert.ok(!JSON.stringify([...entries]).includes(draft.description));
  const reloaded = await vite.ssrLoadModule('/src/api/caseSubmission.ts?after-reload');
  const echo = async (key) => key;
  assert.notEqual(await reloaded.submitLiveCase('other-user', draft, echo), interruptedKey);
  assert.notEqual(await reloaded.submitLiveCase(user.id, { ...draft, affectedQuantity: 2 }, echo), interruptedKey);
  assert.equal(await reloaded.submitLiveCase(user.id, { ...draft, description: ' Missing handle ' }, echo), interruptedKey);
  assert.equal(entries.size, 0);
  assert.notEqual(await reloaded.submitLiveCase(user.id, draft, echo), interruptedKey);
});

test('demo uploadEvidence enforces required evidence gate and persists blobs in localStorage for cross-tab reads', async (t) => {
  const makeStorage = () => {
    const entries = new Map();
    return {
      getItem: (key) => entries.get(key) ?? null,
      setItem: (key, value) => entries.set(key, value),
      removeItem: (key) => entries.delete(key),
      key: (i) => Array.from(entries.keys())[i] ?? null,
      get length() { return entries.size; },
    };
  };
  const local = makeStorage();
  const sessionA = makeStorage();
  let pauseRead;
  const original = ['localStorage', 'sessionStorage', 'FileReader'].map((key) => [
    key,
    Object.getOwnPropertyDescriptor(globalThis, key),
  ]);
  Object.defineProperty(globalThis, 'localStorage', { value: local, configurable: true });
  Object.defineProperty(globalThis, 'sessionStorage', { value: sessionA, configurable: true });
  Object.defineProperty(globalThis, 'FileReader', {
    configurable: true,
    value: class FakeFileReader {
      onload = null;
      onerror = null;
      result = null;
      readAsDataURL(blob) {
        if (pauseRead) {
          const pause = pauseRead;
          pauseRead = undefined;
          pause(() => this.readAsDataURL(blob));
          return;
        }
        blob.arrayBuffer().then((buf) => {
          this.result = `data:${blob.type};base64,${Buffer.from(buf).toString('base64')}`;
          this.onload?.();
        }, () => this.onerror?.());
      }
    },
  });
  t.after(() => {
    for (const [key, descriptor] of original) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else delete globalThis[key];
    }
  });

  const demo = { ...session, user, expiresAt: '2099-01-01T00:00:00Z' };
  const labelFile = new File([png], 'label.png', { type: 'image/png' });
  const uploadedLabel = await mockEngine.uploadEvidence(demo, 'case_0103', labelFile, 'ORDER_LABEL', 'box label');
  const afterWrongType = await mockEngine.getCaseDetail(demo, 'case_0103');
  assert.equal(afterWrongType.status, 'WAITING_FOR_EVIDENCE');
  assert.equal(afterWrongType.requestedEvidenceType, 'DAMAGE_PHOTO');

  // A second tab has its own sessionStorage and shares localStorage.
  const sessionB = makeStorage();
  Object.defineProperty(globalThis, 'sessionStorage', { value: sessionB, configurable: true });
  const fetched = await mockEngine.fetchEvidenceBlob(demo, 'case_0103', uploadedLabel.id);
  assert.deepEqual(Buffer.from(await fetched.arrayBuffer()), png);
  assert.equal(local.getItem(`solvio_mock_ev_blob_${uploadedLabel.id}`) !== null, true);

  // Reload the module to simulate a new page.
  const freshEngine = (await vite.ssrLoadModule('/src/api/mockEngine.ts?fresh=1')).mockEngine;
  const fetchedCrossTab = await freshEngine.fetchEvidenceBlob(demo, 'case_0103', uploadedLabel.id);
  assert.deepEqual(Buffer.from(await fetchedCrossTab.arrayBuffer()), png);

  // Uploading the required DAMAGE_PHOTO reopens the case to OPEN
  const damageFile = new File([png], 'damage.png', { type: 'image/png' });
  await mockEngine.uploadEvidence(demo, 'case_0103', damageFile, 'DAMAGE_PHOTO', 'crack');
  const afterRequiredType = await mockEngine.getCaseDetail(demo, 'case_0103');
  assert.equal(afterRequiredType.status, 'OPEN');
  assert.equal(afterRequiredType.requestedEvidenceType, null);

  await t.test('a slow read cannot overwrite another tab’s completed upload', async () => {
    await mockEngine.resetDemoData();
    const reading = new Promise((resolve) => { pauseRead = resolve; });
    const pending = mockEngine.uploadEvidence(demo, 'case_0103', labelFile, 'ORDER_LABEL', '');
    const resume = await reading;
    const damage = await freshEngine.uploadEvidence(demo, 'case_0103', damageFile, 'DAMAGE_PHOTO', '');
    resume();
    const label = await pending;
    const result = await freshEngine.getCaseDetail(demo, 'case_0103');
    assert.equal(result.status, 'OPEN');
    assert.ok(result.evidences.some((item) => item.id === damage.id));
    assert.ok(result.evidences.some((item) => item.id === label.id));
    assert.equal(result.timeline.filter((e) => e.eventType === 'CASE_READY_FOR_REINVESTIGATION').length, 1);
  });

  await t.test('reset invalidates an unfinished read and removes old images', async () => {
    const reading = new Promise((resolve) => { pauseRead = resolve; });
    const pending = mockEngine.uploadEvidence(demo, 'case_0103', damageFile, 'DAMAGE_PHOTO', '');
    const resume = await reading;
    await freshEngine.resetDemoData();
    resume();
    await assert.rejects(pending, { status: 409, code: 'CASE_INVALID_STATE' });
    assert.equal(local.length, 1);
    assert.equal((await mockEngine.getCaseDetail(demo, 'case_0103')).status, 'WAITING_FOR_EVIDENCE');
  });

  await t.test('failed metadata storage removes orphaned photo and keeps the request open', async () => {
    const setItem = local.setItem;
    local.setItem = (key, value) => {
      if (key === 'solvio_mock_db_v1') throw new Error('Quota exceeded');
      setItem(key, value);
    };
    await assert.rejects(mockEngine.uploadEvidence(demo, 'case_0103', damageFile, 'DAMAGE_PHOTO', ''), /storage/i);
    assert.equal(local.length, 1);
    assert.equal((await mockEngine.getCaseDetail(demo, 'case_0103')).status, 'WAITING_FOR_EVIDENCE');
  });
});
