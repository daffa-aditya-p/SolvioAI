import { coreApi } from './core';
import { submitLiveCase } from './caseSubmission';
import { SolvioApiError } from './errors';
import { mockEngine } from './mockEngine';
import {
  extractLatestRunIdFromTimeline,
  toActionDetail,
  toAgentRunSummary,
  toCaseDetailWorkspace,
  toCasePage,
  toEvidenceItem,
  toOrderDetail,
  toOrderSummary,
  toProposalDetail,
} from './viewModels';
import type { AuthSession, CaseListQuery, CreateCaseInput, EvidenceType } from '../types/domain';

export type ApiMode = 'mock' | 'live';

const MODE_STORAGE_KEY = 'solvio_api_mode';
const LIVE_RUN_PREFIX = 'solvio_live_run_';
const liveRunCache = new Map<string, string>();

function rememberLiveRunId(caseId: string, runId: string) {
  liveRunCache.set(caseId, runId);
  try {
    if (typeof sessionStorage !== 'undefined') {
      sessionStorage.setItem(`${LIVE_RUN_PREFIX}${caseId}`, runId);
    }
  } catch {
    // Ignore storage access errors in headless contexts
  }
}

function getRememberedLiveRunId(caseId: string): string | null {
  const cached = liveRunCache.get(caseId);
  if (cached) return cached;
  try {
    if (typeof sessionStorage !== 'undefined') {
      return sessionStorage.getItem(`${LIVE_RUN_PREFIX}${caseId}`);
    }
  } catch {
    // Ignore storage access errors
  }
  return null;
}

export function getApiMode(): ApiMode {
  const saved = sessionStorage.getItem(MODE_STORAGE_KEY) ?? localStorage.getItem(MODE_STORAGE_KEY);
  return saved === 'live' ? 'live' : 'mock';
}

export function setApiMode(mode: ApiMode): void {
  sessionStorage.setItem(MODE_STORAGE_KEY, mode);
}

function requireSession(session: AuthSession | null): AuthSession {
  if (session) return session;
  throw new SolvioApiError(401, { code: 'UNAUTHENTICATED', message: 'Sign in to access Core.' });
}

export const solvioApi = {
  async login(email: string, password: string, mode = getApiMode()) {
    if (mode === 'mock') return mockEngine.login(email, password);
    return coreApi.login({ email: email.trim(), password });
  },

  async getMe(session: AuthSession, signal?: AbortSignal) {
    return coreApi.getMe(session, signal);
  },

  async searchOrders(session: AuthSession | null, query: string) {
    if (getApiMode() === 'mock') return mockEngine.searchOrders(session, query);
    return (await coreApi.searchOrders(requireSession(session), query)).map(toOrderSummary);
  },

  async getOrderDetail(session: AuthSession | null, orderId: string) {
    if (getApiMode() === 'mock') return mockEngine.getOrderDetail(session, orderId);
    return toOrderDetail(await coreApi.getOrderDetail(requireSession(session), orderId));
  },

  async listCases(session: AuthSession | null, query: CaseListQuery) {
    if (getApiMode() === 'mock') return mockEngine.listCases(session, query);
    return toCasePage(await coreApi.listCases(requireSession(session), query));
  },

  async createCase(
    session: AuthSession | null,
    input: CreateCaseInput,
    options?: { idempotencyKey?: string },
  ) {
    if (getApiMode() === 'mock') return mockEngine.createCase(session, input);
    const activeSession = requireSession(session);
    if (options?.idempotencyKey) return coreApi.createCase(activeSession, input, options);
    return submitLiveCase(activeSession.user.id, input, (idempotencyKey) =>
      coreApi.createCase(activeSession, input, { idempotencyKey }),
    );
  },

  async getLiveCase(session: AuthSession | null, caseId: string, signal?: AbortSignal) {
    return coreApi.getCase(requireSession(session), caseId, signal);
  },

  async getCaseDetail(session: AuthSession | null, caseId: string) {
    if (getApiMode() === 'mock') return mockEngine.getCaseDetail(session, caseId);
    const activeSession = requireSession(session);
    const [detail, timeline, proposals, actions] = await Promise.all([
      coreApi.getCase(activeSession, caseId),
      coreApi.getCaseTimeline(activeSession, caseId),
      coreApi.listProposals(activeSession, caseId),
      coreApi.listActions(activeSession, caseId),
    ]);

    const candidateRunId =
      extractLatestRunIdFromTimeline(timeline) ?? getRememberedLiveRunId(caseId);
    let latestRunSummary = null;
    if (candidateRunId) {
      rememberLiveRunId(caseId, candidateRunId);
      try {
        latestRunSummary = await coreApi.getAgentRun(activeSession, candidateRunId);
      } catch (err) {
        if (err instanceof SolvioApiError && err.status === 401) throw err;
      }
    }

    return toCaseDetailWorkspace(detail, timeline, proposals, actions, latestRunSummary);
  },

  async startAgentRun(session: AuthSession | null, caseId: string) {
    if (getApiMode() === 'mock') return mockEngine.startAgentRun(session, caseId);
    const activeSession = requireSession(session);
    const res = await coreApi.startAgentRun(activeSession, caseId);
    rememberLiveRunId(caseId, res.runId);
    return toAgentRunSummary({
      id: res.runId,
      caseId: res.caseId,
      status: res.status,
      startedAt: null,
      finishedAt: null,
      failureCode: null,
      failureMessage: null,
      createdAt: res.createdAt,
    });
  },

  async pollAgentRun(session: AuthSession | null, caseId: string, runId: string) {
    if (getApiMode() === 'mock') return mockEngine.pollAgentRun(session, caseId, runId);
    const activeSession = requireSession(session);
    const summary = await coreApi.getAgentRun(activeSession, runId);
    rememberLiveRunId(caseId, summary.id);
    return toAgentRunSummary(summary);
  },

  async uploadEvidence(session: AuthSession | null, caseId: string, file: File, evidenceType: EvidenceType, note: string) {
    if (getApiMode() === 'mock') return mockEngine.uploadEvidence(session, caseId, file, evidenceType, note);
    const created = await coreApi.uploadEvidence(requireSession(session), caseId, file, evidenceType);
    return toEvidenceItem(created);
  },

  async fetchEvidenceBlob(session: AuthSession | null, caseId: string, evidenceId: string) {
    if (getApiMode() === 'mock') return mockEngine.fetchEvidenceBlob(session, caseId, evidenceId);
    return coreApi.downloadEvidence(requireSession(session), evidenceId);
  },

  async approveProposal(session: AuthSession | null, proposalId: string) {
    if (getApiMode() === 'mock') return mockEngine.approveProposal(session, proposalId);
    return coreApi.approveProposal(requireSession(session), proposalId);
  },

  async rejectProposal(session: AuthSession | null, proposalId: string, reason: string) {
    if (getApiMode() === 'mock') return mockEngine.rejectProposal(session, proposalId, reason);
    return toProposalDetail(await coreApi.rejectProposal(requireSession(session), proposalId, reason));
  },

  async markActionCompleted(session: AuthSession | null, actionId: string) {
    if (getApiMode() === 'mock') return mockEngine.markActionCompleted(session, actionId);
    return toActionDetail(await coreApi.markActionCompleted(requireSession(session), actionId));
  },

  async closeCase(session: AuthSession | null, caseId: string) {
    if (getApiMode() === 'mock') return mockEngine.closeCase(session, caseId);
    const detail = await coreApi.closeCase(requireSession(session), caseId);
    return toCaseDetailWorkspace(detail, [], [], []);
  },
};
