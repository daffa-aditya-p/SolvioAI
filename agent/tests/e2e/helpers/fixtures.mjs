import { randomBytes, randomUUID } from 'node:crypto';

/**
 * Exact fixed seed fixtures from kai-zenn/SolvioAI-Backend (43c3e4a) prisma/seed.ts.
 * All exported fixture objects are deeply frozen to prevent accidental cross-test mutation.
 */
function deepFreeze(value) {
  if (value === null || typeof value !== 'object') {
    return value;
  }
  if (Object.isFrozen(value)) {
    return value;
  }
  for (const key of Object.keys(value)) {
    deepFreeze(value[key]);
  }
  return Object.freeze(value);
}

export const USERS = deepFreeze({
  CS: {
    id: '11111111-1111-4111-8111-111111111101',
    email: 'cs@solvio.local',
    fullName: 'Citra Sales',
    role: 'CUSTOMER_SERVICE',
  },
  SUPERVISOR: {
    id: '11111111-1111-4111-8111-111111111102',
    email: 'supervisor@solvio.local',
    fullName: 'Bagus Supervisor',
    role: 'SUPERVISOR',
  },
});

export const CUSTOMERS = deepFreeze({
  ANDI: {
    id: '22222222-2222-4222-8222-222222222201',
    fullName: 'Andi Pratama',
    phone: '081200000001',
    email: 'andi@example.test',
  },
  SITI: {
    id: '22222222-2222-4222-8222-222222222202',
    fullName: 'Siti Lestari',
    phone: '081200000002',
    email: 'siti@example.test',
  },
  RINA: {
    id: '22222222-2222-4222-8222-222222222203',
    fullName: 'Rina Wijaya',
    phone: '081200000003',
    email: 'rina@example.test',
  },
});

export const PRODUCTS = deepFreeze({
  TABLE_001: {
    id: '33333333-3333-4333-8333-333333333301',
    sku: 'TABLE-001',
    name: 'Meja Modular A',
    category: 'TABLE',
    isActive: true,
  },
  CHAIR_001: {
    id: '33333333-3333-4333-8333-333333333302',
    sku: 'CHAIR-001',
    name: 'Kursi Kerja B',
    category: 'CHAIR',
    isActive: true,
  },
});

export const COMPONENTS = deepFreeze({
  LEG_001: {
    id: '44444444-4444-4444-8444-444444444401',
    sku: 'LEG-001',
    name: 'Kaki meja',
    requiresTechnician: false,
    isActive: true,
  },
  HINGE_002: {
    id: '44444444-4444-4444-8444-444444444402',
    sku: 'HINGE-002',
    name: 'Engsel pintu',
    requiresTechnician: false,
    isActive: true,
  },
  PANEL_TOP_01: {
    id: '44444444-4444-4444-8444-444444444403',
    sku: 'PANEL-TOP-01',
    name: 'Panel atas meja',
    requiresTechnician: true,
    isActive: true,
  },
  SCREW_M6: {
    id: '44444444-4444-4444-8444-444444444404',
    sku: 'SCREW-M6',
    name: 'Baut M6',
    requiresTechnician: false,
    isActive: true,
  },
  CHAIR_GAS_LIFT: {
    id: '44444444-4444-4444-8444-444444444405',
    sku: 'CHAIR-GAS-LIFT',
    name: 'Gas lift kursi',
    requiresTechnician: true,
    isActive: true,
  },
});

export const BOM = deepFreeze([
  {
    productId: PRODUCTS.TABLE_001.id,
    componentId: COMPONENTS.LEG_001.id,
    quantityPerProduct: 4,
    isRequired: true,
  },
  {
    productId: PRODUCTS.TABLE_001.id,
    componentId: COMPONENTS.HINGE_002.id,
    quantityPerProduct: 2,
    isRequired: true,
  },
  {
    productId: PRODUCTS.TABLE_001.id,
    componentId: COMPONENTS.PANEL_TOP_01.id,
    quantityPerProduct: 1,
    isRequired: true,
  },
  {
    productId: PRODUCTS.TABLE_001.id,
    componentId: COMPONENTS.SCREW_M6.id,
    quantityPerProduct: 8,
    isRequired: true,
  },
  {
    productId: PRODUCTS.CHAIR_001.id,
    componentId: COMPONENTS.CHAIR_GAS_LIFT.id,
    quantityPerProduct: 1,
    isRequired: true,
  },
  {
    productId: PRODUCTS.CHAIR_001.id,
    componentId: COMPONENTS.SCREW_M6.id,
    quantityPerProduct: 4,
    isRequired: true,
  },
]);

