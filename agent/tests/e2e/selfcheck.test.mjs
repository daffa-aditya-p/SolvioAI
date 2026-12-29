import assert from 'node:assert/strict';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { after, describe, it } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import {
  resolveAgentBinary,
  startAgent,
} from './helpers/agent_process.mjs';
import {
  AGENT_ALLOWED_RUN_STATUSES,
  AGENT_EVENT_TYPES,
  AGENT_RUN_STATUSES,
  ALLOWLISTED_TOOLS,
  BOM,
  CASE_STATUSES,
  CASE_TYPES,
  COMPONENTS,
  CUSTOMERS,
  EVIDENCE_TYPES,
  FRONTEND_ATTENTION_REGEX,
  ORDER_ITEMS,
  ORDERS,
  PRODUCTS,
  PROPOSAL_STATUSES,
  PROPOSAL_TYPES,
  SERVICE_SLOTS,
  STOCKS,
  USERS,
  WAREHOUSES,
  WARRANTY_POLICIES,
  WARRANTY_RESULTS,
  buildEvidenceMeta,
  buildReplacementProposal,
  buildTechnicianProposal,
  canonicalJson,
  extractRunIdFromGeminiRequest,
  isValidUuid,
  makeSyntheticSecrets,
  makeUuid,
} from './helpers/fixtures.mjs';
import { createMockCore } from './helpers/mock_core.mjs';
import {
  createMockGemini,
  geminiErrorResponse,
  geminiFunctionCallResponse,
  geminiMultiFunctionCallResponse,
  geminiTextResponse,
} from './helpers/mock_gemini.mjs';

function sendHttp(baseUrl, pathname, { method = 'GET', headers = {}, body, rawBody } = {}) {
  const url = new URL(pathname, baseUrl);
  const reqHeaders = { ...headers };
  let payload = null;
  if (rawBody !== undefined) {
    payload = Buffer.from(rawBody, 'utf8');
  } else if (body !== undefined) {
    payload = Buffer.from(JSON.stringify(body), 'utf8');
    if (!Object.keys(reqHeaders).some((k) => k.toLowerCase() === 'content-type')) {
      reqHeaders['Content-Type'] = 'application/json';
    }
  }
  if (payload !== null) {
    reqHeaders['Content-Length'] = String(payload.byteLength);
  }
  return new Promise((resolve, reject) => {
    const req = http.request(
      {
        protocol: url.protocol,
        hostname: url.hostname,
        port: url.port,
        path: `${url.pathname}${url.search}`,
        method,
        headers: reqHeaders,
        agent: false,
      },
      (res) => {
        const chunks = [];
        res.on('data', (c) => chunks.push(c));
        res.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf8');
          let json = null;
          try {
            json = JSON.parse(text);
          } catch {
            json = null;
          }
          resolve({ status: res.statusCode, headers: { ...res.headers }, rawBody: text, json });
        });
      },
    );
    req.on('error', reject);
    if (payload !== null) req.write(payload);
    req.end();
  });
}

describe('fixtures.mjs', () => {
  it('exposes exact SolvioAI-Backend seed UUIDs', () => {
    assert.equal(USERS.CS.id, '11111111-1111-4111-8111-111111111101');
    assert.equal(USERS.SUPERVISOR.id, '11111111-1111-4111-8111-111111111102');
    assert.equal(CUSTOMERS.ANDI.id, '22222222-2222-4222-8222-222222222201');
    assert.equal(CUSTOMERS.SITI.id, '22222222-2222-4222-8222-222222222202');
    assert.equal(CUSTOMERS.RINA.id, '22222222-2222-4222-8222-222222222203');
    assert.equal(PRODUCTS.TABLE_001.id, '33333333-3333-4333-8333-333333333301');
    assert.equal(PRODUCTS.CHAIR_001.id, '33333333-3333-4333-8333-333333333302');
    assert.equal(COMPONENTS.LEG_001.id, '44444444-4444-4444-8444-444444444401');
    assert.equal(COMPONENTS.HINGE_002.id, '44444444-4444-4444-8444-444444444402');
    assert.equal(COMPONENTS.PANEL_TOP_01.id, '44444444-4444-4444-8444-444444444403');
    assert.equal(COMPONENTS.SCREW_M6.id, '44444444-4444-4444-8444-444444444404');
    assert.equal(COMPONENTS.CHAIR_GAS_LIFT.id, '44444444-4444-4444-8444-444444444405');
    assert.equal(WAREHOUSES.WH_JKT_01.id, '55555555-5555-4555-8555-555555555501');
    assert.equal(WAREHOUSES.WH_JKT_02.id, '55555555-5555-4555-8555-555555555502');
    assert.equal(WAREHOUSES.WH_BDG_01.id, '55555555-5555-4555-8555-555555555503');
    assert.equal(ORDERS.ORD_DEMO_001.id, '66666666-6666-4666-8666-666666666601');
    assert.equal(ORDERS.ORD_DEMO_002.id, '66666666-6666-4666-8666-666666666602');
    assert.equal(ORDERS.ORD_DEMO_003.id, '66666666-6666-4666-8666-666666666603');
    assert.equal(ORDER_ITEMS.ITEM_001.id, '77777777-7777-4777-8777-777777777701');
    assert.equal(ORDER_ITEMS.ITEM_002.id, '77777777-7777-4777-8777-777777777702');
    assert.equal(ORDER_ITEMS.ITEM_003.id, '77777777-7777-4777-8777-777777777703');
    assert.equal(WARRANTY_POLICIES.TABLE.id, '88888888-8888-4888-8888-888888888801');
    assert.equal(WARRANTY_POLICIES.CHAIR.id, '88888888-8888-4888-8888-888888888802');
    assert.equal(SERVICE_SLOTS.SLOT_JKT_SOUTH_1.id, '99999999-9999-4999-8999-999999999901');
    assert.equal(SERVICE_SLOTS.SLOT_JKT_SOUTH_FULL.id, '99999999-9999-4999-8999-999999999903');
    assert.equal(SERVICE_SLOTS.SLOT_BDG_1.id, '99999999-9999-4999-8999-999999999905');
  });

  it('exposes exact BOM, requiresTechnician flags, and 8 stock rows', () => {
    assert.equal(BOM.length, 6);
    assert.ok(BOM.every((row) => row.isRequired === true));
    assert.equal(COMPONENTS.LEG_001.requiresTechnician, false);
    assert.equal(COMPONENTS.HINGE_002.requiresTechnician, false);
    assert.equal(COMPONENTS.PANEL_TOP_01.requiresTechnician, true);
    assert.equal(COMPONENTS.SCREW_M6.requiresTechnician, false);
    assert.equal(COMPONENTS.CHAIR_GAS_LIFT.requiresTechnician, true);
    assert.equal(STOCKS.length, 8);
    assert.equal(
      STOCKS.filter((s) => s.warehouseId === WAREHOUSES.WH_BDG_01.id).length,
      0,
    );
    const jkt2Leg = STOCKS.find(
      (s) =>
        s.warehouseId === WAREHOUSES.WH_JKT_02.id &&
        s.componentId === COMPONENTS.LEG_001.id,
    );
    assert.equal(jkt2Leg.quantityOnHand, 5);
  });

  it('exposes exact warranty policies and service slot capacities', () => {
    for (const pol of [WARRANTY_POLICIES.TABLE, WARRANTY_POLICIES.CHAIR]) {
      assert.equal(pol.warrantyDays, 365);
      assert.equal(pol.coversMissingComponent, true);
      assert.equal(pol.coversDamagedComponent, true);
      assert.equal(pol.effectiveFrom, '2025-01-01T00:00:00.000Z');
      assert.equal(pol.effectiveUntil, null);
    }
    assert.equal(Object.keys(SERVICE_SLOTS).length, 5);
    assert.equal(SERVICE_SLOTS.SLOT_JKT_SOUTH_FULL.capacity, 1);
    assert.equal(SERVICE_SLOTS.SLOT_JKT_SOUTH_FULL.bookedCount, 1);
    assert.ok(Object.values(SERVICE_SLOTS).every((s) => s.skillCode === 'FURNITURE_TECH'));
  });

  it('exposes canonical enums, 11 event types, 9 allowlisted tools, and attention regex', () => {
    assert.deepEqual(CASE_TYPES, ['MISSING_COMPONENT', 'DAMAGED_COMPONENT']);
    assert.deepEqual(EVIDENCE_TYPES, ['DAMAGE_PHOTO', 'COMPONENT_PHOTO', 'ORDER_LABEL', 'OTHER']);
    assert.equal(CASE_STATUSES.length, 8);
    assert.equal(AGENT_RUN_STATUSES.length, 7);
    assert.equal(AGENT_ALLOWED_RUN_STATUSES.length, 5);
    assert.ok(!AGENT_ALLOWED_RUN_STATUSES.includes('QUEUED'));
    assert.ok(!AGENT_ALLOWED_RUN_STATUSES.includes('CANCELLED'));
    assert.deepEqual(PROPOSAL_TYPES, ['SHIP_REPLACEMENT_COMPONENT', 'SCHEDULE_TECHNICIAN']);
    assert.equal(PROPOSAL_STATUSES.length, 5);
    assert.deepEqual(WARRANTY_RESULTS, ['ELIGIBLE', 'INELIGIBLE', 'REVIEW_REQUIRED']);
    assert.equal(AGENT_EVENT_TYPES.length, 11);
    assert.equal(ALLOWLISTED_TOOLS.length, 9);
    assert.ok(ALLOWLISTED_TOOLS.includes('submit_resolution_proposal'));
    assert.ok(ALLOWLISTED_TOOLS.includes('request_additional_evidence'));
    assert.ok(FRONTEND_ATTENTION_REGEX.test('Stock unavailable in preferred warehouse'));
    assert.ok(FRONTEND_ATTENTION_REGEX.test('Diperlukan bukti tambahan dari CS'));
    assert.ok(!FRONTEND_ATTENTION_REGEX.test('Investigation completed normally'));
  });

  it('implements byte-for-byte Backend canonicalJson semantics', () => {
    assert.equal(canonicalJson(null), 'null');
    assert.equal(canonicalJson(undefined), 'null');
    assert.equal(canonicalJson(42), '42');
    assert.equal(canonicalJson('abc'), '"abc"');
    assert.equal(canonicalJson(true), 'true');
    assert.equal(canonicalJson([2, undefined, null, 1]), '[2,null,null,1]');
    assert.equal(
      canonicalJson({ z: 1, a: undefined, b: { y: 2, x: [3, 4] } }),
      '{"b":{"x":[3,4],"y":2},"z":1}',
    );
    assert.notEqual(canonicalJson(['a', 'b']), canonicalJson(['b', 'a']));
  });

  it('builds unique synthetic secrets, UUIDs, evidence meta, and proposals', () => {
    const s1 = makeSyntheticSecrets();
    const s2 = makeSyntheticSecrets();
    assert.match(s1.geminiApiKey, /^e2e-gem-[0-9a-f]{24}$/);
    assert.match(s1.coreToAgentSecret, /^e2e-c2a-[0-9a-f]{24}$/);
    assert.match(s1.agentToCoreSecret, /^e2e-a2c-[0-9a-f]{24}$/);
    assert.notEqual(s1.geminiApiKey, s2.geminiApiKey);
    assert.ok(isValidUuid(makeUuid()));
    assert.ok(!isValidUuid('not-a-uuid'));

    const ev = buildEvidenceMeta({ evidenceType: 'OTHER' });
    assert.equal(ev.evidenceType, 'OTHER');
    assert.ok(isValidUuid(ev.id));

    const rep = buildReplacementProposal({ quantity: 2 });
    assert.equal(rep.proposalType, 'SHIP_REPLACEMENT_COMPONENT');
    assert.equal(rep.action.type, 'SHIP_REPLACEMENT_COMPONENT');
    assert.equal(rep.action.quantity, 2);

    const tech = buildTechnicianProposal({ serviceSlotId: SERVICE_SLOTS.SLOT_JKT_SOUTH_2.id });
    assert.equal(tech.proposalType, 'SCHEDULE_TECHNICIAN');
    assert.equal(tech.action.serviceSlotId, SERVICE_SLOTS.SLOT_JKT_SOUTH_2.id);
  });

  it('extractRunIdFromGeminiRequest prefers labeled runId and falls back cleanly', () => {
    const caseId = makeUuid();
    const runId = makeUuid();
    assert.equal(
      extractRunIdFromGeminiRequest({
        contents: [
          {
            role: 'user',
            parts: [{ text: `Investigate caseId=${caseId} for runId: ${runId}` }],
          },
        ],
      }),
      runId,
    );
    assert.equal(
      extractRunIdFromGeminiRequest({
        contents: [{ role: 'user', parts: [{ text: `Check ${caseId}` }] }],
      }),
      caseId,
    );
    assert.equal(
      extractRunIdFromGeminiRequest({
        contents: [{ role: 'user', parts: [{ text: 'no ids here' }] }],
      }),
      null,
    );
  });
});

