import type { components } from './generated/solvio-v1';
import type {
  AgentRun,
  BomComponent,
  CaseListItem,
  EnrichedShipAction,
  EnrichedTechnicianAction,
  EvidenceItem,
  OrderDetail,
  OrderItem,
  OrderSummary,
  PaginatedResponse,
  ResolutionAction,
  ResolutionProposal,
  TimelineEvent,
  WorkspaceBomComponent,
  WorkspaceCaseDetail,
} from '../types/domain';

type Schemas = components['schemas'];
type OptionalFields<T, K extends keyof T> = Omit<T, K> & Partial<Pick<T, K>>;

export type QueueCase = Pick<CaseListItem, 'id' | 'caseNumber' | 'caseType' | 'status' | 'createdAt'> &
  Partial<Pick<CaseListItem, 'orderNumber' | 'customerCompany' | 'productName' | 'productSku' | 'componentCode' | 'componentName' | 'affectedQuantity'>>;
export type QueuePage = PaginatedResponse<QueueCase> & { hasNext?: boolean };
export type OrderSearchRow = OptionalFields<OrderSummary, 'contactName' | 'city' | 'primaryProductName'>;
type OrderComponentView = OptionalFields<BomComponent, 'category' | 'warehouseStockTotal' | 'unitWeightKg'>;
type OrderItemView = Omit<OptionalFields<OrderItem, 'sku' | 'productName' | 'variant'>, 'bomComponents'> &
  { bomComponents: OrderComponentView[] };
export type OrderDetailsView = Omit<OptionalFields<OrderDetail, 'contactName' | 'contactEmail' | 'shippingAddress' | 'city'>, 'items'> &
  { items: OrderItemView[] };

function formatSlotWindow(startsAt?: string, endsAt?: string): { scheduledDate: string; timeWindow: string } {
  if (!startsAt) {
    return { scheduledDate: 'Scheduled slot', timeWindow: 'TBD' };
  }
  const start = new Date(startsAt);
  if (Number.isNaN(start.getTime())) {
    return { scheduledDate: startsAt, timeWindow: endsAt ?? '' };
  }
  const scheduledDate = start.toLocaleDateString('en-CA');
  const hhmm = (d: Date) =>
    d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', hour12: false });
  const end = endsAt ? new Date(endsAt) : null;
  const timeWindow =
    end && !Number.isNaN(end.getTime()) ? `${hhmm(start)}–${hhmm(end)}` : hhmm(start);
  return { scheduledDate, timeWindow };
}

function formatSupportingFact(fact: unknown): string {
  if (typeof fact === 'string') return fact;
  if (!fact || typeof fact !== 'object') return String(fact ?? '');
  const obj = fact as Record<string, unknown>;
  if (typeof obj.text === 'string' && obj.text.trim()) return obj.text.trim();
  if (typeof obj.fact === 'string' && obj.fact.trim()) return obj.fact.trim();
  const label = typeof obj.key === 'string' ? obj.key : typeof obj.label === 'string' ? obj.label : '';
  const value = obj.value !== undefined && obj.value !== null ? String(obj.value) : '';
  const source = typeof obj.source === 'string' ? obj.source : '';
  if (label && value) {
    return source ? `${label}: ${value} (${source})` : `${label}: ${value}`;
  }
  return Object.entries(obj)
    .map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
    .join(' · ');
}

export function toCasePage(page: Schemas['PaginatedCases']): QueuePage {
  return {
    items: page.items,
    page: page.page,
    limit: page.limit,
    totalItems: page.total,
    totalPages: Math.max(1, Math.ceil(page.total / page.limit)),
    hasNext: page.hasNext,
  };
}

export function toOrderSummary(order: Schemas['OrderSummary']): OrderSearchRow {
  return {
    id: order.id,
    orderNumber: order.orderNumber,
    customerCompany: order.customerName,
    orderDate: order.purchasedAt,
    itemCount: order.itemCount,
  };
}

export function toOrderDetail(order: Schemas['OrderDetail']): OrderDetailsView {
  return {
    id: order.id,
    orderNumber: order.orderNumber,
    customerCompany: order.customerName,
    serviceArea: order.serviceAreaCode,
    orderDate: order.purchasedAt,
    items: order.items.map((item) => ({
      id: item.id,
      sku: item.product.sku,
      productName: item.product.name,
      quantityOrdered: item.quantity,
      bomComponents: item.components.map((component) => ({
        id: component.id,
        code: component.sku,
        name: component.name,
        quantityPerUnit: component.quantityPerProduct,
        replaceability: component.requiresTechnician ? 'TECHNICIAN_REQUIRED' : 'SHIPPABLE_PART',
      })),
    })),
  };
}