export const WAREHOUSES = deepFreeze({
  WH_JKT_01: {
    id: '55555555-5555-4555-8555-555555555501',
    code: 'WH-JKT-01',
    name: 'Jakarta Selatan',
    serviceAreaCode: 'JKT-SOUTH',
    priority: 1,
    isActive: true,
  },
  WH_JKT_02: {
    id: '55555555-5555-4555-8555-555555555502',
    code: 'WH-JKT-02',
    name: 'Jakarta Timur',
    serviceAreaCode: 'JKT-EAST',
    priority: 2,
    isActive: true,
  },
  WH_BDG_01: {
    id: '55555555-5555-4555-8555-555555555503',
    code: 'WH-BDG-01',
    name: 'Bandung',
    serviceAreaCode: 'BDG',
    priority: 3,
    isActive: true,
  },
});

/** Exact 8 InventoryStock rows from prisma/seed.ts (WH_BDG_01 has 0 rows). */
export const STOCKS = deepFreeze([
  {
    warehouseId: WAREHOUSES.WH_JKT_01.id,
    componentId: COMPONENTS.LEG_001.id,
    quantityOnHand: 0,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_02.id,
    componentId: COMPONENTS.LEG_001.id,
    quantityOnHand: 5,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_01.id,
    componentId: COMPONENTS.HINGE_002.id,
    quantityOnHand: 10,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_01.id,
    componentId: COMPONENTS.PANEL_TOP_01.id,
    quantityOnHand: 0,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_02.id,
    componentId: COMPONENTS.PANEL_TOP_01.id,
    quantityOnHand: 2,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_01.id,
    componentId: COMPONENTS.SCREW_M6.id,
    quantityOnHand: 100,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_01.id,
    componentId: COMPONENTS.CHAIR_GAS_LIFT.id,
    quantityOnHand: 0,
    quantityReserved: 0,
  },
  {
    warehouseId: WAREHOUSES.WH_JKT_02.id,
    componentId: COMPONENTS.CHAIR_GAS_LIFT.id,
    quantityOnHand: 0,
    quantityReserved: 0,
  },
]);

export const ORDERS = deepFreeze({
  ORD_DEMO_001: {
    id: '66666666-6666-4666-8666-666666666601',
    orderNumber: 'ORD-DEMO-001',
    customerId: CUSTOMERS.ANDI.id,
    purchasedAt: '2026-12-01T02:00:00.000Z',
    deliveredAt: '2026-12-05T04:00:00.000Z',
    status: 'DELIVERED',
    serviceAreaCode: 'JKT-SOUTH',
  },
  ORD_DEMO_002: {
    id: '66666666-6666-4666-8666-666666666602',
    orderNumber: 'ORD-DEMO-002',
    customerId: CUSTOMERS.SITI.id,
    purchasedAt: '2026-12-02T02:00:00.000Z',
    deliveredAt: '2026-12-06T04:00:00.000Z',
    status: 'DELIVERED',
    serviceAreaCode: 'JKT-SOUTH',
  },
  ORD_DEMO_003: {
    id: '66666666-6666-4666-8666-666666666603',
    orderNumber: 'ORD-DEMO-003',
    customerId: CUSTOMERS.RINA.id,
    purchasedAt: '2025-12-10T02:00:00.000Z',
    deliveredAt: '2025-12-14T04:00:00.000Z',
    status: 'DELIVERED',
    serviceAreaCode: 'JKT-EAST',
  },
});