describe('mock_core.mjs', () => {
  const secrets = makeSyntheticSecrets();
  const core = createMockCore({
    expectedAgentToCoreKey: secrets.agentToCoreSecret,
    forbiddenCoreToAgentKey: secrets.coreToAgentSecret,
  });

  after(async () => {
    await core.close();
  });

  const authHeaders = { 'X-Agent-Service-Key': secrets.agentToCoreSecret };

  it('starts on ephemeral port 127.0.0.1 and enforces X-Agent-Service-Key guard without X-Request-Id', async () => {
    await core.start();
    assert.match(core.url, /^http:\/\/127\.0\.0\.1:\d+$/);

    const c = core.seedCase();
    for (const badHeaders of [
      {},
      { 'X-Agent-Service-Key': '' },
      { 'X-Agent-Service-Key': 'wrong' },
      { 'X-Agent-Service-Key': `${secrets.agentToCoreSecret}-extra` },
    ]) {
      const res = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
        headers: badHeaders,
      });
      assert.equal(res.status, 401);
      assert.equal(res.json.error.code, 'INVALID_SERVICE_KEY');
      assert.ok(isValidUuid(res.json.error.requestId));
      assert.equal(res.headers['x-request-id'], undefined);
    }
  });

  it('echoes/generates X-Request-Id on validated routes and flags forbiddenCoreToAgentKey leaks', async () => {
    core.resetCalls();
    const c = core.seedCase();
    const customReqId = 'req-echo-123';
    const r1 = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
      headers: { ...authHeaders, 'X-Request-Id': customReqId },
    });
    assert.equal(r1.status, 200);
    assert.equal(r1.headers['x-request-id'], customReqId);

    const r2 = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
      headers: { ...authHeaders, 'X-Core-Service-Key': secrets.coreToAgentSecret },
    });
    assert.equal(r2.status, 200);
    assert.ok(r2.headers['x-request-id']);
    assert.equal(core.getSecretLeaks().length, 1);
    assert.equal(core.getCalls().at(-1).secretLeakDetected, true);
  });

  it('rejects unknown top-level fields with details and bad path UUIDs omitting details', async () => {
    const rPath = await sendHttp(core.url, '/internal/v1/agent-tools/cases/bad-uuid/context', {
      headers: authHeaders,
    });
    assert.equal(rPath.status, 400);
    assert.equal(rPath.json.error.code, 'VALIDATION_ERROR');
    assert.equal(rPath.json.error.details, undefined);

    const c = core.seedCase();
    const rBody = await sendHttp(core.url, '/internal/v1/agent-tools/warranty/evaluate', {
      method: 'POST',
      headers: authHeaders,
      body: { caseId: c.id, unexpectedField: true },
    });
    assert.equal(rBody.status, 400);
    assert.equal(rBody.json.error.code, 'VALIDATION_ERROR');
    assert.ok(Array.isArray(rBody.json.error.details));
    assert.ok(rBody.json.error.details[0].message.includes('unexpectedField'));
  });

  it('GET context returns PII-free payload, sorted BOM by SKU, and evidence uploadedAt', async () => {
    const c = core.seedCase({
      orderId: ORDERS.ORD_DEMO_001.id,
      componentId: COMPONENTS.LEG_001.id,
      evidences: [
        { evidenceType: 'OTHER', originalFileName: 'secret-name.png', createdAt: '2026-12-10T02:00:00.000Z' },
        { evidenceType: 'DAMAGE_PHOTO', createdAt: '2026-12-10T01:00:00.000Z' },
      ],
    });
    const res = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
      headers: authHeaders,
    });
    assert.equal(res.status, 200);
    assert.equal(res.json.order.customer, undefined);
    assert.equal(res.json.order.customerId, undefined);
    assert.deepEqual(
      res.json.orderItem.components.map((x) => x.sku),
      ['HINGE-002', 'LEG-001', 'PANEL-TOP-01', 'SCREW-M6'],
    );
    assert.equal(res.json.evidence.length, 2);
    assert.equal(res.json.evidence[0].evidenceType, 'DAMAGE_PHOTO');
    assert.equal(res.json.evidence[0].uploadedAt, '2026-12-10T01:00:00.000Z');
    assert.equal(res.json.evidence[1].originalFileName, undefined);
    assert.equal(res.json.evidence[1].uploadedByUserId, undefined);
  });

  it('GET evidence-status enforces DAMAGE_PHOTO for DAMAGED_COMPONENT and deduplicates', async () => {
    const cMissing = core.seedCase({ caseType: 'MISSING_COMPONENT' });
    const rMissing = await sendHttp(
      core.url,
      `/internal/v1/agent-tools/cases/${cMissing.id}/evidence-status`,
      { headers: authHeaders },
    );
    assert.equal(rMissing.status, 200);
    assert.equal(rMissing.json.satisfied, true);
    assert.deepEqual(rMissing.json.requiredEvidence, []);

    const cDamaged = core.seedCase({
      caseType: 'DAMAGED_COMPONENT',
      evidences: [{ evidenceType: 'OTHER' }, { evidenceType: 'OTHER' }],
    });
    const rDamaged = await sendHttp(
      core.url,
      `/internal/v1/agent-tools/cases/${cDamaged.id}/evidence-status`,
      { headers: authHeaders },
    );
    assert.equal(rDamaged.status, 200);
    assert.equal(rDamaged.json.satisfied, false);
    assert.deepEqual(rDamaged.json.requiredEvidence, ['DAMAGE_PHOTO']);
    assert.deepEqual(rDamaged.json.availableEvidence, ['OTHER']);
    assert.deepEqual(rDamaged.json.missingEvidence, ['DAMAGE_PHOTO']);
    assert.match(rDamaged.json.instructionForAgent, /Missing required evidence \(DAMAGE_PHOTO\)/);
  });

  it('POST warranty/evaluate implements all 5 branches', async () => {
    const localCore = createMockCore({ expectedAgentToCoreKey: secrets.agentToCoreSecret });
    await localCore.start();
    try {
      // 1. ELIGIBLE
      const c1 = localCore.seedCase({
        orderId: ORDERS.ORD_DEMO_001.id,
        createdAt: '2026-12-20T00:00:00.000Z',
      });
      const r1 = await sendHttp(localCore.url, '/internal/v1/agent-tools/warranty/evaluate', {
        method: 'POST',
        headers: authHeaders,
        body: { caseId: c1.id },
      });
      assert.equal(r1.json.result, 'ELIGIBLE');
      assert.equal(r1.json.reasonCode, 'WITHIN_WARRANTY_PERIOD');

      // 2. WARRANTY_EXPIRED
      const c2 = localCore.seedCase({
        orderId: ORDERS.ORD_DEMO_003.id,
        createdAt: '2026-12-25T00:00:00.000Z',
      });
      const r2 = await sendHttp(localCore.url, '/internal/v1/agent-tools/warranty/evaluate', {
        method: 'POST',
        headers: authHeaders,
        body: { caseId: c2.id },
      });
      assert.equal(r2.json.result, 'INELIGIBLE');
      assert.equal(r2.json.reasonCode, 'WARRANTY_EXPIRED');

      // 3. CASE_TYPE_NOT_COVERED
      localCore.setWarrantyPolicy(WARRANTY_POLICIES.CHAIR.id, { coversDamagedComponent: false });
      const c3 = localCore.seedCase({
        orderId: ORDERS.ORD_DEMO_002.id,
        caseType: 'DAMAGED_COMPONENT',
        createdAt: '2026-12-20T00:00:00.000Z',
      });
      const r3 = await sendHttp(localCore.url, '/internal/v1/agent-tools/warranty/evaluate', {
        method: 'POST',
        headers: authHeaders,
        body: { caseId: c3.id },
      });
      assert.equal(r3.json.result, 'INELIGIBLE');
      assert.equal(r3.json.reasonCode, 'CASE_TYPE_NOT_COVERED');

      // 4. POLICY_NOT_FOUND
      localCore.setWarrantyPolicy(WARRANTY_POLICIES.CHAIR.id, { isActive: false });
      const r4 = await sendHttp(localCore.url, '/internal/v1/agent-tools/warranty/evaluate', {
        method: 'POST',
        headers: authHeaders,
        body: { caseId: c3.id },
      });
      assert.equal(r4.json.result, 'REVIEW_REQUIRED');
      assert.equal(r4.json.reasonCode, 'POLICY_NOT_FOUND');

      // 5. DELIVERY_DATE_MISSING
      localCore.setOrderDeliveredAt(ORDERS.ORD_DEMO_002.id, null);
      const r5 = await sendHttp(localCore.url, '/internal/v1/agent-tools/warranty/evaluate', {
        method: 'POST',
        headers: authHeaders,
        body: { caseId: c3.id },
      });
      assert.equal(r5.json.result, 'REVIEW_REQUIRED');
      assert.equal(r5.json.reasonCode, 'DELIVERY_DATE_MISSING');
    } finally {
      await localCore.close();
    }
  });

  it('POST inventory/search enforces includeAlternatives boolean, filtering, and sorting', async () => {
    const c = core.seedCase({ orderId: ORDERS.ORD_DEMO_001.id });
    const bad = await sendHttp(core.url, '/internal/v1/agent-tools/inventory/search', {
      method: 'POST',
      headers: authHeaders,
      body: { caseId: c.id, componentId: COMPONENTS.LEG_001.id, quantity: 1 },
    });
    assert.equal(bad.status, 400);

    const pref = await sendHttp(core.url, '/internal/v1/agent-tools/inventory/search', {
      method: 'POST',
      headers: authHeaders,
      body: {
        caseId: c.id,
        componentId: COMPONENTS.LEG_001.id,
        quantity: 1,
        includeAlternatives: false,
      },
    });
    assert.equal(pref.status, 200);
    assert.equal(pref.json.candidates.length, 1);
    assert.equal(pref.json.candidates[0].warehouseCode, 'WH-JKT-01');
    assert.equal(pref.json.candidates[0].canFulfill, false);

    const alt = await sendHttp(core.url, '/internal/v1/agent-tools/inventory/search', {
      method: 'POST',
      headers: authHeaders,
      body: {
        caseId: c.id,
        componentId: COMPONENTS.LEG_001.id,
        quantity: 1,
        preferredWarehouseId: WAREHOUSES.WH_JKT_02.id,
        includeAlternatives: true,
      },
    });
    assert.equal(alt.status, 200);
    assert.deepEqual(
      alt.json.candidates.map((x) => [x.warehouseCode, x.quantityAvailable, x.canFulfill]),
      [
        ['WH-JKT-02', 5, true],
        ['WH-JKT-01', 0, false],
        ['WH-BDG-01', 0, false],
      ],
    );
  });

  it('POST service-slots/search validates date order, ignores empty skillCode, omits skillCode, and supports quirk flag', async () => {
    const localCore = createMockCore({ expectedAgentToCoreKey: secrets.agentToCoreSecret });
    await localCore.start();
    try {
      const c = localCore.seedCase({ orderId: ORDERS.ORD_DEMO_001.id });
      const badDates = await sendHttp(localCore.url, '/internal/v1/agent-tools/service-slots/search', {
        method: 'POST',
        headers: authHeaders,
        body: {
          caseId: c.id,
          serviceAreaCode: 'JKT-SOUTH',
          fromDate: '2027-02-01T00:00:00Z',
          toDate: '2027-01-01T00:00:00Z',
        },
      });
      assert.equal(badDates.status, 400);

      const live = await sendHttp(localCore.url, '/internal/v1/agent-tools/service-slots/search', {
        method: 'POST',
        headers: authHeaders,
        body: {
          caseId: c.id,
          serviceAreaCode: 'JKT-SOUTH',
          fromDate: '2027-01-01T00:00:00Z',
          toDate: '2027-01-31T00:00:00Z',
          skillCode: '',
        },
      });
      assert.equal(live.status, 200);
      assert.equal(live.json.slots.length, 2);
      assert.equal(live.json.slots[0].skillCode, undefined);

      localCore.setIncludeZeroCapacitySlots(true);
      const quirk = await sendHttp(localCore.url, '/internal/v1/agent-tools/service-slots/search', {
        method: 'POST',
        headers: authHeaders,
        body: {
          caseId: c.id,
          serviceAreaCode: 'JKT-SOUTH',
          fromDate: '2027-01-01T00:00:00Z',
          toDate: '2027-01-31T00:00:00Z',
        },
      });
      assert.equal(quirk.status, 200);
      assert.equal(quirk.json.slots.length, 3);
      assert.equal(quirk.json.slots[2].serviceSlotId, SERVICE_SLOTS.SLOT_JKT_SOUTH_FULL.id);
      assert.equal(quirk.json.slots[2].availableCapacity, 0);
    } finally {
      await localCore.close();
    }
  });

  it('POST evidence-requests pauses case & runs without touching startedAt, and uploadEvidenceAndMaybeReopen works', async () => {
    const c = core.seedCase({ caseType: 'DAMAGED_COMPONENT', status: 'OPEN' });
    // Before INVESTIGATING -> 409 CASE_INVALID_STATE
    const badState = await sendHttp(
      core.url,
      `/internal/v1/agent-tools/cases/${c.id}/evidence-requests`,
      {
        method: 'POST',
        headers: authHeaders,
        body: {
          requestType: 'DAMAGE_PHOTO',
          messageForCustomerService: 'Please upload clear damage photo',
        },
      },
    );
    assert.equal(badState.status, 409);
    assert.equal(badState.json.error.code, 'CASE_INVALID_STATE');

    const queuedRun = core.createRun(c.id, makeUuid(), 'QUEUED');
    assert.equal(queuedRun.startedAt, null);

    const shortMsg = await sendHttp(
      core.url,
      `/internal/v1/agent-tools/cases/${c.id}/evidence-requests`,
      {
        method: 'POST',
        headers: authHeaders,
        body: { requestType: 'DAMAGE_PHOTO', messageForCustomerService: '  hi  ' },
      },
    );
    assert.equal(shortMsg.status, 400);

    const ok = await sendHttp(
      core.url,
      `/internal/v1/agent-tools/cases/${c.id}/evidence-requests`,
      {
        method: 'POST',
        headers: authHeaders,
        body: {
          requestType: 'DAMAGE_PHOTO',
          messageForCustomerService: '  Please upload a clear photo of the damaged part.  ',
        },
      },
    );
    assert.equal(ok.status, 200);
    assert.deepEqual(ok.json, {
      recorded: true,
      caseStatus: 'WAITING_FOR_EVIDENCE',
      requestedEvidenceType: 'DAMAGE_PHOTO',
    });
    assert.equal(core.getRun(queuedRun.id).status, 'NEEDS_INPUT');
    assert.equal(core.getRun(queuedRun.id).startedAt, null);
    assert.ok(core.getRun(queuedRun.id).finishedAt);

    // Upload OTHER -> stays WAITING_FOR_EVIDENCE
    const upOther = core.uploadEvidenceAndMaybeReopen(c.id, { evidenceType: 'OTHER' });
    assert.equal(upOther.caseStatus, 'WAITING_FOR_EVIDENCE');
    assert.equal(upOther.gateSatisfied, false);

    // Upload DAMAGE_PHOTO -> clears fields and reopens OPEN
    const upPhoto = core.uploadEvidenceAndMaybeReopen(c.id, { evidenceType: 'DAMAGE_PHOTO' });
    assert.equal(upPhoto.caseStatus, 'OPEN');
    assert.equal(upPhoto.gateSatisfied, true);
    assert.equal(core.getCase(c.id).requestedEvidenceType, null);
    assert.equal(core.getCase(c.id).evidenceRequestNote, null);
  });

  it('POST events rejects array details, accepts events on terminal runs, and enforces global idempotency', async () => {
    const c = core.seedCase();
    const run1 = core.createRun(c.id, makeUuid(), 'FAILED');
    const run2 = core.createRun(c.id, makeUuid(), 'RUNNING');

    const badArr = await sendHttp(core.url, `/internal/v1/agent-runs/${run1.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: {
        eventId: makeUuid(),
        eventType: 'AGENT_NOTE',
        summary: 'Array details should fail',
        details: ['bad'],
      },
    });
    assert.equal(badArr.status, 400);

    const eventId = makeUuid();
    const ev1 = await sendHttp(core.url, `/internal/v1/agent-runs/${run1.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: {
        eventId,
        eventType: 'AGENT_NOTE',
        toolName: '  get_case_context  ',
        summary: '  Recorded on terminal run  ',
        details: { b: 2, a: 1, runId: run1.id },
      },
    });
    assert.equal(ev1.status, 200);
    assert.equal(ev1.json.sequenceNo, 1);
    assert.equal(ev1.json.toolName, 'get_case_context');

    const lastActivityBefore = core.getRun(run1.id).lastActivityAt;
    // Replay with reordered keys -> idempotent 200, no bump
    const replay = await sendHttp(core.url, `/internal/v1/agent-runs/${run1.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: {
        eventId,
        eventType: 'AGENT_NOTE',
        toolName: 'get_case_context',
        summary: 'Recorded on terminal run',
        details: { runId: run1.id, a: 1, b: 2 },
      },
    });
    assert.equal(replay.status, 200);
    assert.equal(replay.json.sequenceNo, 1);
    assert.equal(core.getRun(run1.id).lastActivityAt, lastActivityBefore);
    assert.equal(core.getEvents(run1.id).length, 1);

    // Cross-run collision -> 409 EVENT_ID_CONFLICT
    const crossRun = await sendHttp(core.url, `/internal/v1/agent-runs/${run2.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: {
        eventId,
        eventType: 'AGENT_NOTE',
        toolName: 'get_case_context',
        summary: 'Recorded on terminal run',
        details: { runId: run1.id, a: 1, b: 2 },
      },
    });
    assert.equal(crossRun.status, 409);
    assert.equal(crossRun.json.error.code, 'EVENT_ID_CONFLICT');
  });

  it('PATCH status enforces allowlist, transition matrix, heartbeat, and Case side effects', async () => {
    const c = core.seedCase();
    const run = core.createRun(c.id, makeUuid(), 'QUEUED');

    for (const disallowed of ['QUEUED', 'CANCELLED']) {
      const r = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/status`, {
        method: 'PATCH',
        headers: authHeaders,
        body: { status: disallowed },
      });
      assert.equal(r.status, 400);
      assert.equal(r.json.error.code, 'VALIDATION_ERROR');
    }

    const rRunning = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'RUNNING' },
    });
    assert.equal(rRunning.status, 200);
    assert.ok(rRunning.json.startedAt);

    const rHeartbeat = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'RUNNING' },
    });
    assert.equal(rHeartbeat.status, 200);
    assert.equal(core.getRun(run.id).heartbeatCount, 1);

    const rFail = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'FAILED', failureCode: 'ERR', failureMessage: 'Boom' },
    });
    assert.equal(rFail.status, 200);
    assert.equal(core.getCase(c.id).status, 'OPEN');

    const rInvalid = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'RUNNING' },
    });
    assert.equal(rInvalid.status, 409);
    assert.equal(rInvalid.json.error.code, 'INVALID_STATE_TRANSITION');
  });

  it('POST proposals handles fresh creation, canonical order-sensitive replay, 200 spec mode, conflict, and stale marking', async () => {
    const specCore = createMockCore({
      expectedAgentToCoreKey: secrets.agentToCoreSecret,
      proposalReplayStatus: 200,
    });
    await specCore.start();
    try {
      const c = specCore.seedCase({
        orderId: ORDERS.ORD_DEMO_001.id,
        componentId: COMPONENTS.LEG_001.id,
        affectedQuantity: 2,
        evidences: [
          { evidenceType: 'COMPONENT_PHOTO' },
          { evidenceType: 'ORDER_LABEL' },
        ],
      });
      const evIds = [
        specCore.store.evidences.values().next().value.id,
        [...specCore.store.evidences.values()][1].id,
      ];
      const run1 = specCore.createRun(c.id, makeUuid(), 'RUNNING');
      const payload = buildReplacementProposal({
        componentId: COMPONENTS.LEG_001.id,
        sourceWarehouseId: WAREHOUSES.WH_JKT_02.id,
        quantity: 2,
        evidenceIds: evIds,
      });

      const created = await sendHttp(specCore.url, `/internal/v1/agent-runs/${run1.id}/proposals`, {
        method: 'POST',
        headers: authHeaders,
        body: payload,
      });
      assert.equal(created.status, 201);
      assert.equal(created.json.duplicate, false);
      assert.equal(created.json.evidenceIds, undefined);
      assert.equal(created.json.action.warehouseName, 'Jakarta Timur');
      assert.equal(specCore.getRun(run1.id).status, 'COMPLETED');
      assert.equal(specCore.getCase(c.id).status, 'AWAITING_APPROVAL');

      // Exact replay -> configured 200 + duplicate: true
      const replay = await sendHttp(specCore.url, `/internal/v1/agent-runs/${run1.id}/proposals`, {
        method: 'POST',
        headers: authHeaders,
        body: payload,
      });
      assert.equal(replay.status, 200);
      assert.equal(replay.json.duplicate, true);

      // Reordered evidenceIds -> 409 PROPOSAL_ALREADY_EXISTS
      const conflict = await sendHttp(specCore.url, `/internal/v1/agent-runs/${run1.id}/proposals`, {
        method: 'POST',
        headers: authHeaders,
        body: { ...payload, evidenceIds: [...evIds].reverse() },
      });
      assert.equal(conflict.status, 409);
      assert.equal(conflict.json.error.code, 'PROPOSAL_ALREADY_EXISTS');

      // Second run on same case marks prior PENDING_APPROVAL proposal STALE
      specCore.markProposalStaleAndReopenCase(created.json.id);
      assert.equal(specCore.getProposals(run1.id)[0].status, 'STALE');
      assert.equal(specCore.getCase(c.id).status, 'OPEN');

      // Also verify fresh replacement proposal marks existing PENDING_APPROVAL STALE
      const c2 = specCore.seedCase({ componentId: COMPONENTS.LEG_001.id });
      const r2a = specCore.createRun(c2.id, makeUuid(), 'RUNNING');
      const p2a = await sendHttp(specCore.url, `/internal/v1/agent-runs/${r2a.id}/proposals`, {
        method: 'POST',
        headers: authHeaders,
        body: buildReplacementProposal(),
      });
      assert.equal(p2a.status, 201);
      const r2b = specCore.createRun(c2.id, makeUuid(), 'RUNNING');
      const p2b = await sendHttp(specCore.url, `/internal/v1/agent-runs/${r2b.id}/proposals`, {
        method: 'POST',
        headers: authHeaders,
        body: buildReplacementProposal(),
      });
      assert.equal(p2b.status, 201);
      assert.equal(specCore.getProposals(r2a.id)[0].status, 'STALE');
      assert.equal(specCore.getAllProposalsForCase(c2.id).length, 2);
    } finally {
      await specCore.close();
    }
  });

  it('POST proposals enforces 409 state checks, 400 qty/type, and all 422 business gates', async () => {
    const cQueued = core.seedCase({ componentId: COMPONENTS.LEG_001.id });
    const rQueued = core.createRun(cQueued.id, makeUuid(), 'QUEUED');
    const errRunNotRunning = await sendHttp(
      core.url,
      `/internal/v1/agent-runs/${rQueued.id}/proposals`,
      { method: 'POST', headers: authHeaders, body: buildReplacementProposal() },
    );
    assert.equal(errRunNotRunning.status, 409);
    assert.equal(errRunNotRunning.json.error.code, 'RUN_NOT_RUNNING');

    // CASE_NOT_INVESTIGATING
    const cClosed = core.seedCase({ status: 'OPEN' });
    const rClosed = core.createRun(cClosed.id, makeUuid(), 'RUNNING');
    core.store.cases.get(cClosed.id).status = 'OPEN';
    const errCase = await sendHttp(core.url, `/internal/v1/agent-runs/${rClosed.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal(),
    });
    assert.equal(errCase.status, 409);
    assert.equal(errCase.json.error.code, 'CASE_NOT_INVESTIGATING');

    // INVALID_EVIDENCE_REF
    const c = core.seedCase({ caseType: 'DAMAGED_COMPONENT', componentId: COMPONENTS.LEG_001.id });
    const run = core.createRun(c.id, makeUuid(), 'RUNNING');
    const errEvRef = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal({ evidenceIds: [makeUuid()] }),
    });
    assert.equal(errEvRef.status, 422);
    assert.equal(errEvRef.json.error.code, 'INVALID_EVIDENCE_REF');

    // EVIDENCE_REQUIRED
    const errEvReq = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal(),
    });
    assert.equal(errEvReq.status, 422);
    assert.equal(errEvReq.json.error.code, 'EVIDENCE_REQUIRED');

    // WARRANTY_INELIGIBLE
    const cExp = core.seedCase({
      orderId: ORDERS.ORD_DEMO_003.id,
      componentId: COMPONENTS.LEG_001.id,
      createdAt: '2026-12-25T00:00:00.000Z',
    });
    const rExp = core.createRun(cExp.id, makeUuid(), 'RUNNING');
    const errWar = await sendHttp(core.url, `/internal/v1/agent-runs/${rExp.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal(),
    });
    assert.equal(errWar.status, 422);
    assert.equal(errWar.json.error.code, 'WARRANTY_INELIGIBLE');

    // INVALID_COMPONENT (not in BOM & mismatch)
    core.addEvidence(c.id, { evidenceType: 'DAMAGE_PHOTO' });
    const errNonBom = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal({ componentId: COMPONENTS.CHAIR_GAS_LIFT.id }),
    });
    assert.equal(errNonBom.status, 422);
    assert.equal(errNonBom.json.error.code, 'INVALID_COMPONENT');

    const errMismatch = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal({ componentId: COMPONENTS.HINGE_002.id }),
    });
    assert.equal(errMismatch.status, 422);
    assert.equal(errMismatch.json.error.code, 'INVALID_COMPONENT');

    // quantity > affectedQuantity -> 400
    const errQty = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal({ quantity: 2 }),
    });
    assert.equal(errQty.status, 400);
    assert.equal(errQty.json.error.code, 'VALIDATION_ERROR');

    // INSUFFICIENT_STOCK
    const errStock = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildReplacementProposal({ sourceWarehouseId: WAREHOUSES.WH_JKT_01.id }),
    });
    assert.equal(errStock.status, 422);
    assert.equal(errStock.json.error.code, 'INSUFFICIENT_STOCK');

    // SLOT_UNAVAILABLE (full slot and wrong serviceArea)
    const errSlotFull = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildTechnicianProposal({ serviceSlotId: SERVICE_SLOTS.SLOT_JKT_SOUTH_FULL.id }),
    });
    assert.equal(errSlotFull.status, 422);
    assert.equal(errSlotFull.json.error.code, 'SLOT_UNAVAILABLE');

    const errSlotArea = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildTechnicianProposal({ serviceSlotId: SERVICE_SLOTS.SLOT_JKT_EAST_1.id }),
    });
    assert.equal(errSlotArea.status, 422);
    assert.equal(errSlotArea.json.error.code, 'SLOT_UNAVAILABLE');

    // Valid SCHEDULE_TECHNICIAN succeeds!
    const okTech = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: buildTechnicianProposal({ serviceSlotId: SERVICE_SLOTS.SLOT_JKT_SOUTH_1.id }),
    });
    assert.equal(okTech.status, 201);
    assert.equal(okTech.json.action.serviceAreaCode, 'JKT-SOUTH');
  });

  it('supports programmable fault injection (429 Retry-After, 503, malformed JSON, drop) and waiters', async () => {
    core.resetFaults();
    const c = core.seedCase();
    core.injectFault({
      method: 'GET',
      pathPattern: `/cases/${c.id}/context`,
      status: 429,
      code: 'RATE_LIMITED',
      retryAfter: 1,
      times: 1,
    });
    const r429 = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
      headers: authHeaders,
    });
    assert.equal(r429.status, 429);
    assert.equal(r429.headers['retry-after'], '1');
    assert.equal(r429.json.error.code, 'RATE_LIMITED');

    core.injectFault({ pathPattern: `/cases/${c.id}/context`, rawBody: '{not json', status: 200 });
    const rBadJson = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
      headers: authHeaders,
    });
    assert.equal(rBadJson.rawBody, '{not json');

    core.injectFault({ pathPattern: `/cases/${c.id}/context`, dropConnection: true });
    await assert.rejects(() =>
      sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, { headers: authHeaders }),
    );

    const run = core.createRun(c.id, makeUuid(), 'RUNNING');
    const waiter = core.waitForRunTerminal(run.id, 3000);
    await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'NEEDS_MANUAL_REVIEW' },
    });
    const terminal = await waiter;
    assert.equal(terminal.status, 'NEEDS_MANUAL_REVIEW');

    const callPromise = core.waitForCall((call) => call.path.endsWith(`/${c.id}/evidence-status`), 3000);
    await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/evidence-status`, {
      headers: authHeaders,
    });
    const matchedCall = await callPromise;
    assert.equal(matchedCall.responseStatus, 200);
  });

  it('isolates in-memory store across server instances without mutating fixtures', () => {
    const coreA = createMockCore({ expectedAgentToCoreKey: secrets.agentToCoreSecret });
    const coreB = createMockCore({ expectedAgentToCoreKey: secrets.agentToCoreSecret });
    coreA.setStock(WAREHOUSES.WH_BDG_01.id, COMPONENTS.LEG_001.id, 99);
    assert.equal(
      coreB.store.stocks.get(`${WAREHOUSES.WH_BDG_01.id}:${COMPONENTS.LEG_001.id}`),
      undefined,
    );
    assert.equal(STOCKS.length, 8);
  });

  it('POST inventory/search subtracts quantityReserved and clamps negative available to 0', async () => {
    const localCore = createMockCore({ expectedAgentToCoreKey: secrets.agentToCoreSecret });
    await localCore.start();
    try {
      const c = localCore.seedCase({ orderId: ORDERS.ORD_DEMO_001.id });
      localCore.setStock(WAREHOUSES.WH_JKT_01.id, COMPONENTS.HINGE_002.id, 3, 5);
      const res = await sendHttp(localCore.url, '/internal/v1/agent-tools/inventory/search', {
        method: 'POST',
        headers: authHeaders,
        body: {
          caseId: c.id,
          componentId: COMPONENTS.HINGE_002.id,
          quantity: 1,
          includeAlternatives: false,
        },
      });
      assert.equal(res.status, 200);
      assert.equal(res.json.candidates[0].quantityAvailable, 0);
      assert.equal(res.json.candidates[0].canFulfill, false);
    } finally {
      await localCore.close();
    }
  });

  it('GET context excludes inactive components from BOM', async () => {
    const localCore = createMockCore({ expectedAgentToCoreKey: secrets.agentToCoreSecret });
    await localCore.start();
    try {
      localCore.store.components.get(COMPONENTS.HINGE_002.id).isActive = false;
      const c = localCore.seedCase({ orderId: ORDERS.ORD_DEMO_001.id });
      const res = await sendHttp(localCore.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
        headers: authHeaders,
      });
      assert.equal(res.status, 200);
      assert.deepEqual(
        res.json.orderItem.components.map((x) => x.sku),
        ['LEG-001', 'PANEL-TOP-01', 'SCREW-M6'],
      );
    } finally {
      await localCore.close();
    }
  });

  it('POST events treats details:null equal to omitted details and rejects same-run altered payload', async () => {
    const c = core.seedCase();
    const run = core.createRun(c.id, makeUuid(), 'RUNNING');
    const eventId = makeUuid();
    const r1 = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: { eventId, eventType: 'AGENT_NOTE', summary: 'Minimal note without details' },
    });
    assert.equal(r1.status, 200);
    assert.equal(r1.json.details, null);

    const r2 = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: {
        eventId,
        eventType: 'AGENT_NOTE',
        summary: 'Minimal note without details',
        details: null,
      },
    });
    assert.equal(r2.status, 200);
    assert.equal(r2.json.sequenceNo, 1);

    const rDiff = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/events`, {
      method: 'POST',
      headers: authHeaders,
      body: {
        eventId,
        eventType: 'AGENT_NOTE',
        summary: 'Modified summary text',
        details: null,
      },
    });
    assert.equal(rDiff.status, 409);
    assert.equal(rDiff.json.error.code, 'EVENT_ID_CONFLICT');
  });

  it('PATCH status handles NEEDS_INPUT, COMPLETED, and FAILED-with-proposal Case rules', async () => {
    const c1 = core.seedCase();
    const r1 = core.createRun(c1.id, makeUuid(), 'RUNNING');
    await sendHttp(core.url, `/internal/v1/agent-runs/${r1.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'NEEDS_INPUT' },
    });
    assert.equal(core.getCase(c1.id).status, 'WAITING_FOR_EVIDENCE');

    const c2 = core.seedCase();
    const r2 = core.createRun(c2.id, makeUuid(), 'RUNNING');
    await sendHttp(core.url, `/internal/v1/agent-runs/${r2.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'COMPLETED' },
    });
    assert.equal(core.getCase(c2.id).status, 'AWAITING_APPROVAL');

    // FAILED when proposal record exists for runId must NOT revert INVESTIGATING -> OPEN
    const c3 = core.seedCase();
    const r3 = core.createRun(c3.id, makeUuid(), 'RUNNING');
    const fakePropId = makeUuid();
    core.store.proposalsByRun.set(r3.id, fakePropId);
    await sendHttp(core.url, `/internal/v1/agent-runs/${r3.id}/status`, {
      method: 'PATCH',
      headers: authHeaders,
      body: { status: 'FAILED', failureCode: 'LATE_ERR', failureMessage: 'Late fail' },
    });
    assert.equal(core.getCase(c3.id).status, 'INVESTIGATING');
  });

  it('POST proposals rejects action.type mismatch (400) and extra supportingFacts keys (400)', async () => {
    const c = core.seedCase({ componentId: COMPONENTS.LEG_001.id });
    const run = core.createRun(c.id, makeUuid(), 'RUNNING');

    const mismatch = buildReplacementProposal();
    mismatch.action = { type: 'SCHEDULE_TECHNICIAN', serviceSlotId: SERVICE_SLOTS.SLOT_JKT_SOUTH_1.id };
    const rMismatch = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: mismatch,
    });
    assert.equal(rMismatch.status, 400);
    assert.equal(rMismatch.json.error.code, 'VALIDATION_ERROR');
    assert.match(rMismatch.json.error.message, /must match proposalType/);

    const extraFact = buildReplacementProposal({
      supportingFacts: [{ key: 'k', value: 'v', source: 's', extra: true }],
    });
    const rExtra = await sendHttp(core.url, `/internal/v1/agent-runs/${run.id}/proposals`, {
      method: 'POST',
      headers: authHeaders,
      body: extraFact,
    });
    assert.equal(rExtra.status, 400);
    assert.equal(rExtra.json.error.code, 'VALIDATION_ERROR');
    assert.ok(Array.isArray(rExtra.json.error.details));
  });

  it('mock_core cancels delayMs fault timer cleanly on aborted client request', async () => {
    core.resetFaults();
    const c = core.seedCase();
    core.injectFault({ pathPattern: `/cases/${c.id}/context`, delayMs: 2000, status: 503, times: 1 });
    const req = http.request({
      hostname: '127.0.0.1',
      port: core.port,
      path: `/internal/v1/agent-tools/cases/${c.id}/context`,
      method: 'GET',
      headers: authHeaders,
      agent: false,
    });
    req.on('error', () => {});
    req.end();
    await delay(40);
    req.destroy();
    await delay(40);
    const ok = await sendHttp(core.url, `/internal/v1/agent-tools/cases/${c.id}/context`, {
      headers: authHeaders,
    });
    assert.equal(ok.status, 200);
  });
});

describe('mock_gemini.mjs', () => {
  const apiKey = makeSyntheticSecrets().geminiApiKey;
  const gemini = createMockGemini({ expectedApiKey: apiKey });

  after(async () => {
    await gemini.close();
  });

  it('matches :generateContent, validates x-goog-api-key, and flags protocol violations', async () => {
    await gemini.start();
    gemini.enqueue(geminiTextResponse('ok'));

    const badKey = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': 'wrong-key' },
      body: { contents: [] },
    });
    assert.equal(badKey.status, 401);
    assert.equal(badKey.json.error.code, 401);

    const queryLeak = await sendHttp(
      gemini.url,
      `/v1beta/models/gemini-2.5-flash:generateContent?key=${apiKey}`,
      {
        method: 'POST',
        headers: { 'x-goog-api-key': apiKey },
        body: { contents: [] },
      },
    );
    assert.equal(queryLeak.status, 401);
    assert.equal(queryLeak.json.error.code, 401);

    const doubled = await sendHttp(
      gemini.url,
      '/v1beta/v1beta/models/gemini-2.5-flash:generateContent',
      { method: 'POST', headers: { 'x-goog-api-key': apiKey }, body: { contents: [] } },
    );
    assert.equal(doubled.status, 404);

    const stream = await sendHttp(
      gemini.url,
      '/v1beta/models/gemini-2.5-flash:streamGenerateContent',
      { method: 'POST', headers: { 'x-goog-api-key': apiKey }, body: { contents: [] } },
    );
    assert.equal(stream.status, 400);

    const ok = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: { contents: [{ role: 'user', parts: [{ text: 'hello' }] }] },
    });
    assert.equal(ok.status, 200);
    assert.equal(ok.json.candidates[0].content.parts[0].text, 'ok');

    const kinds = gemini.getViolations().map((v) => v.kind);
    assert.ok(kinds.includes('INVALID_API_KEY_HEADER'));
    assert.ok(kinds.includes('QUERY_KEY_LEAK'));
    assert.ok(kinds.includes('DOUBLED_V1BETA_PREFIX'));
    assert.ok(kinds.includes('UNEXPECTED_STREAMING_ENDPOINT'));
  });

  it('builds non-adk functionCall IDs, multi-calls, and numeric error code JSON', () => {
    const fc = geminiFunctionCallResponse('get_case_context', { caseId: '123' });
    const call = fc.candidates[0].content.parts[0].functionCall;
    assert.ok(!call.id.startsWith('adk-'));
    assert.equal(call.name, 'get_case_context');

    const multi = geminiMultiFunctionCallResponse([
      { name: 'get_case_context', args: {} },
      { name: 'get_evidence_status', args: {} },
    ]);
    assert.equal(multi.candidates[0].content.parts.length, 2);
    assert.ok(
      multi.candidates[0].content.parts.every((p) => !p.functionCall.id.startsWith('adk-')),
    );

    const err = geminiErrorResponse(429, 'Quota exceeded');
    assert.deepEqual(err, {
      error: { code: 429, message: 'Quota exceeded', status: 'RESOURCE_EXHAUSTED' },
    });
  });

  it('isolates concurrent per-runId routes and passes toolDeclarations + lastFunctionResponse', async () => {
    gemini.reset();
    const runA = makeUuid();
    const runB = makeUuid();
    gemini.setRoute(runA, [
      geminiFunctionCallResponse('get_case_context', { id: 'A' }),
      (ctx) => {
        const last = ctx.extractLastToolResult('get_case_context');
        assert.equal(last.from, 'A');
        assert.equal(ctx.turnIndex, 1);
        assert.equal(ctx.toolDeclarations[0].parametersJsonSchema.type, 'object');
        return geminiTextResponse('done-A');
      },
    ]);
    gemini.setRoute(runB, [geminiTextResponse('done-B')]);

    const bodyA0 = {
      contents: [{ role: 'user', parts: [{ text: `runId=${runA}` }] }],
      tools: [
        {
          functionDeclarations: [
            { name: 'get_case_context', parametersJsonSchema: { type: 'object' } },
          ],
        },
      ],
    };
    const bodyB0 = {
      contents: [{ role: 'user', parts: [{ text: `runId=${runB}` }] }],
    };

    const [resA0, resB0] = await Promise.all([
      sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
        method: 'POST',
        headers: { 'x-goog-api-key': apiKey },
        body: bodyA0,
      }),
      sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
        method: 'POST',
        headers: { 'x-goog-api-key': apiKey },
        body: bodyB0,
      }),
    ]);
    assert.equal(resA0.json.candidates[0].content.parts[0].functionCall.name, 'get_case_context');
    assert.equal(resB0.json.candidates[0].content.parts[0].text, 'done-B');

    const resA1 = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: {
        ...bodyA0,
        contents: [
          ...bodyA0.contents,
          {
            role: 'function',
            parts: [{ functionResponse: { id: 'fc-1', name: 'get_case_context', response: { from: 'A' } } }],
          },
        ],
      },
    });
    assert.equal(resA1.json.candidates[0].content.parts[0].text, 'done-A');
    assert.equal(gemini.getRequestsForKey(runA).length, 2);
    assert.equal(gemini.getRequestsForKey(runB).length, 1);
    assert.equal(gemini.getToolDeclarations(gemini.getRequestsForKey(runA)[0]).length, 1);
  });

  it('cleans up pending delay timer on aborted request and checks forbidden strings', async () => {
    gemini.reset();
    gemini.injectFault({ delayMs: 2000, status: 503, message: 'slow', times: 1 });

    const req = http.request({
      hostname: '127.0.0.1',
      port: gemini.port,
      path: '/v1beta/models/gemini-2.5-flash:generateContent',
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey, 'Content-Type': 'application/json' },
      agent: false,
    });
    req.on('error', () => {});
    req.write(JSON.stringify({ contents: [{ role: 'user', parts: [{ text: 'abort me' }] }] }));
    req.end();
    await delay(40);
    req.destroy();
    await delay(40);

    gemini.enqueue(geminiTextResponse('ok'));
    await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: {
        systemInstruction: { role: 'user', parts: [{ text: 'No PII allowed' }] },
        contents: [{ role: 'user', parts: [{ text: 'Contact rina@example.test now' }] }],
      },
    });
    const hits = gemini.checkNoForbiddenStrings(['rina@example.test', '081200000003']);
    assert.equal(hits.length, 1);
    assert.equal(hits[0].location, 'contents');
    assert.equal(hits[0].matched, 'rina@example.test');
    assert.deepEqual(gemini.checkNoForbiddenStrings(['clean-token']), []);
  });

  it('scopes fault rules by match predicate and supports defaultHandler and rawBody faults', async () => {
    gemini.reset();
    const runA = makeUuid();
    const runB = makeUuid();
    gemini.setRoute(runA, [geminiTextResponse('ok-A')]);
    gemini.setRoute(runB, [geminiTextResponse('ok-B')]);
    gemini.injectFault({
      times: 1,
      status: 503,
      message: 'only A',
      match: (ctx) => ctx.routeKey === runA,
    });

    const resB = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: { contents: [{ role: 'user', parts: [{ text: `runId=${runB}` }] }] },
    });
    assert.equal(resB.status, 200);
    assert.equal(resB.json.candidates[0].content.parts[0].text, 'ok-B');

    const resA = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: { contents: [{ role: 'user', parts: [{ text: `runId=${runA}` }] }] },
    });
    assert.equal(resA.status, 503);
    assert.equal(resA.json.error.code, 503);

    gemini.injectFault({ times: 1, rawBody: '{broken', status: 200 });
    const badRaw = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: { contents: [] },
    });
    assert.equal(badRaw.rawBody, '{broken');

    gemini.setDefaultHandler((ctx) => geminiTextResponse(`fallback:${ctx.model}`));
    const fb = await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-pro:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey },
      body: { contents: [] },
    });
    assert.equal(fb.status, 200);
    assert.equal(fb.json.candidates[0].content.parts[0].text, 'fallback:gemini-2.5-pro');
  });

  it('checkNoForbiddenStrings scans systemInstruction, headers, and url', async () => {
    gemini.reset();
    gemini.enqueue(geminiTextResponse('ok'));
    await sendHttp(gemini.url, '/v1beta/models/gemini-2.5-flash:generateContent', {
      method: 'POST',
      headers: { 'x-goog-api-key': apiKey, 'x-custom-leak': 'hdr-jwt-token' },
      body: {
        systemInstruction: { role: 'user', parts: [{ text: 'Sys leak: AndI@Example.Test' }] },
        contents: [{ role: 'user', parts: [{ text: 'clean' }] }],
      },
    });
    const hits = gemini.checkNoForbiddenStrings(['hdr-jwt-token', 'andi@example.test']);
    assert.equal(hits.length, 2);
    assert.deepEqual(
      hits.map((h) => h.location).sort(),
      ['headers', 'systemInstruction'],
    );
  });
});

describe('agent_process.mjs', () => {
  it('resolveAgentBinary fails fast loudly on missing and non-executable paths', async (t) => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'solvio-e2e-selfcheck-'));
    t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));

    const missing = path.join(tmpDir, 'does-not-exist');
    assert.throws(
      () => resolveAgentBinary(missing),
      /go build -o bin\/solvio-agent \.\/cmd\/agent/,
    );

    const nonExec = path.join(tmpDir, 'not-exec');
    fs.writeFileSync(nonExec, '#!/bin/sh\nexit 0\n', { mode: 0o644 });
    assert.throws(() => resolveAgentBinary(nonExec), /not executable/i);
  });

  it('boots Node HTTP stub, isolates env, applies envUnset, dispatches, checks secrets, and stops on SIGTERM', async (t) => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'solvio-e2e-stub-'));
    t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));

    const stubPath = path.join(tmpDir, 'stub-agent.mjs');
    fs.writeFileSync(
      stubPath,
      `#!/usr/bin/env node
import http from 'node:http';
const port = Number(process.env.PORT);
const host = process.env.HOST || '127.0.0.1';
const server = http.createServer((req, res) => {
  if (req.method === 'GET' && req.url === '/health/live') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ status: 'ok' }));
    return;
  }
  if (req.method === 'GET' && req.url === '/echo-env') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({
      hasVertex: 'GOOGLE_GENAI_USE_VERTEXAI' in process.env,
      hasEnterprise: 'GOOGLE_GENAI_USE_ENTERPRISE' in process.env,
      hasGeminiKey: 'GEMINI_API_KEY' in process.env,
      hasCoreSecret: 'CORE_TO_AGENT_SHARED_SECRET' in process.env,
      hasAgentSecret: 'AGENT_TO_CORE_SHARED_SECRET' in process.env,
      hasUnsetVar: 'CUSTOM_TO_UNSET' in process.env,
    }));
    return;
  }
  if (req.method === 'POST' && req.url === '/internal/v1/agent-runs') {
    let raw = '';
    req.on('data', (c) => { raw += c; });
    req.on('end', () => {
      if (req.headers['x-core-service-key'] !== process.env.CORE_TO_AGENT_SHARED_SECRET) {
        res.writeHead(401, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: { code: 'INVALID_SERVICE_KEY' } }));
        return;
      }
      const body = JSON.parse(raw);
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ accepted: true, runId: body.runId, alreadyRunning: false }));
    });
    return;
  }
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('plain-text-ok');
});
server.listen(port, host, () => {
  console.log('stub-started');
});
process.on('SIGTERM', () => {
  console.error('stub-sigterm');
  server.close(() => process.exit(0));
});
`,
      { mode: 0o755 },
    );

    const prevVertex = process.env.GOOGLE_GENAI_USE_VERTEXAI;
    const prevGem = process.env.GEMINI_API_KEY;
    process.env.GOOGLE_GENAI_USE_VERTEXAI = 'true';
    process.env.GEMINI_API_KEY = 'leaked-parent-key';
    t.after(() => {
      if (prevVertex === undefined) delete process.env.GOOGLE_GENAI_USE_VERTEXAI;
      else process.env.GOOGLE_GENAI_USE_VERTEXAI = prevVertex;
      if (prevGem === undefined) delete process.env.GEMINI_API_KEY;
      else process.env.GEMINI_API_KEY = prevGem;
    });

    const secrets = makeSyntheticSecrets();
    const agent = await startAgent({
      binPath: stubPath,
      env: {
        CORE_TO_AGENT_SHARED_SECRET: secrets.coreToAgentSecret,
        CUSTOM_TO_UNSET: 'should-be-removed',
      },
      envUnset: ['CUSTOM_TO_UNSET'],
    });
    t.after(() => agent.stop('SIGKILL', 1000));

    const envRes = await agent.fetchJson('/echo-env');
    assert.equal(envRes.status, 200);
    assert.deepEqual(envRes.json, {
      hasVertex: false,
      hasEnterprise: false,
      hasGeminiKey: false,
      hasCoreSecret: true,
      hasAgentSecret: false,
      hasUnsetVar: false,
    });

    const rawRes = await agent.fetchJson('/plain');
    assert.equal(rawRes.rawBody, 'plain-text-ok');
    assert.equal(rawRes.json, null);

    const runId = makeUuid();
    const caseId = makeUuid();
    const disp = await agent.dispatch(runId, caseId);
    assert.equal(disp.status, 202);
    assert.deepEqual(disp.json, { accepted: true, runId, alreadyRunning: false });

    const badDisp = await agent.dispatch(runId, caseId, { serviceKey: 'nope' });
    assert.equal(badDisp.status, 401);

    agent.assertNoSecretsLeaked(secrets);

    const stopRes = await agent.stop('SIGTERM', 5000);
    assert.equal(stopRes.timedOut, false);
    assert.equal(stopRes.exitCode, 0);
    assert.match(stopRes.stdout, /stub-started/);
    assert.match(stopRes.stderr, /stub-sigterm/);
    assert.ok(stopRes.durationMs >= 0);
  });

  it('assertNoSecretsLeaked throws without printing leaked secret value', async (t) => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'solvio-e2e-leak-'));
    t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));

    const secret = 'e2e-gem-supersecretvalue1234';
    const stubPath = path.join(tmpDir, 'leak-stub.mjs');
    fs.writeFileSync(
      stubPath,
      `#!/usr/bin/env node