export function toEvidenceItem(ev: Schemas['CaseEvidence']): EvidenceItem {
  return {
    id: ev.id,
    caseId: ev.caseId,
    evidenceType: ev.evidenceType,
    fileName: ev.originalFileName || `${ev.evidenceType.toLowerCase()}-${ev.id.slice(0, 8)}`,
    mimeType: ev.mimeType,
    sizeBytes: ev.fileSizeBytes,
    uploadedAt: ev.uploadedAt,
  };
}

export function toTimelineEvent(ev: Schemas['TimelineEvent'], caseId: string): TimelineEvent {
  return {
    id: ev.id,
    caseId,
    category: ev.type,
    eventType: ev.subType || ev.type,
    title: ev.title,
    detail: ev.summary ?? null,
    actorLabel: ev.actorName || ev.actorType,
    occurredAt: ev.occurredAt,
    ...(ev.metadata ? { metadata: ev.metadata } : {}),
  };
}

export function extractLatestRunIdFromTimeline(timeline: Schemas['TimelineEvent'][]): string | null {
  for (let i = timeline.length - 1; i >= 0; i -= 1) {
    const runId = timeline[i]?.metadata?.runId;
    if (typeof runId === 'string' && runId.length === 36) {
      return runId;
    }
  }
  return null;
}

export function toAgentRunSummary(
  run: Schemas['AgentRunSummary'],
  timeline: TimelineEvent[] = [],
): AgentRun {
  const runEvents = timeline.filter(
    (evt) => evt.category === 'AGENT_EVENT' && evt.metadata?.runId === run.id,
  );
  const lastStep = runEvents[runEvents.length - 1];
  const label =
    lastStep?.detail ||
    lastStep?.title ||
    (run.status === 'QUEUED'
      ? 'Queued for KITO investigation…'
      : run.status === 'RUNNING'
        ? 'KITO is investigating order, evidence, and inventory…'
        : null);

  return {
    id: run.id,
    caseId: run.caseId,
    status: run.status,
    currentStepLabel: label,
    failureCode: run.failureCode ?? null,
    failureMessage: run.failureMessage ?? null,
    startedAt: run.startedAt ?? run.createdAt,
    updatedAt: run.finishedAt ?? run.startedAt ?? run.createdAt,
    finishedAt: run.finishedAt ?? null,
  };
}

export function toProposalDetail(p: Schemas['ProposalDetail']): ResolutionProposal {
  let action: EnrichedShipAction | EnrichedTechnicianAction;
  if (p.action.type === 'SHIP_REPLACEMENT_COMPONENT') {
    action = {
      componentId: p.action.componentId,
      componentName: p.action.componentName,
      quantity: p.action.quantity,
      warehouseId: p.action.sourceWarehouseId,
      warehouseName: p.action.warehouseName,
      ...(p.action.quantityAvailable !== undefined
        ? { availableStock: p.action.quantityAvailable }
        : {}),
    };
  } else {
    const { scheduledDate, timeWindow } = formatSlotWindow(p.action.startsAt, p.action.endsAt);
    action = {
      slotId: p.action.serviceSlotId,
      serviceArea: p.action.serviceAreaCode,
      scheduledDate,
      timeWindow,
      componentId: null,
      componentName: null,
    };
  }

  return {
    id: p.id,
    caseId: p.caseId,
    runId: p.agentRunId,
    proposalType: p.proposalType,
    status: p.status,
    summary: p.summary,
    rationale: p.rationale,
    supportingFacts: (p.supportingFacts ?? []).map(formatSupportingFact).filter(Boolean),
    action,
    customerMessageDraft: p.customerMessageDraft ?? null,
    createdAt: p.createdAt,
  };
}