export const ORDER_ITEMS = deepFreeze({
  ITEM_001: {
    id: '77777777-7777-4777-8777-777777777701',
    orderId: ORDERS.ORD_DEMO_001.id,
    productId: PRODUCTS.TABLE_001.id,
    quantity: 1,
  },
  ITEM_002: {
    id: '77777777-7777-4777-8777-777777777702',
    orderId: ORDERS.ORD_DEMO_002.id,
    productId: PRODUCTS.CHAIR_001.id,
    quantity: 1,
  },
  ITEM_003: {
    id: '77777777-7777-4777-8777-777777777703',
    orderId: ORDERS.ORD_DEMO_003.id,
    productId: PRODUCTS.TABLE_001.id,
    quantity: 1,
  },
});

export const WARRANTY_POLICIES = deepFreeze({
  TABLE: {
    id: '88888888-8888-4888-8888-888888888801',
    productCategory: 'TABLE',
    warrantyDays: 365,
    coversMissingComponent: true,
    coversDamagedComponent: true,
    isActive: true,
    effectiveFrom: '2025-01-01T00:00:00.000Z',
    effectiveUntil: null,
  },
  CHAIR: {
    id: '88888888-8888-4888-8888-888888888802',
    productCategory: 'CHAIR',
    warrantyDays: 365,
    coversMissingComponent: true,
    coversDamagedComponent: true,
    isActive: true,
    effectiveFrom: '2025-01-01T00:00:00.000Z',
    effectiveUntil: null,
  },
});

export const SERVICE_SLOTS = deepFreeze({
  SLOT_JKT_SOUTH_1: {
    id: '99999999-9999-4999-8999-999999999901',
    serviceAreaCode: 'JKT-SOUTH',
    skillCode: 'FURNITURE_TECH',
    startsAt: '2027-01-19T02:00:00.000Z',
    endsAt: '2027-01-19T03:00:00.000Z',
    capacity: 1,
    bookedCount: 0,
    isActive: true,
  },
  SLOT_JKT_SOUTH_2: {
    id: '99999999-9999-4999-8999-999999999902',
    serviceAreaCode: 'JKT-SOUTH',
    skillCode: 'FURNITURE_TECH',
    startsAt: '2027-01-20T02:00:00.000Z',
    endsAt: '2027-01-20T03:00:00.000Z',
    capacity: 1,
    bookedCount: 0,
    isActive: true,
  },
  SLOT_JKT_SOUTH_FULL: {
    id: '99999999-9999-4999-8999-999999999903',
    serviceAreaCode: 'JKT-SOUTH',
    skillCode: 'FURNITURE_TECH',
    startsAt: '2027-01-21T02:00:00.000Z',
    endsAt: '2027-01-21T03:00:00.000Z',
    capacity: 1,
    bookedCount: 1,
    isActive: true,
  },
  SLOT_JKT_EAST_1: {
    id: '99999999-9999-4999-8999-999999999904',
    serviceAreaCode: 'JKT-EAST',
    skillCode: 'FURNITURE_TECH',
    startsAt: '2027-01-19T02:00:00.000Z',
    endsAt: '2027-01-19T03:00:00.000Z',
    capacity: 1,
    bookedCount: 0,
    isActive: true,
  },
  SLOT_BDG_1: {
    id: '99999999-9999-4999-8999-999999999905',
    serviceAreaCode: 'BDG',
    skillCode: 'FURNITURE_TECH',
    startsAt: '2027-01-23T02:00:00.000Z',
    endsAt: '2027-01-23T03:00:00.000Z',
    capacity: 1,
    bookedCount: 0,
    isActive: true,
  },
});

export const CASE_TYPES = Object.freeze([
  'MISSING_COMPONENT',
  'DAMAGED_COMPONENT',
]);

export const EVIDENCE_TYPES = Object.freeze([
  'DAMAGE_PHOTO',
  'COMPONENT_PHOTO',
  'ORDER_LABEL',
  'OTHER',
]);

export const CASE_STATUSES = Object.freeze([
  'OPEN',
  'INVESTIGATING',
  'WAITING_FOR_EVIDENCE',
  'AWAITING_APPROVAL',
  'NEEDS_MANUAL_REVIEW',
  'ACTION_IN_PROGRESS',
  'RESOLVED',
  'CLOSED',
]);

export const AGENT_RUN_STATUSES = Object.freeze([
  'QUEUED',
  'RUNNING',
  'COMPLETED',
  'NEEDS_INPUT',
  'NEEDS_MANUAL_REVIEW',
  'FAILED',
  'CANCELLED',
]);