import http from 'node:http';
console.log('oops ' + ${JSON.stringify(secret)});
const s = http.createServer((req, res) => { res.writeHead(200); res.end('ok'); });
s.listen(Number(process.env.PORT), '127.0.0.1');
process.on('SIGTERM', () => s.close(() => process.exit(0)));
`,
      { mode: 0o755 },
    );

    const agent = await startAgent({ binPath: stubPath });
    t.after(() => agent.stop('SIGKILL', 1000));

    let thrownMsg = '';
    try {
      agent.assertNoSecretsLeaked({ geminiApiKey: secret });
    } catch (err) {
      thrownMsg = err.message;
    }
    assert.match(thrownMsg, /geminiApiKey/);
    assert.ok(!thrownMsg.includes(secret));
    await agent.stop('SIGTERM', 3000);
  });

  it('fails fast with captured logs on early exit and escalates SIGTERM->SIGKILL on stuck stub', async (t) => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'solvio-e2e-sigkill-'));
    t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));

    const crashStub = path.join(tmpDir, 'crash-stub.mjs');
    fs.writeFileSync(
      crashStub,
      `#!/usr/bin/env node
console.error('fatal-boot-error');
process.exit(42);
`,
      { mode: 0o755 },
    );
    await assert.rejects(
      () => startAgent({ binPath: crashStub, startupTimeoutMs: 3000 }),
      /fatal-boot-error/,
    );

    const stuckStub = path.join(tmpDir, 'stuck-stub.mjs');
    fs.writeFileSync(
      stuckStub,
      `#!/usr/bin/env node