export function toActionDetail(
  a: Schemas['ActionDetail'],
  relatedProposal?: ResolutionProposal | null,
  bomComponents: WorkspaceBomComponent[] = [],
): ResolutionAction {
  const shipProposalAction =
    relatedProposal?.proposalType === 'SHIP_REPLACEMENT_COMPONENT'
      ? (relatedProposal.action as EnrichedShipAction)
      : null;
  const techProposalAction =
    relatedProposal?.proposalType === 'SCHEDULE_TECHNICIAN'
      ? (relatedProposal.action as EnrichedTechnicianAction)
      : null;

  const replacementRequest = a.replacementRequest
    ? (() => {
        const comp = bomComponents.find((c) => c.id === a.replacementRequest?.componentId);
        return {
          id: a.replacementRequest.id ?? a.id,
          ...(comp?.code ? { componentCode: comp.code } : {}),
          componentName:
            shipProposalAction?.componentName ?? comp?.name ?? a.replacementRequest.componentId ?? 'Component',
          quantity: a.replacementRequest.quantity ?? shipProposalAction?.quantity ?? 1,
          warehouseName:
            shipProposalAction?.warehouseName ?? a.replacementRequest.warehouseId ?? 'Warehouse',
          status: a.replacementRequest.status ?? 'REQUESTED',
          requestedAt: a.executedAt,
          deliveredAt: a.completedAt ?? null,
        };
      })()
    : null;

  const serviceBooking = a.serviceBooking
    ? (() => {
        const { scheduledDate, timeWindow } = formatSlotWindow(
          a.serviceBooking.startsAt,
          a.serviceBooking.endsAt,
        );
        return {
          id: a.serviceBooking.id ?? a.id,
          ...(techProposalAction?.serviceArea ? { serviceArea: techProposalAction.serviceArea } : {}),
          scheduledDate,
          timeWindow,
          status: a.serviceBooking.status ?? 'BOOKED',
          bookedAt: a.executedAt,
          completedAt: a.completedAt ?? null,
        };
      })()
    : null;

  return {
    id: a.id,
    caseId: a.caseId,
    proposalId: a.proposalId,
    status: a.status,
    actionType: a.actionType,
    replacementRequest,
    serviceBooking,
    createdAt: a.executedAt,
    completedAt: a.completedAt ?? null,
  };
}

export function toCaseDetailWorkspace(
  detail: Schemas['CaseDetail'],
  timelineRaw: Schemas['TimelineEvent'][],
  proposalsRaw: Schemas['ProposalDetail'][],
  actionsRaw: Schemas['ActionDetail'][],
  latestRunSummary?: Schemas['AgentRunSummary'] | null,
): WorkspaceCaseDetail {
  const bomComponents: WorkspaceBomComponent[] = (detail.orderItem.components ?? []).map((comp) => ({
    id: comp.id,
    code: comp.sku,
    name: comp.name,
    quantityPerUnit: comp.quantityPerProduct,
    replaceability: comp.requiresTechnician ? 'TECHNICIAN_REQUIRED' : 'SHIPPABLE_PART',
  }));

  const matchedComponent = detail.componentId
    ? (bomComponents.find((c) => c.id === detail.componentId) ?? {
        id: detail.componentId,
        code: detail.componentId.slice(0, 8),
        name: detail.componentName ?? 'Selected component',
        quantityPerUnit: 1,
        replaceability: 'SHIPPABLE_PART' as const,
      })
    : null;

  const timeline = timelineRaw.map((ev) => toTimelineEvent(ev, detail.id));
  const proposals = proposalsRaw.map(toProposalDetail);
  const latestProposal = proposals[proposals.length - 1] ?? null;

  const latestActionRaw = actionsRaw[actionsRaw.length - 1];
  const latestAction = latestActionRaw
    ? toActionDetail(
        latestActionRaw,
        proposals.find((p) => p.id === latestActionRaw.proposalId) ?? latestProposal,
        bomComponents,
      )
    : null;

  const latestRun = latestRunSummary ? toAgentRunSummary(latestRunSummary, timeline) : null;
  const activeRun =
    latestRun && (latestRun.status === 'QUEUED' || latestRun.status === 'RUNNING')
      ? latestRun
      : null;

  return {
    id: detail.id,
    caseNumber: detail.caseNumber,
    caseType: detail.caseType,
    status: detail.status,
    order: {
      id: detail.order.id,
      orderNumber: detail.order.orderNumber,
      customerCompany: detail.order.customerName,
      orderDate: detail.order.purchasedAt,
      items: [
        {
          id: detail.orderItem.id ?? detail.id,
          sku: detail.orderItem.product?.sku,
          productName: detail.orderItem.product?.name,
          variant: detail.orderItem.product?.category,
          quantityOrdered: detail.orderItem.quantity ?? detail.affectedQuantity,
          bomComponents,
        },
      ],
    },
    orderItemId: detail.orderItem.id ?? detail.id,
    affectedProduct: {
      sku: detail.orderItem.product?.sku ?? '-',
      productName: detail.orderItem.product?.name ?? 'Ordered item',
      variant: detail.orderItem.product?.category,
    },
    component: matchedComponent,
    affectedQuantity: detail.affectedQuantity,
    description: detail.description,
    requestedEvidenceType: detail.requestedEvidenceType,
    evidenceRequestNote: detail.evidenceRequestNote ?? null,
    activeRun,
    latestRun,
    evidences: (detail.evidences ?? []).map(toEvidenceItem),
    proposal: latestProposal,
    resolutionAction: latestAction,
    timeline,
    createdAt: detail.createdAt,
    updatedAt: detail.updatedAt ?? detail.createdAt,
  };
}