export const AGENT_ALLOWED_RUN_STATUSES = Object.freeze([
  'RUNNING',
  'COMPLETED',
  'NEEDS_INPUT',
  'NEEDS_MANUAL_REVIEW',
  'FAILED',
]);

export const PROPOSAL_TYPES = Object.freeze([
  'SHIP_REPLACEMENT_COMPONENT',
  'SCHEDULE_TECHNICIAN',
]);

export const PROPOSAL_STATUSES = Object.freeze([
  'PENDING_APPROVAL',
  'APPROVED',
  'REJECTED',
  'STALE',
  'EXECUTED',
]);

export const WARRANTY_RESULTS = Object.freeze([
  'ELIGIBLE',
  'INELIGIBLE',
  'REVIEW_REQUIRED',
]);

export const AGENT_EVENT_TYPES = Object.freeze([
  'RUN_STARTED',
  'TOOL_CALL_STARTED',
  'TOOL_CALL_SUCCEEDED',
  'TOOL_CALL_FAILED',
  'FACT_IDENTIFIED',
  'REPLANNING_STARTED',
  'REPLANNING_COMPLETED',
  'EVIDENCE_REQUESTED',
  'PROPOSAL_CREATED',
  'RUN_STATUS_CHANGED',
  'AGENT_NOTE',
]);

export const ALLOWLISTED_TOOLS = Object.freeze([
  'get_case_context',
  'get_evidence_status',
  'evaluate_warranty',
  'search_inventory',
  'search_service_slots',
  'request_additional_evidence',
  'record_agent_event',
  'submit_resolution_proposal',
  'update_agent_run_status',
]);

export const FRONTEND_ATTENTION_REGEX =
  /tidak tersedia|tidak cukup|manual review|bukti tambahan|gagal|out of stock|unavailable|insufficient|additional evidence|failed/i;

export const UUID_REGEX =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const UUID_GLOBAL_REGEX =
  /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi;

/**
 * Byte-for-byte equivalent of SolvioAI-Backend canonicalJson().
 * - null / undefined -> 'null'
 * - primitives -> JSON.stringify(value)
 * - arrays -> order-preserving
 * - objects -> drop undefined values, sort keys with JS Array.prototype.sort()
 * - compact, no whitespace
 */
export function canonicalJson(value) {
  if (value === null || value === undefined) {
    return 'null';
  }
  if (typeof value !== 'object') {
    return JSON.stringify(value);
  }
  if (Array.isArray(value)) {
    return `[${value.map((item) => canonicalJson(item)).join(',')}]`;
  }
  const keys = Object.keys(value)
    .filter((key) => value[key] !== undefined)
    .sort();
  return `{${keys
    .map((key) => `${JSON.stringify(key)}:${canonicalJson(value[key])}`)
    .join(',')}}`;
}

export function isValidUuid(s) {
  return typeof s === 'string' && UUID_REGEX.test(s);
}

export function makeUuid() {
  return randomUUID();
}

export function makeSyntheticSecrets() {
  const gem = randomBytes(12).toString('hex');
  const c2a = randomBytes(12).toString('hex');
  const a2c = randomBytes(12).toString('hex');
  return {
    geminiApiKey: `e2e-gem-${gem}`,
    coreToAgentSecret: `e2e-c2a-${c2a}`,
    agentToCoreSecret: `e2e-a2c-${a2c}`,
  };
}

export function buildEvidenceMeta(overrides = {}) {
  return {
    id: overrides.id ?? makeUuid(),
    evidenceType: overrides.evidenceType ?? 'DAMAGE_PHOTO',
    originalFileName: overrides.originalFileName ?? 'damage-photo.jpg',
    mimeType: overrides.mimeType ?? 'image/jpeg',
    fileSizeBytes: overrides.fileSizeBytes ?? 24576,
    uploadedByUserId: overrides.uploadedByUserId ?? USERS.CS.id,
    createdAt: overrides.createdAt ?? overrides.uploadedAt ?? new Date().toISOString(),
  };
}