import http from 'node:http';
process.on('SIGTERM', () => { /* intentionally ignore SIGTERM */ });
const s = http.createServer((req, res) => { res.writeHead(200); res.end('ok'); });
s.listen(Number(process.env.PORT), '127.0.0.1');
`,
      { mode: 0o755 },
    );
    const agent = await startAgent({ binPath: stuckStub });
    const stopRes = await agent.stop('SIGTERM', 200);
    assert.equal(stopRes.timedOut, true);
    assert.equal(stopRes.signal, 'SIGKILL');
  });

  it('supports skipWaitForLive, custom readyPath, idempotent stop(), and dispatch header/rawBody overrides', async (t) => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'solvio-e2e-opts-'));
    t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));

    const stubPath = path.join(tmpDir, 'opts-stub.mjs');
    fs.writeFileSync(
      stubPath,
      `#!/usr/bin/env node
import http from 'node:http';
const s = http.createServer((req, res) => {
  if (req.url === '/custom-ready') {
    res.writeHead(200);
    res.end('ready');
    return;
  }
  let raw = '';
  req.on('data', (c) => { raw += c; });
  req.on('end', () => {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({
      hasCoreKey: 'x-core-service-key' in req.headers,
      raw,
    }));
  });
});
s.listen(Number(process.env.PORT), '127.0.0.1');
process.on('SIGTERM', () => s.close(() => process.exit(0)));
`,
      { mode: 0o755 },
    );

    const agent = await startAgent({
      binPath: stubPath,
      readyPath: '/custom-ready',
      env: { CORE_TO_AGENT_SHARED_SECRET: 'e2e-c2a-opts' },
    });
    t.after(() => agent.stop('SIGKILL', 1000));

    const r = await agent.dispatch(makeUuid(), makeUuid(), {
      serviceKey: null,
      rawBody: '{raw-body',
    });
    assert.equal(r.status, 200);
    assert.equal(r.json.hasCoreKey, false);
    assert.equal(r.json.raw, '{raw-body');

    const s1 = await agent.stop('SIGTERM', 3000);
    const s2 = await agent.stop('SIGTERM', 3000);
    assert.equal(s1.exitCode, 0);
    assert.deepEqual(s2, s1);

    const skipAgent = await startAgent({
      binPath: stubPath,
      skipWaitForLive: true,
    });
    t.after(() => skipAgent.stop('SIGKILL', 1000));
    assert.ok(skipAgent.pid > 0);
    await skipAgent.stop('SIGTERM', 3000);
  });
});
