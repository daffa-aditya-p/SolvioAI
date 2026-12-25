import { timingSafeEqual } from 'node:crypto';
import http from 'node:http';
import { URL } from 'node:url';
import {
  AGENT_ALLOWED_RUN_STATUSES,
  AGENT_EVENT_TYPES,
  BOM,
  COMPONENTS,
  EVIDENCE_TYPES,
  ORDER_ITEMS,
  ORDERS,
  PRODUCTS,
  PROPOSAL_TYPES,
  SERVICE_SLOTS,
  STOCKS,
  USERS,
  WAREHOUSES,
  WARRANTY_POLICIES,
  buildEvidenceMeta,
  canonicalJson,
  isValidUuid,
  makeUuid,
} from './fixtures.mjs';

const MS_PER_DAY = 24 * 60 * 60 * 1000;

const FINISHING_RUN_STATUSES = new Set([
  'COMPLETED',
  'NEEDS_INPUT',
  'NEEDS_MANUAL_REVIEW',
  'FAILED',
]);

const ALLOWED_STATUS_TRANSITIONS = Object.freeze({
  QUEUED: ['RUNNING', 'FAILED'],
  RUNNING: ['COMPLETED', 'NEEDS_INPUT', 'NEEDS_MANUAL_REVIEW', 'FAILED'],
  COMPLETED: [],
  NEEDS_INPUT: [],
  NEEDS_MANUAL_REVIEW: [],
  FAILED: [],
  CANCELLED: [],
});

const EVIDENCE_TYPE_SET = new Set(EVIDENCE_TYPES);
const AGENT_EVENT_TYPE_SET = new Set(AGENT_EVENT_TYPES);
const AGENT_ALLOWED_STATUS_SET = new Set(AGENT_ALLOWED_RUN_STATUSES);
const PROPOSAL_TYPE_SET = new Set(PROPOSAL_TYPES);

function safeTimingEqual(a, b) {
  if (typeof a !== 'string' || typeof b !== 'string' || b.length === 0) {
    return false;
  }
  const bufA = Buffer.from(a, 'utf8');
  const bufB = Buffer.from(b, 'utf8');
  if (bufA.length !== bufB.length) {
    return false;
  }
  return timingSafeEqual(bufA, bufB);
}

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function trimIfString(value) {
  return typeof value === 'string' ? value.trim() : value;
}

function isValidIsoDateString(value) {
  if (typeof value !== 'string' || value.trim().length === 0) return false;
  // Require ISO-like YYYY-MM-DD prefix to reject arbitrary numeric/text strings accepted by Date.parse
  if (!/^\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?)?$/.test(value)) {
    return false;
  }
  const parsed = new Date(value);
  return !Number.isNaN(parsed.getTime());
}

function checkUnknownKeys(obj, allowedKeys) {
  const errors = [];
  for (const key of Object.keys(obj)) {
    if (!allowedKeys.has(key)) {
      errors.push(`property ${key} should not exist`);
    }
  }
  return errors;
}

function readRawBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let finished = false;
    req.on('data', (chunk) => chunks.push(chunk));
    req.on('end', () => {
      if (finished) return;
      finished = true;
      resolve(Buffer.concat(chunks).toString('utf8'));
    });
    req.on('error', (err) => {
      if (finished) return;
      finished = true;
      reject(err);
    });
    req.on('aborted', () => {
      if (finished) return;
      finished = true;
      resolve(Buffer.concat(chunks).toString('utf8'));
    });
  });
}

function cloneObj(obj) {
  return obj === undefined ? undefined : structuredClone(obj);
}

function asciiCompare(a, b) {
  return a < b ? -1 : a > b ? 1 : 0;
}

function defaultHttpStatusMessage(code) {
  if (code === 429) return 'Too many requests';
  if (code === 503) return 'Service unavailable';
  if (code === 500) return 'Unexpected server error';
  if (code === 409) return 'Conflict';
  if (code === 422) return 'Unprocessable entity';
  if (code === 404) return 'Not found';
  if (code === 401) return 'Unauthorized';
  if (code === 400) return 'Request validation failed';
  return 'Injected error';
}

function defaultErrorCodeForStatus(status) {
  if (status === 429) return 'RATE_LIMITED';
  if (status === 401) return 'INVALID_SERVICE_KEY';
  if (status === 404) return 'NOT_FOUND';
  if (status === 400) return 'VALIDATION_ERROR';
  if (status === 409) return 'CONFLICT';
  return 'INTERNAL_ERROR';
}

function makeSeededStore() {
  const products = new Map();
  for (const p of Object.values(PRODUCTS)) {
    products.set(p.id, structuredClone(p));
  }

  const components = new Map();
  for (const c of Object.values(COMPONENTS)) {
    components.set(c.id, structuredClone(c));
  }

  const bom = BOM.map((b) => structuredClone(b));

  const warehouses = new Map();
  for (const w of Object.values(WAREHOUSES)) {
    warehouses.set(w.id, structuredClone(w));
  }

  const stocks = new Map();
  for (const s of STOCKS) {
    stocks.set(`${s.warehouseId}:${s.componentId}`, structuredClone(s));
  }

  const orders = new Map();
  for (const o of Object.values(ORDERS)) {
    orders.set(o.id, structuredClone(o));
  }

  const orderItems = new Map();
  for (const item of Object.values(ORDER_ITEMS)) {
    orderItems.set(item.id, structuredClone(item));
  }

  const warrantyPolicies = new Map();
  for (const pol of Object.values(WARRANTY_POLICIES)) {
    warrantyPolicies.set(pol.id, structuredClone(pol));
  }

  const serviceSlots = new Map();
  for (const slot of Object.values(SERVICE_SLOTS)) {
    serviceSlots.set(slot.id, structuredClone(slot));
  }

  return {
    products,
    components,
    bom,
    warehouses,
    stocks,
    orders,
    orderItems,
    warrantyPolicies,
    serviceSlots,
    cases: new Map(),
    evidences: new Map(),
    agentRuns: new Map(),
    events: new Map(),
    eventsByRun: new Map(),
    proposals: new Map(),
    proposalsByRun: new Map(),
    auditLogs: [],
  };
}