export function buildReplacementProposal({
  componentId = COMPONENTS.LEG_001.id,
  sourceWarehouseId = WAREHOUSES.WH_JKT_02.id,
  quantity = 1,
  summary = 'Ship replacement component from alternative warehouse with available stock.',
  rationale = 'Preferred warehouse had insufficient stock; replanned to WH-JKT-02 under active warranty.',
  supportingFacts = [
    { key: 'warranty', value: 'ELIGIBLE', source: 'evaluate_warranty' },
    { key: 'warehouseCode', value: 'WH-JKT-02', source: 'search_inventory' },
  ],
  evidenceIds = [],
  customerMessageDraft = 'Kami akan mengirim komponen pengganti dari gudang tersedia setelah disetujui supervisor.',
} = {}) {
  return {
    proposalType: 'SHIP_REPLACEMENT_COMPONENT',
    summary,
    rationale,
    supportingFacts,
    evidenceIds,
    action: {
      type: 'SHIP_REPLACEMENT_COMPONENT',
      componentId,
      quantity,
      sourceWarehouseId,
    },
    ...(customerMessageDraft !== undefined ? { customerMessageDraft } : {}),
  };
}

export function buildTechnicianProposal({
  serviceSlotId = SERVICE_SLOTS.SLOT_JKT_SOUTH_1.id,
  summary = 'Schedule furniture technician visit for component inspection and repair.',
  rationale = 'Component requires technician handling under active warranty and damage photo evidence is present.',
  supportingFacts = [
    { key: 'warranty', value: 'ELIGIBLE', source: 'evaluate_warranty' },
    { key: 'serviceSlotId', value: serviceSlotId, source: 'search_service_slots' },
  ],
  evidenceIds = [],
  customerMessageDraft = 'Teknisi kami akan dijadwalkan berkunjung pada slot tersedia setelah disetujui supervisor.',
} = {}) {
  return {
    proposalType: 'SCHEDULE_TECHNICIAN',
    summary,
    rationale,
    supportingFacts,
    evidenceIds,
    action: {
      type: 'SCHEDULE_TECHNICIAN',
      serviceSlotId,
    },
    ...(customerMessageDraft !== undefined ? { customerMessageDraft } : {}),
  };
}

/**
 * Extracts all unique UUID strings appearing in Gemini request contents (text and tool responses).
 */
export function extractUuidsFromGeminiRequest(body) {
  const found = [];
  const seen = new Set();
  const pushFromString = (str) => {
    if (typeof str !== 'string') return;
    const matches = str.match(UUID_GLOBAL_REGEX);
    if (!matches) return;
    for (const m of matches) {
      const lower = m.toLowerCase();
      if (!seen.has(lower)) {
        seen.add(lower);
        found.push(m);
      }
    }
  };

  const scanValue = (val) => {
    if (typeof val === 'string') {
      pushFromString(val);
    } else if (Array.isArray(val)) {
      for (const item of val) scanValue(item);
    } else if (val && typeof val === 'object') {
      for (const key of Object.keys(val)) scanValue(val[key]);
    }
  };

  const contents = body?.contents;
  if (Array.isArray(contents)) {
    for (const content of contents) {
      if (!Array.isArray(content?.parts)) continue;
      for (const part of content.parts) {
        if (typeof part?.text === 'string') {
          pushFromString(part.text);
        }
        if (part?.functionResponse !== undefined) {
          scanValue(part.functionResponse);
        }
        if (part?.functionCall !== undefined) {
          scanValue(part.functionCall);
        }
      }
    }
  }

  return found;
}

/**
 * Scans Gemini generateContent request contents text for UUIDs to correlate with a runId or caseId.
 * Prefers explicitly labeled runId/run_id values if present, otherwise returns the first UUID found.
 */
export function extractRunIdFromGeminiRequest(body) {
  const contents = body?.contents;
  if (Array.isArray(contents)) {
    const labeledRunRegex =
      /(?:run[_\s-]?id|agentRunId)["']?\s*[:=]\s*["']?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/i;
    for (const content of contents) {
      if (!Array.isArray(content?.parts)) continue;
      for (const part of content.parts) {
        if (typeof part?.text === 'string') {
          const m = part.text.match(labeledRunRegex);
          if (m) return m[1];
        }
      }
    }
  }
  const uuids = extractUuidsFromGeminiRequest(body);
  return uuids.length > 0 ? uuids[0] : null;
}