class HttpError extends Error {
  constructor(status, code, message, details = undefined) {
    super(message);
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

export function createMockCore(options = {}) {
  const expectedKey =
    options.expectedAgentToCoreKey ?? options.agentToCoreSecret ?? '';
  const forbiddenCoreToAgentKey =
    options.forbiddenCoreToAgentKey ?? options.coreToAgentSecret ?? '';
  const proposalReplayStatus = options.proposalReplayStatus ?? 201;
  let includeZeroCapacitySlots = Boolean(options.includeZeroCapacitySlots);

  const store = makeSeededStore();
  let caseSeq = 0;
  let callSeq = 0;
  const calls = [];
  const secretLeaks = [];
  const faults = [];
  const activeTimers = new Set();
  const callWaiters = new Set();
  const runWaiters = new Set();
  let server = null;
  let baseUrl = '';

  function notifyCallWaiters(callRecord) {
    for (const waiter of [...callWaiters]) {
      try {
        if (waiter.predicate(callRecord)) {
          callWaiters.delete(waiter);
          clearTimeout(waiter.timer);
          activeTimers.delete(waiter.timer);
          waiter.resolve(callRecord);
        }
      } catch (err) {
        callWaiters.delete(waiter);
        clearTimeout(waiter.timer);
        activeTimers.delete(waiter.timer);
        waiter.reject(err);
      }
    }
  }

  function notifyRunWaiters(run) {
    if (!run || !FINISHING_RUN_STATUSES.has(run.status)) {
      return;
    }
    for (const waiter of [...runWaiters]) {
      if (waiter.runId === run.id) {
        runWaiters.delete(waiter);
        clearTimeout(waiter.timer);
        activeTimers.delete(waiter.timer);
        waiter.resolve(formatRunSnapshot(run));
      }
    }
  }

  function sleepWithAbort(ms, req, res) {
    if (!ms || ms <= 0) {
      return Promise.resolve(true);
    }
    return new Promise((resolve) => {
      let settled = false;
      const done = (ok) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        activeTimers.delete(timer);
        req.off('close', onClose);
        res.off('close', onClose);
        resolve(ok);
      };
      const onClose = () => {
        if (!res.writableEnded) {
          done(false);
        }
      };
      const timer = setTimeout(() => done(true), ms);
      activeTimers.add(timer);
      req.once('close', onClose);
      res.once('close', onClose);
    });
  }

  function recordAudit({ actorUserId = null, actorType, action, entityType, entityId, metadata = null }) {
    store.auditLogs.push({
      id: makeUuid(),
      actorUserId,
      actorType,
      action,
      entityType,
      entityId,
      metadata: cloneObj(metadata),
      createdAt: new Date().toISOString(),
    });
  }

  function formatAgentEvent(ev) {
    return {
      id: ev.id,
      eventId: ev.eventId,
      agentRunId: ev.agentRunId,
      sequenceNo: ev.sequenceNo,
      eventType: ev.eventType,
      toolName: ev.toolName ?? null,
      summary: ev.summary,
      details: ev.details !== undefined && ev.details !== null ? cloneObj(ev.details) : null,
      createdAt: ev.createdAt,
    };
  }

  function formatRunSummary(run) {
    return {
      id: run.id,
      caseId: run.caseId,
      status: run.status,
      startedAt: run.startedAt ?? null,
      finishedAt: run.finishedAt ?? null,
      failureCode: run.failureCode ?? null,
      failureMessage: run.failureMessage ?? null,
      createdAt: run.createdAt,
    };
  }

  function formatRunSnapshot(run) {
    return {
      ...formatRunSummary(run),
      lastActivityAt: run.lastActivityAt,
      updatedAt: run.updatedAt,
      heartbeatCount: run.heartbeatCount,
    };
  }

  function enrichProposal(p) {
    const payload = p.actionPayload ?? {};
    let action;
    if (p.proposalType === 'SHIP_REPLACEMENT_COMPONENT') {
      const comp = store.components.get(String(payload.componentId ?? ''));
      const wh = store.warehouses.get(String(payload.sourceWarehouseId ?? ''));
      const stock = store.stocks.get(
        `${String(payload.sourceWarehouseId ?? '')}:${String(payload.componentId ?? '')}`,
      );
      const qtyAvail = stock ? stock.quantityOnHand - stock.quantityReserved : 0;
      action = {
        type: 'SHIP_REPLACEMENT_COMPONENT',
        componentId: String(payload.componentId ?? ''),
        componentName: comp?.name ?? '',
        quantity: Number(payload.quantity ?? 0),
        sourceWarehouseId: String(payload.sourceWarehouseId ?? ''),
        warehouseName: wh?.name ?? '',
        quantityAvailable: qtyAvail,
      };
    } else {
      const slot = store.serviceSlots.get(String(payload.serviceSlotId ?? ''));
      action = {
        type: 'SCHEDULE_TECHNICIAN',
        serviceSlotId: String(payload.serviceSlotId ?? ''),
        startsAt: slot?.startsAt ?? '',
        endsAt: slot?.endsAt ?? '',
        serviceAreaCode: slot?.serviceAreaCode ?? '',
      };
    }

    return {
      id: p.id,
      caseId: p.caseId,
      agentRunId: p.agentRunId,
      proposalType: p.proposalType,
      status: p.status,
      summary: p.summary,
      rationale: p.rationale,
      supportingFacts: Array.isArray(p.supportingFacts)
        ? cloneObj(p.supportingFacts)
        : [],
      action,
      customerMessageDraft: p.customerMessageDraft ?? null,
      createdAt: p.createdAt,
      updatedAt: p.updatedAt,
    };
  }

  function getCaseEvidencesSorted(caseId) {
    const list = [];
    for (const ev of store.evidences.values()) {
      if (ev.caseId === caseId) {
        list.push(ev);
      }
    }
    list.sort((a, b) => {
      const t = a.createdAt.localeCompare(b.createdAt);
      return t !== 0 ? t : a.seq - b.seq;
    });
    return list;
  }

  function computeEvidenceGate(caseType, availableTypes) {
    const requiredEvidence = caseType === 'DAMAGED_COMPONENT' ? ['DAMAGE_PHOTO'] : [];
    const uniqueAvailable = Array.from(new Set(availableTypes));
    const missingEvidence = requiredEvidence.filter(
      (reqType) => !uniqueAvailable.includes(reqType),
    );
    const satisfied = missingEvidence.length === 0;
    const instructionForAgent = satisfied
      ? 'All required evidence is satisfied. Proceed with investigation.'
      : `Missing required evidence (${missingEvidence.join(', ')}). Request additional evidence from Customer Service and pause investigation.`;
    return {
      caseType,
      satisfied,
      requiredEvidence,
      availableEvidence: uniqueAvailable,
      missingEvidence,
      instructionForAgent,
    };
  }

  function evaluateWarrantyForCase(caseId) {
    const caseRecord = store.cases.get(caseId);
    if (!caseRecord) {
      throw new HttpError(404, 'NOT_FOUND', 'Case not found');
    }
    const order = store.orders.get(caseRecord.orderId);
    const orderItem = store.orderItems.get(caseRecord.orderItemId);
    const product = store.products.get(orderItem.productId);

    const deliveredAtStr = order?.deliveredAt ?? null;
    if (!deliveredAtStr) {
      return {
        result: 'REVIEW_REQUIRED',
        policyId: null,
        reasonCode: 'DELIVERY_DATE_MISSING',
        reason:
          'Order delivery date is not recorded; manual warranty review is required.',
        warrantyEndsAt: null,
      };
    }

    const deliveredAt = new Date(deliveredAtStr);
    const matchingPolicies = [];
    for (const pol of store.warrantyPolicies.values()) {
      if (
        pol.productCategory === product.category &&
        pol.isActive &&
        new Date(pol.effectiveFrom) <= deliveredAt &&
        (pol.effectiveUntil === null || new Date(pol.effectiveUntil) >= deliveredAt)
      ) {
        matchingPolicies.push(pol);
      }
    }
    matchingPolicies.sort(
      (a, b) => new Date(b.effectiveFrom).getTime() - new Date(a.effectiveFrom).getTime(),
    );
    const policy = matchingPolicies[0];

    if (!policy) {
      return {
        result: 'REVIEW_REQUIRED',
        policyId: null,
        reasonCode: 'POLICY_NOT_FOUND',
        reason: `No active warranty policy found for product category ${product.category}.`,
        warrantyEndsAt: null,
      };
    }

    const warrantyEndsAt = new Date(
      deliveredAt.getTime() + policy.warrantyDays * MS_PER_DAY,
    );

    const isCoveredByPolicy =
      caseRecord.caseType === 'MISSING_COMPONENT'
        ? policy.coversMissingComponent
        : policy.coversDamagedComponent;

    if (!isCoveredByPolicy) {
      return {
        result: 'INELIGIBLE',
        policyId: policy.id,
        reasonCode: 'CASE_TYPE_NOT_COVERED',
        reason: `Warranty policy for ${product.category} does not cover ${caseRecord.caseType}.`,
        warrantyEndsAt: warrantyEndsAt.toISOString(),
      };
    }

    if (new Date(caseRecord.createdAt) > warrantyEndsAt) {
      return {
        result: 'INELIGIBLE',
        policyId: policy.id,
        reasonCode: 'WARRANTY_EXPIRED',
        reason: `Warranty period of ${policy.warrantyDays} days expired on ${warrantyEndsAt.toISOString()}.`,
        warrantyEndsAt: warrantyEndsAt.toISOString(),
      };
    }

    return {
      result: 'ELIGIBLE',
      policyId: policy.id,
      reasonCode: 'WITHIN_WARRANTY_PERIOD',
      reason: `Case is covered under active ${policy.warrantyDays}-day warranty policy for ${product.category}.`,
      warrantyEndsAt: warrantyEndsAt.toISOString(),
    };
  }

  function validateAction(proposalType, rawAction) {
    if (rawAction.type !== proposalType) {
      throw new HttpError(
        400,
        'VALIDATION_ERROR',
        `action.type (${String(rawAction.type)}) must match proposalType (${proposalType})`,
      );
    }
    if (proposalType === 'SHIP_REPLACEMENT_COMPONENT') {
      const { componentId, quantity, sourceWarehouseId } = rawAction;
      if (!isValidUuid(componentId)) {
        throw new HttpError(400, 'VALIDATION_ERROR', 'action.componentId must be a valid UUID');
      }
      if (!isValidUuid(sourceWarehouseId)) {
        throw new HttpError(
          400,
          'VALIDATION_ERROR',
          'action.sourceWarehouseId must be a valid UUID',
        );
      }
      if (typeof quantity !== 'number' || !Number.isInteger(quantity) || quantity < 1) {
        throw new HttpError(
          400,
          'VALIDATION_ERROR',
          'action.quantity must be a positive integer',
        );
      }
      return {
        type: 'SHIP_REPLACEMENT_COMPONENT',
        componentId,
        quantity,
        sourceWarehouseId,
      };
    }
    const { serviceSlotId } = rawAction;
    if (!isValidUuid(serviceSlotId)) {
      throw new HttpError(400, 'VALIDATION_ERROR', 'action.serviceSlotId must be a valid UUID');
    }
    return {
      type: 'SCHEDULE_TECHNICIAN',
      serviceSlotId,
    };
  }

  function validateBodyObject(parsedBody, rawBody) {
    if (rawBody.trim().length === 0) {
      return {};
    }
    if (!isPlainObject(parsedBody)) {
      throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed', [
        { message: 'body must be a JSON object' },
      ]);
    }
    return parsedBody;
  }

  function sendJson(res, status, bodyObj, extraHeaders = {}) {
    const raw = JSON.stringify(bodyObj);
    res.writeHead(status, {
      'Content-Type': 'application/json; charset=utf-8',
      'Content-Length': Buffer.byteLength(raw, 'utf8'),
      ...extraHeaders,
    });
    res.end(raw);
    return { status, rawBody: raw, body: bodyObj };
  }

  function sendRaw(res, status, raw, contentType = 'application/json; charset=utf-8', extraHeaders = {}) {
    res.writeHead(status, {
      'Content-Type': contentType,
      'Content-Length': Buffer.byteLength(raw, 'utf8'),
      ...extraHeaders,
    });
    res.end(raw);
    return { status, rawBody: raw, body: null };
  }

  function detectForbiddenSecretLeak(req, rawBody) {
    if (!forbiddenCoreToAgentKey) return false;
    for (const [k, v] of Object.entries(req.headers)) {
      const valStr = Array.isArray(v) ? v.join(',') : String(v ?? '');
      if (k.includes(forbiddenCoreToAgentKey) || valStr.includes(forbiddenCoreToAgentKey)) {
        return true;
      }
    }
    if (rawBody && rawBody.includes(forbiddenCoreToAgentKey)) {
      return true;
    }
    if (req.url && req.url.includes(forbiddenCoreToAgentKey)) {
      return true;
    }
    return false;
  }

  function findMatchingFault(method, pathname, parsedBody, caseId, runId) {
    for (let i = 0; i < faults.length; i += 1) {
      const rule = faults[i];
      if (rule.remaining <= 0) continue;
      if (rule.method && rule.method.toUpperCase() !== method.toUpperCase()) continue;
      if (rule.pathPattern) {
        if (typeof rule.pathPattern === 'string') {
          if (!pathname.includes(rule.pathPattern)) continue;
        } else if (rule.pathPattern instanceof RegExp) {
          if (!rule.pathPattern.test(pathname)) continue;
        }
      }
      if (rule.caseId) {
        const bodyCaseId = parsedBody?.caseId;
        if (caseId !== rule.caseId && bodyCaseId !== rule.caseId) continue;
      }
      if (rule.runId) {
        if (runId !== rule.runId) continue;
      }
      rule.remaining -= 1;
      return rule;
    }
    return null;
  }

  async function handleRequest(req, res) {
    const startMs = Date.now();
    const url = new URL(req.url || '/', 'http://127.0.0.1');
    const pathname = url.pathname;
    const method = (req.method || 'GET').toUpperCase();
    const query = Object.fromEntries(url.searchParams.entries());
    const rawBody = await readRawBody(req);
    let parsedBody = null;
    let jsonParseFailed = false;
    if (rawBody.trim().length > 0) {
      try {
        parsedBody = JSON.parse(rawBody);
      } catch {
        jsonParseFailed = true;
      }
    }

    const secretLeakDetected = detectForbiddenSecretLeak(req, rawBody);
    const callRecord = {
      index: callSeq++,
      timestamp: new Date().toISOString(),
      method,
      path: pathname,
      query,
      headers: { ...req.headers },
      rawBody,
      body: parsedBody,
      responseStatus: 0,
      responseBody: null,
      faultApplied: false,
      durationMs: 0,
      secretLeakDetected,
    };
    if (secretLeakDetected) {
      secretLeaks.push({
        index: callRecord.index,
        method,
        path: pathname,
        timestamp: callRecord.timestamp,
      });
    }

    const finalize = (result) => {
      callRecord.responseStatus = result.status;
      callRecord.responseBody = result.body !== null ? cloneObj(result.body) : result.rawBody;
      callRecord.durationMs = Date.now() - startMs;
      calls.push(callRecord);
      notifyCallWaiters(callRecord);
    };

    // Match the 9 allowlisted routes (capture path params before validation)
    let matchedRoute = null;
    let pathCaseId = null;
    let pathRunId = null;
    let m;
    if (method === 'GET' && (m = pathname.match(/^\/internal\/v1\/agent-tools\/cases\/([^/]+)\/context$/))) {
      matchedRoute = 'GET_CONTEXT';
      pathCaseId = decodeURIComponent(m[1]);
    } else if (method === 'GET' && (m = pathname.match(/^\/internal\/v1\/agent-tools\/cases\/([^/]+)\/evidence-status$/))) {
      matchedRoute = 'GET_EVIDENCE_STATUS';
      pathCaseId = decodeURIComponent(m[1]);
    } else if (method === 'POST' && pathname === '/internal/v1/agent-tools/warranty/evaluate') {
      matchedRoute = 'POST_WARRANTY_EVALUATE';
    } else if (method === 'POST' && pathname === '/internal/v1/agent-tools/inventory/search') {
      matchedRoute = 'POST_INVENTORY_SEARCH';
    } else if (method === 'POST' && pathname === '/internal/v1/agent-tools/service-slots/search') {
      matchedRoute = 'POST_SERVICE_SLOTS_SEARCH';
    } else if (method === 'POST' && (m = pathname.match(/^\/internal\/v1\/agent-tools\/cases\/([^/]+)\/evidence-requests$/))) {
      matchedRoute = 'POST_EVIDENCE_REQUEST';
      pathCaseId = decodeURIComponent(m[1]);
    } else if (method === 'POST' && (m = pathname.match(/^\/internal\/v1\/agent-runs\/([^/]+)\/events$/))) {
      matchedRoute = 'POST_EVENT';
      pathRunId = decodeURIComponent(m[1]);
    } else if (method === 'PATCH' && (m = pathname.match(/^\/internal\/v1\/agent-runs\/([^/]+)\/status$/))) {
      matchedRoute = 'PATCH_STATUS';
      pathRunId = decodeURIComponent(m[1]);
    } else if (method === 'POST' && (m = pathname.match(/^\/internal\/v1\/agent-runs\/([^/]+)\/proposals$/))) {
      matchedRoute = 'POST_PROPOSAL';
      pathRunId = decodeURIComponent(m[1]);
    }

    // Unknown route -> NestJS returns 404 (no guard ran unless matched)
    if (!matchedRoute) {
      const requestId =
        (typeof req.headers['x-request-id'] === 'string' && req.headers['x-request-id']) ||
        makeUuid();
      const out = sendJson(res, 404, {
        error: {
          code: 'NOT_FOUND',
          message: `Cannot ${method} ${pathname}`,
          requestId,
        },
      });
      finalize(out);
      return;
    }

    // Guard runs BEFORE RequestIdInterceptor in NestJS -> NO X-Request-Id header on 401!
    const providedKey = req.headers['x-agent-service-key'];
    if (typeof providedKey !== 'string' || !safeTimingEqual(providedKey, expectedKey)) {
      const out = sendJson(res, 401, {
        error: {
          code: 'INVALID_SERVICE_KEY',
          message: 'Invalid service key',
          requestId: makeUuid(),
        },
      });
      finalize(out);
      return;
    }

    // Validated route: RequestIdInterceptor echoes or generates X-Request-Id header
    const requestId =
      (typeof req.headers['x-request-id'] === 'string' && req.headers['x-request-id'].length > 0
        ? req.headers['x-request-id']
        : makeUuid());
    res.setHeader('X-Request-Id', requestId);

    // Check programmable fault injection rules
    const effectiveCaseId = pathCaseId ?? (typeof parsedBody?.caseId === 'string' ? parsedBody.caseId : null);
    const fault = findMatchingFault(method, pathname, parsedBody, effectiveCaseId, pathRunId);
    if (fault) {
      callRecord.faultApplied = true;
      if (fault.delayMs && fault.delayMs > 0) {
        const stillOpen = await sleepWithAbort(fault.delayMs, req, res);
        if (!stillOpen) {
          callRecord.responseStatus = 0;
          callRecord.responseBody = null;
          callRecord.durationMs = Date.now() - startMs;
          calls.push(callRecord);
          notifyCallWaiters(callRecord);
          return;
        }
      }
      if (fault.dropConnection) {
        callRecord.responseStatus = 0;
        callRecord.responseBody = null;
        callRecord.durationMs = Date.now() - startMs;
        calls.push(callRecord);
        notifyCallWaiters(callRecord);
        req.socket?.destroy();
        return;
      }
      if (typeof fault.customHandler === 'function') {
        const handled = await fault.customHandler({
          req,
          res,
          method,
          path: pathname,
          query,
          body: parsedBody,
          rawBody,
          requestId,
          store,
        });
        if (res.writableEnded) {
          finalize(
            handled && typeof handled === 'object' && 'status' in handled
              ? handled
              : { status: res.statusCode, rawBody: '', body: null },
          );
          return;
        }
      }
      const headers = {};
      if (fault.retryAfter !== undefined) {
        headers['Retry-After'] = String(fault.retryAfter);
      }
      if (fault.headers && typeof fault.headers === 'object') {
        Object.assign(headers, fault.headers);
      }
      if (typeof fault.rawBody === 'string') {
        const out = sendRaw(
          res,
          fault.status ?? 200,
          fault.rawBody,
          fault.contentType ?? 'application/json; charset=utf-8',
          headers,
        );
        finalize(out);
        return;
      }
      const fStatus = fault.status ?? 500;
      const out = sendJson(
        res,
        fStatus,
        {
          error: {
            code: fault.code ?? defaultErrorCodeForStatus(fStatus),
            message: fault.message ?? defaultHttpStatusMessage(fStatus),
            requestId,
          },
        },
        headers,
      );
      finalize(out);
      return;
    }

    try {
      if (jsonParseFailed && ['POST', 'PATCH', 'PUT'].includes(method)) {
        throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed', [
          { message: 'Invalid JSON body' },
        ]);
      }

      let out;
      switch (matchedRoute) {
        case 'GET_CONTEXT': {
          if (!isValidUuid(pathCaseId)) {
            // ParseUUIDPipe omits details
            throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed');
          }
          const c = store.cases.get(pathCaseId);
          if (!c) {
            throw new HttpError(404, 'NOT_FOUND', 'Case not found');
          }
          const order = store.orders.get(c.orderId);
          const orderItem = store.orderItems.get(c.orderItemId);
          const product = store.products.get(orderItem.productId);
          const bomComponents = store.bom
            .filter((b) => b.productId === product.id)
            .map((b) => ({ pc: b, comp: store.components.get(b.componentId) }))
            .filter((entry) => entry.comp && entry.comp.isActive)
            .sort((a, b) => asciiCompare(a.comp.sku, b.comp.sku))
            .map(({ pc, comp }) => ({
              id: comp.id,
              sku: comp.sku,
              name: comp.name,
              quantityPerProduct: pc.quantityPerProduct,
              requiresTechnician: comp.requiresTechnician,
            }));
          const evidences = getCaseEvidencesSorted(c.id).map((ev) => ({
            id: ev.id,
            evidenceType: ev.evidenceType,
            mimeType: ev.mimeType,
            fileSizeBytes: ev.fileSizeBytes,
            uploadedAt: ev.createdAt,
          }));

          out = sendJson(res, 200, {
            case: {
              id: c.id,
              caseNumber: c.caseNumber,
              caseType: c.caseType,
              description: c.description,
              status: c.status,
              componentId: c.componentId ?? null,
              affectedQuantity: c.affectedQuantity,
              requestedEvidenceType: c.requestedEvidenceType ?? null,
              evidenceRequestNote: c.evidenceRequestNote ?? null,
            },
            order: {
              id: order.id,
              orderNumber: order.orderNumber,
              purchasedAt: order.purchasedAt,
              deliveredAt: order.deliveredAt ?? null,
              serviceAreaCode: order.serviceAreaCode,
            },
            orderItem: {
              id: orderItem.id,
              quantity: orderItem.quantity,
              product: {
                id: product.id,
                sku: product.sku,
                name: product.name,
                category: product.category,
              },
              components: bomComponents,
            },
            evidence: evidences,
          });
          break;
        }

        case 'GET_EVIDENCE_STATUS': {
          if (!isValidUuid(pathCaseId)) {
            throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed');
          }
          const c = store.cases.get(pathCaseId);
          if (!c) {
            throw new HttpError(404, 'NOT_FOUND', 'Case not found');
          }
          const evs = getCaseEvidencesSorted(c.id);
          const gate = computeEvidenceGate(
            c.caseType,
            evs.map((e) => e.evidenceType),
          );
          out = sendJson(res, 200, {
            ...gate,
            requestedEvidenceType: c.requestedEvidenceType ?? null,
          });
          break;
        }

        case 'POST_WARRANTY_EVALUATE': {
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(body, new Set(['caseId']));
          if (!isValidUuid(body.caseId)) {
            errs.push('caseId must be a UUID');
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }
          const evaluation = evaluateWarrantyForCase(body.caseId);
          out = sendJson(res, 200, evaluation);
          break;
        }

        case 'POST_INVENTORY_SEARCH': {
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(
            body,
            new Set([
              'caseId',
              'componentId',
              'quantity',
              'preferredWarehouseId',
              'includeAlternatives',
            ]),
          );
          if (!isValidUuid(body.caseId)) {
            errs.push('caseId must be a UUID');
          }
          if (!isValidUuid(body.componentId)) {
            errs.push('componentId must be a UUID');
          }
          if (
            typeof body.quantity !== 'number' ||
            !Number.isInteger(body.quantity) ||
            body.quantity < 1
          ) {
            errs.push('quantity must not be less than 1');
          }
          if (
            body.preferredWarehouseId !== undefined &&
            body.preferredWarehouseId !== null &&
            !isValidUuid(body.preferredWarehouseId)
          ) {
            errs.push('preferredWarehouseId must be a UUID');
          }
          if (typeof body.includeAlternatives !== 'boolean') {
            errs.push('includeAlternatives must be a boolean value');
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }

          const c = store.cases.get(body.caseId);
          if (!c) {
            throw new HttpError(404, 'NOT_FOUND', 'Case not found');
          }
          const comp = store.components.get(body.componentId);
          if (!comp || !comp.isActive) {
            throw new HttpError(404, 'NOT_FOUND', 'Component not found');
          }
          const order = store.orders.get(c.orderId);
          const preferredId = body.preferredWarehouseId ?? null;

          const matchingWarehouses = [...store.warehouses.values()]
            .filter((wh) => {
              if (!wh.isActive) return false;
              if (body.includeAlternatives) return true;
              if (preferredId) return wh.id === preferredId;
              return wh.serviceAreaCode === order.serviceAreaCode;
            })
            .sort((a, b) => {
              if (a.priority !== b.priority) return a.priority - b.priority;
              return asciiCompare(a.code, b.code);
            });

          const candidates = matchingWarehouses
            .map((wh) => {
              const stock = store.stocks.get(`${wh.id}:${body.componentId}`);
              const quantityAvailable = stock
                ? Math.max(0, stock.quantityOnHand - stock.quantityReserved)
                : 0;
              return {
                warehouseId: wh.id,
                warehouseCode: wh.code,
                warehouseName: wh.name,
                serviceAreaCode: wh.serviceAreaCode,
                quantityAvailable,
                canFulfill: quantityAvailable >= body.quantity,
                priority: wh.priority,
              };
            })
            .sort((a, b) => {
              if (preferredId) {
                if (a.warehouseId === preferredId && b.warehouseId !== preferredId) return -1;
                if (b.warehouseId === preferredId && a.warehouseId !== preferredId) return 1;
              }
              if (a.priority !== b.priority) return a.priority - b.priority;
              if (b.quantityAvailable !== a.quantityAvailable) {
                return b.quantityAvailable - a.quantityAvailable;
              }
              return asciiCompare(a.warehouseCode, b.warehouseCode);
            });

          out = sendJson(res, 200, {
            componentId: body.componentId,
            requestedQuantity: body.quantity,
            candidates,
          });
          break;
        }

        case 'POST_SERVICE_SLOTS_SEARCH': {
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(
            body,
            new Set(['caseId', 'serviceAreaCode', 'fromDate', 'toDate', 'skillCode']),
          );
          const serviceAreaCode = trimIfString(body.serviceAreaCode);
          const skillCode =
            body.skillCode === undefined || body.skillCode === null
              ? body.skillCode
              : trimIfString(body.skillCode);
          if (!isValidUuid(body.caseId)) {
            errs.push('caseId must be a UUID');
          }
          if (typeof serviceAreaCode !== 'string' || serviceAreaCode.length < 1) {
            errs.push('serviceAreaCode must be longer than or equal to 1 characters');
          }
          if (!isValidIsoDateString(body.fromDate)) {
            errs.push('fromDate must be a valid ISO 8601 date string');
          }
          if (!isValidIsoDateString(body.toDate)) {
            errs.push('toDate must be a valid ISO 8601 date string');
          }
          if (
            skillCode !== undefined &&
            skillCode !== null &&
            typeof skillCode !== 'string'
          ) {
            errs.push('skillCode must be a string');
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }

          const from = new Date(body.fromDate);
          const to = new Date(body.toDate);
          if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime()) || from > to) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'fromDate must be earlier than or equal to toDate',
            );
          }
          if (!store.cases.has(body.caseId)) {
            throw new HttpError(404, 'NOT_FOUND', 'Case not found');
          }

          const rawSlots = [...store.serviceSlots.values()]
            .filter((slot) => {
              if (!slot.isActive) return false;
              if (slot.serviceAreaCode !== serviceAreaCode) return false;
              const start = new Date(slot.startsAt);
              if (start < from || start > to) return false;
              if (skillCode && slot.skillCode !== skillCode) return false;
              return true;
            })
            .sort((a, b) => {
              const t = new Date(a.startsAt).getTime() - new Date(b.startsAt).getTime();
              return t !== 0 ? t : asciiCompare(a.id, b.id);
            });

          const slots = rawSlots
            .map((slot) => ({
              serviceSlotId: slot.id,
              serviceAreaCode: slot.serviceAreaCode,
              startsAt: slot.startsAt,
              endsAt: slot.endsAt,
              availableCapacity: Math.max(0, slot.capacity - slot.bookedCount),
            }))
            .filter((slot) => includeZeroCapacitySlots || slot.availableCapacity > 0);

          out = sendJson(res, 200, { slots });
          break;
        }

        case 'POST_EVIDENCE_REQUEST': {
          if (!isValidUuid(pathCaseId)) {
            throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed');
          }
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(
            body,
            new Set(['requestType', 'messageForCustomerService']),
          );
          const messageForCustomerService = trimIfString(body.messageForCustomerService);
          if (!EVIDENCE_TYPE_SET.has(body.requestType)) {
            errs.push(
              `requestType must be one of the following values: ${EVIDENCE_TYPES.join(', ')}`,
            );
          }
          if (
            typeof messageForCustomerService !== 'string' ||
            messageForCustomerService.length < 5 ||
            messageForCustomerService.length > 500
          ) {
            errs.push('messageForCustomerService must be between 5 and 500 characters');
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }

          const c = store.cases.get(pathCaseId);
          if (!c) {
            throw new HttpError(404, 'NOT_FOUND', 'Case not found');
          }
          if (c.status !== 'INVESTIGATING') {
            throw new HttpError(
              409,
              'CASE_INVALID_STATE',
              `Additional evidence cannot be requested from case status ${c.status}`,
            );
          }

          const now = new Date().toISOString();
          const prevStatus = c.status;
          c.status = 'WAITING_FOR_EVIDENCE';
          c.requestedEvidenceType = body.requestType;
          c.evidenceRequestNote = messageForCustomerService;
          c.updatedAt = now;

          const transitionedRuns = [];
          for (const run of store.agentRuns.values()) {
            if (
              run.caseId === pathCaseId &&
              (run.status === 'QUEUED' || run.status === 'RUNNING')
            ) {
              run.status = 'NEEDS_INPUT';
              run.finishedAt = now;
              run.lastActivityAt = now;
              run.updatedAt = now;
              // Deliberately do NOT touch run.startedAt (matching live backend!)
              transitionedRuns.push(run);
            }
          }

          recordAudit({
            actorType: 'AI_AGENT',
            action: 'EVIDENCE_REQUESTED',
            entityType: 'Case',
            entityId: pathCaseId,
            metadata: {
              previousStatus: prevStatus,
              newStatus: 'WAITING_FOR_EVIDENCE',
              requestedEvidenceType: body.requestType,
              messageForCustomerService,
            },
          });

          for (const run of transitionedRuns) {
            notifyRunWaiters(run);
          }

          out = sendJson(res, 200, {
            recorded: true,
            caseStatus: c.status,
            requestedEvidenceType: body.requestType,
          });
          break;
        }

        case 'POST_EVENT': {
          if (!isValidUuid(pathRunId)) {
            throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed');
          }
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(
            body,
            new Set(['eventId', 'eventType', 'toolName', 'summary', 'details']),
          );
          const toolName =
            body.toolName === undefined || body.toolName === null
              ? body.toolName
              : trimIfString(body.toolName);
          const summary = trimIfString(body.summary);

          if (!isValidUuid(body.eventId)) {
            errs.push('eventId must be a UUID');
          }
          if (!AGENT_EVENT_TYPE_SET.has(body.eventType)) {
            errs.push(
              `eventType must be one of the following values: ${AGENT_EVENT_TYPES.join(', ')}`,
            );
          }
          if (toolName !== undefined && toolName !== null) {
            if (typeof toolName !== 'string' || toolName.length > 120) {
              errs.push('toolName must be a string shorter than or equal to 120 characters');
            }
          }
          if (typeof summary !== 'string' || summary.length < 3 || summary.length > 500) {
            errs.push('summary must be between 3 and 500 characters');
          }
          if (body.details !== undefined && body.details !== null) {
            if (!isPlainObject(body.details)) {
              errs.push('details must be an object');
            }
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }

          const run = store.agentRuns.get(pathRunId);
          if (!run) {
            throw new HttpError(404, 'NOT_FOUND', 'Agent run not found');
          }

          // Global eventId idempotency (even across terminal runs and different runIds)
          const existing = store.events.get(body.eventId);
          if (existing) {
            const isSame =
              existing.agentRunId === pathRunId &&
              existing.eventType === body.eventType &&
              (existing.toolName ?? null) === (toolName ?? null) &&
              existing.summary === summary &&
              canonicalJson(existing.details ?? null) ===
                canonicalJson(body.details ?? null);
            if (!isSame) {
              throw new HttpError(
                409,
                'EVENT_ID_CONFLICT',
                'eventId already exists with a different payload',
              );
            }
            out = sendJson(res, 200, formatAgentEvent(existing));
            break;
          }

          const now = new Date().toISOString();
          const runEvents = store.eventsByRun.get(pathRunId) ?? [];
          const nextSequenceNo = runEvents.length + 1;
          const ev = {
            id: makeUuid(),
            eventId: body.eventId,
            agentRunId: pathRunId,
            sequenceNo: nextSequenceNo,
            eventType: body.eventType,
            toolName: toolName ?? null,
            summary,
            details:
              body.details !== undefined && body.details !== null
                ? cloneObj(body.details)
                : null,
            createdAt: now,
          };
          store.events.set(ev.eventId, ev);
          runEvents.push(ev);
          store.eventsByRun.set(pathRunId, runEvents);
          run.lastActivityAt = now;
          run.updatedAt = now;

          out = sendJson(res, 200, formatAgentEvent(ev));
          break;
        }

        case 'PATCH_STATUS': {
          if (!isValidUuid(pathRunId)) {
            throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed');
          }
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(
            body,
            new Set(['status', 'failureCode', 'failureMessage']),
          );
          if (!AGENT_ALLOWED_STATUS_SET.has(body.status)) {
            errs.push(
              `status must be one of the following values: ${AGENT_ALLOWED_RUN_STATUSES.join(', ')}`,
            );
          }
          if (body.failureCode !== undefined && body.failureCode !== null) {
            if (typeof body.failureCode !== 'string' || body.failureCode.length > 100) {
              errs.push('failureCode must be a string shorter than or equal to 100 characters');
            }
          }
          if (body.failureMessage !== undefined && body.failureMessage !== null) {
            if (typeof body.failureMessage !== 'string' || body.failureMessage.length > 1000) {
              errs.push('failureMessage must be a string shorter than or equal to 1000 characters');
            }
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }

          const run = store.agentRuns.get(pathRunId);
          if (!run) {
            throw new HttpError(404, 'NOT_FOUND', 'Agent run not found');
          }

          const now = new Date().toISOString();
          if (run.status === body.status) {
            if (run.status === 'RUNNING') {
              run.lastActivityAt = now;
              run.updatedAt = now;
              run.heartbeatCount += 1;
            }
            out = sendJson(res, 200, formatRunSummary(run));
            break;
          }

          const allowedNext = ALLOWED_STATUS_TRANSITIONS[run.status] ?? [];
          if (!allowedNext.includes(body.status)) {
            throw new HttpError(
              409,
              'INVALID_STATE_TRANSITION',
              `Cannot transition agent run from ${run.status} to ${body.status}`,
            );
          }

          const prevStatus = run.status;
          const isFinishing = FINISHING_RUN_STATUSES.has(body.status);
          run.status = body.status;
          run.failureCode = body.failureCode ?? null;
          run.failureMessage = body.failureMessage ?? null;
          run.startedAt = run.startedAt ?? now;
          run.lastActivityAt = now;
          run.updatedAt = now;
          run.finishedAt = isFinishing ? now : null;

          const c = store.cases.get(run.caseId);
          if (c && c.status === 'INVESTIGATING') {
            if (body.status === 'NEEDS_INPUT') {
              c.status = 'WAITING_FOR_EVIDENCE';
              c.updatedAt = now;
            } else if (body.status === 'NEEDS_MANUAL_REVIEW') {
              c.status = 'NEEDS_MANUAL_REVIEW';
              c.updatedAt = now;
            } else if (body.status === 'COMPLETED') {
              c.status = 'AWAITING_APPROVAL';
              c.updatedAt = now;
            } else if (body.status === 'FAILED') {
              if (!store.proposalsByRun.has(pathRunId)) {
                c.status = 'OPEN';
                c.updatedAt = now;
              }
            }
          }

          recordAudit({
            actorType: 'AI_AGENT',
            action: `AGENT_RUN_${body.status}`,
            entityType: 'AgentRun',
            entityId: pathRunId,
            metadata: {
              caseId: run.caseId,
              previousStatus: prevStatus,
              newStatus: body.status,
              failureCode: run.failureCode,
              failureMessage: run.failureMessage,
            },
          });

          notifyRunWaiters(run);
          out = sendJson(res, 200, formatRunSummary(run));
          break;
        }

        case 'POST_PROPOSAL': {
          if (!isValidUuid(pathRunId)) {
            throw new HttpError(400, 'VALIDATION_ERROR', 'Request validation failed');
          }
          const body = validateBodyObject(parsedBody, rawBody);
          const errs = checkUnknownKeys(
            body,
            new Set([
              'proposalType',
              'summary',
              'rationale',
              'supportingFacts',
              'evidenceIds',
              'action',
              'customerMessageDraft',
            ]),
          );
          const summary = trimIfString(body.summary);
          const rationale = trimIfString(body.rationale);
          const customerMessageDraft =
            body.customerMessageDraft === undefined || body.customerMessageDraft === null
              ? body.customerMessageDraft
              : trimIfString(body.customerMessageDraft);

          if (!PROPOSAL_TYPE_SET.has(body.proposalType)) {
            errs.push(
              `proposalType must be one of the following values: ${PROPOSAL_TYPES.join(', ')}`,
            );
          }
          if (typeof summary !== 'string' || summary.length < 10 || summary.length > 300) {
            errs.push('summary must be between 10 and 300 characters');
          }
          if (typeof rationale !== 'string' || rationale.length < 10 || rationale.length > 1000) {
            errs.push('rationale must be between 10 and 1000 characters');
          }
          if (!Array.isArray(body.supportingFacts)) {
            errs.push('supportingFacts must be an array');
          } else {
            body.supportingFacts.forEach((fact, idx) => {
              if (!isPlainObject(fact)) {
                errs.push(`supportingFacts.${idx} must be an object`);
                return;
              }
              for (const k of Object.keys(fact)) {
                if (k !== 'key' && k !== 'value' && k !== 'source') {
                  errs.push(`supportingFacts.${idx}.${k} should not exist`);
                }
              }
              if (typeof fact.key !== 'string' || fact.key.length < 1 || fact.key.length > 100) {
                errs.push(`supportingFacts.${idx}.key must be between 1 and 100 characters`);
              }
              if (!('value' in fact)) {
                errs.push(`supportingFacts.${idx}.value is required`);
              }
              if (
                typeof fact.source !== 'string' ||
                fact.source.length < 1 ||
                fact.source.length > 100
              ) {
                errs.push(`supportingFacts.${idx}.source must be between 1 and 100 characters`);
              }
            });
          }
          if (!Array.isArray(body.evidenceIds)) {
            errs.push('evidenceIds must be an array');
          } else if (!body.evidenceIds.every((id) => isValidUuid(id))) {
            errs.push('each value in evidenceIds must be a UUID');
          }
          if (!isPlainObject(body.action)) {
            errs.push('action must be an object');
          }
          if (customerMessageDraft !== undefined && customerMessageDraft !== null) {
            if (typeof customerMessageDraft !== 'string' || customerMessageDraft.length > 2000) {
              errs.push('customerMessageDraft must be a string shorter than or equal to 2000 characters');
            }
          }
          if (errs.length > 0) {
            throw new HttpError(
              400,
              'VALIDATION_ERROR',
              'Request validation failed',
              errs.map((message) => ({ message })),
            );
          }

          // Exact validation order 1..11 from SolvioAI-Backend proposals.service.ts
          // 1. Validate action shape & match proposalType
          const normalizedAction = validateAction(body.proposalType, body.action);

          // 2. Check existing proposal for runId FIRST (idempotency via canonicalJson)
          const existingProposalId = store.proposalsByRun.get(pathRunId);
          if (existingProposalId) {
            const existing = store.proposals.get(existingProposalId);
            const isSame =
              existing.proposalType === body.proposalType &&
              existing.summary === summary &&
              existing.rationale === rationale &&
              canonicalJson(existing.supportingFacts) ===
                canonicalJson(body.supportingFacts) &&
              canonicalJson(existing.evidenceIds) === canonicalJson(body.evidenceIds) &&
              canonicalJson(existing.actionPayload) === canonicalJson(normalizedAction) &&
              (existing.customerMessageDraft ?? null) === (customerMessageDraft ?? null);
            if (!isSame) {
              throw new HttpError(
                409,
                'PROPOSAL_ALREADY_EXISTS',
                'A different proposal already exists for this agent run',
              );
            }
            out = sendJson(res, proposalReplayStatus, {
              ...enrichProposal(existing),
              duplicate: true,
            });
            break;
          }

          // 3. Find run
          const run = store.agentRuns.get(pathRunId);
          if (!run) {
            throw new HttpError(404, 'NOT_FOUND', 'Agent run not found');
          }

          // 4. Run must be RUNNING
          if (run.status !== 'RUNNING') {
            throw new HttpError(
              409,
              'RUN_NOT_RUNNING',
              `Agent run is not RUNNING (${run.status})`,
            );
          }

          // 5. Case must be INVESTIGATING
          const c = store.cases.get(run.caseId);
          if (!c || c.status !== 'INVESTIGATING') {
            throw new HttpError(
              409,
              'CASE_NOT_INVESTIGATING',
              `Case is not INVESTIGATING (${c?.status ?? 'MISSING'})`,
            );
          }

          // 6. Verify evidenceIds belong to this case
          const caseEvidences = getCaseEvidencesSorted(c.id);
          if (body.evidenceIds.length > 0) {
            const caseEvSet = new Set(caseEvidences.map((e) => e.id));
            const allBelong = body.evidenceIds.every((id) => caseEvSet.has(id));
            if (!allBelong) {
              throw new HttpError(
                422,
                'INVALID_EVIDENCE_REF',
                'One or more evidenceIds do not belong to this case',
              );
            }
          }

          // 7. Evidence gate (DAMAGED_COMPONENT requires at least one DAMAGE_PHOTO)
          if (c.caseType === 'DAMAGED_COMPONENT') {
            const hasDamagePhoto = caseEvidences.some(
              (ev) => ev.evidenceType === 'DAMAGE_PHOTO',
            );
            if (!hasDamagePhoto) {
              throw new HttpError(
                422,
                'EVIDENCE_REQUIRED',
                'At least one DAMAGE_PHOTO is required before submitting a proposal',
              );
            }
          }

          // 8. Deterministic warranty check
          const warrantyEval = evaluateWarrantyForCase(c.id);
          if (warrantyEval.result !== 'ELIGIBLE') {
            throw new HttpError(
              422,
              'WARRANTY_INELIGIBLE',
              'Case warranty evaluation is not ELIGIBLE',
            );
          }

          // 9. Validate action target against BOM / quantity / stock / service slot
          const order = store.orders.get(c.orderId);
          const orderItem = store.orderItems.get(c.orderItemId);
          if (normalizedAction.type === 'SHIP_REPLACEMENT_COMPONENT') {
            const bomIds = new Set(
              store.bom
                .filter((b) => b.productId === orderItem.productId)
                .map((b) => b.componentId),
            );
            if (!bomIds.has(normalizedAction.componentId)) {
              throw new HttpError(
                422,
                'INVALID_COMPONENT',
                'componentId is not part of the order item product BOM',
              );
            }
            if (c.componentId && c.componentId !== normalizedAction.componentId) {
              throw new HttpError(
                422,
                'INVALID_COMPONENT',
                'componentId does not match the component recorded on the case',
              );
            }
            if (normalizedAction.quantity > c.affectedQuantity) {
              throw new HttpError(
                400,
                'VALIDATION_ERROR',
                `action.quantity (${normalizedAction.quantity}) cannot exceed case affectedQuantity (${c.affectedQuantity})`,
              );
            }
            const wh = store.warehouses.get(normalizedAction.sourceWarehouseId);
            const stock = store.stocks.get(
              `${normalizedAction.sourceWarehouseId}:${normalizedAction.componentId}`,
            );
            const available =
              wh && wh.isActive && stock
                ? stock.quantityOnHand - stock.quantityReserved
                : 0;
            if (available < normalizedAction.quantity) {
              throw new HttpError(
                422,
                'INSUFFICIENT_STOCK',
                'Insufficient available stock at the selected warehouse',
              );
            }
          } else {
            const slot = store.serviceSlots.get(normalizedAction.serviceSlotId);
            if (
              !slot ||
              !slot.isActive ||
              slot.serviceAreaCode !== order.serviceAreaCode ||
              slot.capacity - slot.bookedCount <= 0
            ) {
              throw new HttpError(
                422,
                'SLOT_UNAVAILABLE',
                'Selected service slot is not valid or has no remaining capacity',
              );
            }
          }

          // 10. Mark any prior PENDING_APPROVAL proposals for this case as STALE
          const now = new Date().toISOString();
          for (const prev of store.proposals.values()) {
            if (prev.caseId === c.id && prev.status === 'PENDING_APPROVAL') {
              prev.status = 'STALE';
              prev.updatedAt = now;
            }
          }

          // 11. Persist proposal, move Case -> AWAITING_APPROVAL, Run -> COMPLETED
          const proposal = {
            id: makeUuid(),
            caseId: c.id,
            agentRunId: run.id,
            proposalType: body.proposalType,
            status: 'PENDING_APPROVAL',
            summary,
            rationale,
            supportingFacts: cloneObj(body.supportingFacts),
            evidenceIds: [...body.evidenceIds],
            actionPayload: cloneObj(normalizedAction),
            customerMessageDraft: customerMessageDraft ?? null,
            createdAt: now,
            updatedAt: now,
          };
          store.proposals.set(proposal.id, proposal);
          store.proposalsByRun.set(run.id, proposal.id);

          c.status = 'AWAITING_APPROVAL';
          c.updatedAt = now;

          run.status = 'COMPLETED';
          run.finishedAt = now;
          run.lastActivityAt = now;
          run.updatedAt = now;

          recordAudit({
            actorType: 'AI_AGENT',
            action: 'PROPOSAL_CREATED',
            entityType: 'ResolutionProposal',
            entityId: proposal.id,
            metadata: {
              caseId: c.id,
              agentRunId: run.id,
              proposalType: proposal.proposalType,
            },
          });

          notifyRunWaiters(run);
          out = sendJson(res, 201, {
            ...enrichProposal(proposal),
            duplicate: false,
          });
          break;
        }

        default:
          throw new HttpError(404, 'NOT_FOUND', `Cannot ${method} ${pathname}`);
      }

      finalize(out);
    } catch (err) {
      if (err instanceof HttpError) {
        const out = sendJson(res, err.status, {
          error: {
            code: err.code,
            message: err.message,
            ...(err.details ? { details: err.details } : {}),
            requestId,
          },
        });
        finalize(out);
        return;
      }
      const out = sendJson(res, 500, {
        error: {
          code: 'INTERNAL_ERROR',
          message: 'Unexpected server error',
          requestId,
        },
      });
      finalize(out);
    }
  }

  let evSeq = 0;

  function addEvidenceInternal(caseId, evidenceInput = {}) {
    const c = store.cases.get(caseId);
    if (!c) {
      throw new Error(`MockCore: case not found: ${caseId}`);
    }
    const meta = buildEvidenceMeta(evidenceInput);
    const ev = {
      ...meta,
      caseId,
      seq: evSeq++,
    };
    store.evidences.set(ev.id, ev);
    recordAudit({
      actorUserId: ev.uploadedByUserId,
      actorType: 'USER',
      action: 'EVIDENCE_UPLOADED',
      entityType: 'CaseEvidence',
      entityId: ev.id,
      metadata: {
        caseId,
        evidenceType: ev.evidenceType,
        mimeType: ev.mimeType,
        fileSizeBytes: ev.fileSizeBytes,
      },
    });
    return cloneObj(ev);
  }

  const api = {
    store,

    get url() {
      return baseUrl;
    },

    get port() {
      return server?.address()?.port ?? 0;
    },

    async start() {
      if (server) return api;
      server = http.createServer((req, res) => {
        handleRequest(req, res).catch(() => {
          if (!res.headersSent) {
            res.writeHead(500, { 'Content-Type': 'application/json' });
          }
          if (!res.writableEnded) {
            res.end(JSON.stringify({ error: { code: 'INTERNAL_ERROR', message: 'Unhandled mock error', requestId: makeUuid() } }));
          }
        });
      });
      await new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, '127.0.0.1', resolve);
      });
      const addr = server.address();
      baseUrl = `http://127.0.0.1:${addr.port}`;
      return api;
    },

    async close() {
      for (const timer of activeTimers) {
        clearTimeout(timer);
      }
      activeTimers.clear();
      for (const waiter of callWaiters) {
        waiter.reject(new Error('MockCore closed before matching call arrived'));
      }
      callWaiters.clear();
      for (const waiter of runWaiters) {
        waiter.reject(new Error('MockCore closed before run reached terminal status'));
      }
      runWaiters.clear();
      if (!server) return;
      const s = server;
      server = null;
      baseUrl = '';
      s.closeAllConnections?.();
      await new Promise((resolve) => s.close(() => resolve()));
    },

    setIncludeZeroCapacitySlots(flag) {
      includeZeroCapacitySlots = Boolean(flag);
    },

    seedCase(opts = {}) {
      const orderId = opts.orderId ?? ORDERS.ORD_DEMO_001.id;
      let orderItemId = opts.orderItemId;
      if (!orderItemId) {
        const match = [...store.orderItems.values()].find((item) => item.orderId === orderId);
        if (!match) {
          throw new Error(`MockCore: no orderItem found for orderId ${orderId}`);
        }
        orderItemId = match.id;
      }
      const now = new Date().toISOString();
      const id = opts.id ?? makeUuid();
      caseSeq += 1;
      const record = {
        id,
        caseNumber: opts.caseNumber ?? `CASE-E2E-${String(caseSeq).padStart(4, '0')}`,
        orderId,
        orderItemId,
        componentId: opts.componentId ?? null,
        createdByUserId: opts.createdByUserId ?? USERS.CS.id,
        caseType: opts.caseType ?? 'MISSING_COMPONENT',
        affectedQuantity: opts.affectedQuantity ?? 1,
        description: opts.description ?? 'Missing component reported by customer.',
        status: opts.status ?? 'OPEN',
        requestedEvidenceType: opts.requestedEvidenceType ?? null,
        evidenceRequestNote: opts.evidenceRequestNote ?? null,
        createdAt: opts.createdAt ?? now,
        updatedAt: opts.updatedAt ?? opts.createdAt ?? now,
      };
      store.cases.set(id, record);
      if (Array.isArray(opts.evidences)) {
        for (const ev of opts.evidences) {
          addEvidenceInternal(id, ev);
        }
      }
      return cloneObj(record);
    },

    setStock(warehouseId, componentId, onHand, reserved = 0) {
      store.stocks.set(`${warehouseId}:${componentId}`, {
        warehouseId,
        componentId,
        quantityOnHand: onHand,
        quantityReserved: reserved,
      });
    },

    setSlotBooking(slotId, bookedCount) {
      const slot = store.serviceSlots.get(slotId);
      if (!slot) {
        throw new Error(`MockCore: service slot not found: ${slotId}`);
      }
      slot.bookedCount = bookedCount;
    },

    setOrderDeliveredAt(orderId, deliveredAt) {
      const order = store.orders.get(orderId);
      if (!order) {
        throw new Error(`MockCore: order not found: ${orderId}`);
      }
      order.deliveredAt = deliveredAt;
    },

    addWarrantyPolicy(policy) {
      const record = {
        id: policy.id ?? makeUuid(),
        productCategory: policy.productCategory,
        warrantyDays: policy.warrantyDays ?? 365,
        coversMissingComponent: policy.coversMissingComponent ?? true,
        coversDamagedComponent: policy.coversDamagedComponent ?? true,
        isActive: policy.isActive ?? true,
        effectiveFrom: policy.effectiveFrom ?? '2025-01-01T00:00:00.000Z',
        effectiveUntil: policy.effectiveUntil ?? null,
      };
      store.warrantyPolicies.set(record.id, record);
      return cloneObj(record);
    },

    setWarrantyPolicy(policyId, patch) {
      const pol = store.warrantyPolicies.get(policyId);
      if (!pol) {
        throw new Error(`MockCore: warranty policy not found: ${policyId}`);
      }
      Object.assign(pol, patch);
      return cloneObj(pol);
    },

    addEvidence(caseId, evidence) {
      return addEvidenceInternal(caseId, evidence);
    },

    /**
     * Mirrors SolvioAI-Backend EvidencesService.uploadEvidence() auto-reopen behavior:
     * When gate becomes satisfied and Case.status === 'WAITING_FOR_EVIDENCE',
     * clears requestedEvidenceType/evidenceRequestNote and sets Case.status = 'OPEN'.
     */
    uploadEvidenceAndMaybeReopen(caseId, evidence) {
      const created = addEvidenceInternal(caseId, evidence);
      const c = store.cases.get(caseId);
      const allTypes = getCaseEvidencesSorted(caseId).map((e) => e.evidenceType);
      const gate = computeEvidenceGate(c.caseType, allTypes);
      if (gate.satisfied && c.status === 'WAITING_FOR_EVIDENCE') {
        c.status = 'OPEN';
        c.requestedEvidenceType = null;
        c.evidenceRequestNote = null;
        c.updatedAt = new Date().toISOString();
        recordAudit({
          actorUserId: created.uploadedByUserId,
          actorType: 'SYSTEM',
          action: 'CASE_REOPENED_AFTER_EVIDENCE',
          entityType: 'Case',
          entityId: caseId,
          metadata: {
            previousStatus: 'WAITING_FOR_EVIDENCE',
            newStatus: 'OPEN',
          },
        });
      }
      return {
        evidence: created,
        caseStatus: c.status,
        gateSatisfied: gate.satisfied,
      };
    },

    createRun(caseId, runId = makeUuid(), status = 'QUEUED') {
      const c = store.cases.get(caseId);
      if (!c) {
        throw new Error(`MockCore: case not found: ${caseId}`);
      }
      const now = new Date().toISOString();
      const run = {
        id: runId,
        caseId,
        status,
        startedAt: status === 'RUNNING' ? now : null,
        finishedAt: FINISHING_RUN_STATUSES.has(status) ? now : null,
        lastActivityAt: now,
        failureCode: null,
        failureMessage: null,
        createdByUserId: USERS.CS.id,
        heartbeatCount: 0,
        createdAt: now,
        updatedAt: now,
      };
      store.agentRuns.set(runId, run);
      store.eventsByRun.set(runId, []);
      if (status === 'QUEUED' || status === 'RUNNING') {
        c.status = 'INVESTIGATING';
        c.updatedAt = now;
      }
      recordAudit({
        actorUserId: USERS.CS.id,
        actorType: 'USER',
        action: 'AGENT_RUN_STARTED',
        entityType: 'AgentRun',
        entityId: runId,
        metadata: { caseId },
      });
      return formatRunSnapshot(run);
    },

    markProposalStaleAndReopenCase(proposalId, reason = 'Source data changed; insufficient available stock for this proposal') {
      const proposal = store.proposals.get(proposalId);
      if (!proposal) {
        throw new Error(`MockCore: proposal not found: ${proposalId}`);
      }
      const now = new Date().toISOString();
      proposal.status = 'STALE';
      proposal.updatedAt = now;
      const c = store.cases.get(proposal.caseId);
      if (c && c.status === 'AWAITING_APPROVAL') {
        c.status = 'OPEN';
        c.updatedAt = now;
      }
      recordAudit({
        actorUserId: USERS.SUPERVISOR.id,
        actorType: 'SYSTEM',
        action: 'PROPOSAL_STALE',
        entityType: 'ResolutionProposal',
        entityId: proposal.id,
        metadata: {
          caseId: proposal.caseId,
          reason,
        },
      });
      return {
        proposal: enrichProposal(proposal),
        caseStatus: c?.status ?? null,
      };
    },

    getCase(caseId) {
      return cloneObj(store.cases.get(caseId) ?? null);
    },

    getRun(runId) {
      const run = store.agentRuns.get(runId);
      return run ? formatRunSnapshot(run) : null;
    },

    getEvents(runId) {
      const list = store.eventsByRun.get(runId) ?? [];
      return list.map((ev) => formatAgentEvent(ev));
    },

    getProposals(runId) {
      const pid = store.proposalsByRun.get(runId);
      if (!pid) return [];
      const p = store.proposals.get(pid);
      return p ? [enrichProposal(p)] : [];
    },

    getAllProposalsForCase(caseId) {
      const list = [];
      for (const p of store.proposals.values()) {
        if (p.caseId === caseId) {
          list.push(p);
        }
      }
      list.sort((a, b) => b.createdAt.localeCompare(a.createdAt));
      return list.map((p) => enrichProposal(p));
    },

    getAuditLogs() {
      return cloneObj(store.auditLogs);
    },

    getCalls() {
      return cloneObj(calls);
    },

    getSecretLeaks() {
      return cloneObj(secretLeaks);
    },

    injectFault(rule) {
      faults.push({
        method: rule.method ?? null,
        pathPattern: rule.pathPattern ?? null,
        caseId: rule.caseId ?? null,
        runId: rule.runId ?? null,
        remaining: rule.times ?? 1,
        status: rule.status,
        code: rule.code,
        message: rule.message,
        retryAfter: rule.retryAfter,
        headers: rule.headers,
        delayMs: rule.delayMs ?? 0,
        rawBody: rule.rawBody,
        contentType: rule.contentType,
        dropConnection: Boolean(rule.dropConnection),
        customHandler: rule.customHandler,
      });
    },

    resetFaults() {
      faults.length = 0;
    },

    resetCalls() {
      calls.length = 0;
      secretLeaks.length = 0;
    },

    waitForRunTerminal(runId, timeoutMs = 10000) {
      const existing = store.agentRuns.get(runId);
      if (existing && FINISHING_RUN_STATUSES.has(existing.status)) {
        return Promise.resolve(formatRunSnapshot(existing));
      }
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          runWaiters.delete(waiter);
          activeTimers.delete(timer);
          reject(
            new Error(
              `Timed out after ${timeoutMs}ms waiting for run ${runId} to reach terminal status (current: ${store.agentRuns.get(runId)?.status ?? 'MISSING'})`,
            ),
          );
        }, timeoutMs);
        const waiter = { runId, timer, resolve, reject };
        activeTimers.add(timer);
        runWaiters.add(waiter);
      });
    },

    waitForCall(predicate, timeoutMs = 10000) {
      const existing = calls.find(predicate);
      if (existing) {
        return Promise.resolve(cloneObj(existing));
      }
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          callWaiters.delete(waiter);
          activeTimers.delete(timer);
          reject(new Error(`Timed out after ${timeoutMs}ms waiting for matching MockCore call`));
        }, timeoutMs);
        const waiter = { predicate, timer, resolve, reject };
        activeTimers.add(timer);
        callWaiters.add(waiter);
      });
    },
  };

  return api;
}
