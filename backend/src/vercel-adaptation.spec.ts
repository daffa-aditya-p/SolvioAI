import { ActorType, AgentRunStatus, CaseStatus } from '@prisma/client';
import * as http from 'node:http';
import * as os from 'node:os';
import * as path from 'node:path';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const waitUntilPromises: Array<Promise<unknown>> = [];

vi.mock('@vercel/functions', () => ({
  waitUntil: vi.fn((promise: Promise<unknown>) => {
    waitUntilPromises.push(promise);
  }),
  attachDatabasePool: vi.fn(),
}));

import { resolveStorageDriver } from './config/configuration.js';
import { AgentRunsService } from './modules/agent-runs/agent-runs.service.js';
import { LocalEvidenceStorageService } from './modules/evidences/local-evidence-storage/local-evidence-storage.service.js';

function makeConfig(values: Record<string, unknown>) {
  return {
    get: <T = unknown>(key: string): T | undefined => values[key] as T | undefined,
  };
}

describe('Vercel Runtime Adaptations', () => {
  beforeEach(() => {
    waitUntilPromises.length = 0;
  });

  it('selects storage driver safely based on Vercel and Blob env vars', () => {
    expect(resolveStorageDriver({})).toBe('local');
    expect(resolveStorageDriver({ VERCEL: '1' })).toBe('local');
    expect(
      resolveStorageDriver({ VERCEL: '1', BLOB_STORE_ID: 'store_123' }),
    ).toBe('vercel-blob');
    expect(
      resolveStorageDriver({
        BLOB_READ_WRITE_TOKEN: 'vercel_blob_rw_abc',
      }),
    ).toBe('vercel-blob');
    expect(
      resolveStorageDriver({
        EVIDENCE_STORAGE_DRIVER: 'local',
        VERCEL: '1',
        BLOB_STORE_ID: 'store_123',
      }),
    ).toBe('vercel-blob');
  });

  it('falls back to writable /tmp directory on Vercel when using local storage fallback', async () => {
    const storage = new LocalEvidenceStorageService(
      makeConfig({
        isVercel: true,
        'storage.driver': 'local',
        'storage.path': './storage/evidence',
      }) as never,
    );

    const key = await storage.save(
      'case-tmp-1',
      'image/png',
      Buffer.from('fake-png-bytes'),
    );
    const saved = await storage.read(key);
    expect(saved.toString('utf8')).toBe('fake-png-bytes');

    const resolvedDir = (storage as unknown as { baseDir: string }).baseDir;
    expect(resolvedDir.startsWith(path.resolve(os.tmpdir()))).toBe(true);

    await storage.deleteQuietly(key);
  });

  it('enforces CRON_SECRET Bearer and X-Core-Service-Key for internal cron reaper', () => {
    const service = new AgentRunsService(
      {} as never,
      { record: vi.fn() } as never,
      makeConfig({
        'agent.coreToAgentSecret': 'core-secret-value-at-least-32-chars!!',
        cronSecret: 'cron-secret-value',
      }) as never,
    );

    expect(() =>
      service.assertCronAuthorized('Bearer cron-secret-value', undefined),
    ).not.toThrow();
    expect(() =>
      service.assertCronAuthorized(
        undefined,
        'core-secret-value-at-least-32-chars!!',
      ),
    ).not.toThrow();
    expect(() =>
      service.assertCronAuthorized('Bearer wrong-secret', undefined),
    ).toThrow(/Unauthorized cron trigger/);
    expect(() => service.assertCronAuthorized(undefined, undefined)).toThrow(
      /Unauthorized cron trigger/,
    );
  });

  it('resolves startRun immediately on 202 while keeping Go stream open in waitUntil', async () => {
    const headersSeen: Array<string | string[] | undefined> = [];
    let releaseStream: (() => void) | undefined;

    const server = http.createServer((req, res) => {
      headersSeen.push(req.headers['x-solvio-hold-stream']);
      res.writeHead(202, {
        'Content-Type': 'application/json',
        'Cache-Control': 'no-store',
      });
      res.write('{"accepted":true,"runId":"run-1","alreadyRunning":false}\n');
      releaseStream = () => {
        res.write('\n');
        res.end();
      };
    });

    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
    const addr = server.address();
    if (!addr || typeof addr === 'string') {
      throw new Error('Unexpected server address');
    }

    try {
      const updateManyMock = vi.fn().mockResolvedValue({ count: 0 });
      const createdAt = new Date('2026-12-29T00:00:00.000Z');

      const mockPrisma = {
        agentRun: {
          findMany: vi.fn().mockResolvedValue([]),
          findFirst: vi.fn().mockResolvedValue(null),
          findUnique: vi.fn().mockResolvedValue({
            id: 'run-1',
            status: AgentRunStatus.COMPLETED,
          }),
          create: vi.fn().mockResolvedValue({
            id: 'run-1',
            caseId: 'case-1',
            status: AgentRunStatus.QUEUED,
            createdAt,
          }),
        },
        case: {
          findUnique: vi.fn().mockResolvedValue({
            id: 'case-1',
            status: CaseStatus.OPEN,
          }),
          update: vi.fn().mockResolvedValue({}),
          updateMany: updateManyMock,
        },
        $transaction: vi.fn(async (fn: (tx: unknown) => Promise<unknown>) => {
          const tx = {
            $queryRaw: vi.fn().mockResolvedValue([]),
            case: mockPrisma.case,
            agentRun: {
              ...mockPrisma.agentRun,
              update: vi.fn(),
              updateMany: updateManyMock,
            },
            resolutionProposal: { findUnique: vi.fn().mockResolvedValue({ id: 'p1' }) },
          };
          return fn(tx);
        }),
      };

      const service = new AgentRunsService(
        mockPrisma as never,
        { record: vi.fn().mockResolvedValue(undefined) } as never,
        makeConfig({
          'agent.baseUrl': `http://127.0.0.1:${addr.port}`,
          'agent.coreToAgentSecret': 'core-secret-32-chars-minimum-123456',
          'agent.staleSeconds': 240,
          'agent.holdStream': true,
          'agent.dispatchTimeoutMs': 2000,
        }) as never,
      );

      const started = await service.startRun('case-1', {} as never, 'user-1');
      expect(started.accepted).toBe(true);
      expect(started.runId).toBe('run-1');
      expect(headersSeen).toEqual(['true']);
      expect(waitUntilPromises).toHaveLength(1);

      releaseStream?.();
      await Promise.all(waitUntilPromises);
      expect(updateManyMock).not.toHaveBeenCalled();
    } finally {
      server.close();
    }
  });

  it('marks stuck run FAILED if held agent stream drops prematurely', async () => {
    const server = http.createServer((_req, res) => {
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.write('{"accepted":true,"runId":"run-2"}\n');
      setTimeout(() => {
        res.socket?.destroy(new Error('boom'));
      }, 20);
    });

    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
    const addr = server.address();
    if (!addr || typeof addr === 'string') {
      throw new Error('Unexpected server address');
    }

    try {
      const runUpdateMock = vi.fn().mockResolvedValue({});
      const caseUpdateManyMock = vi.fn().mockResolvedValue({ count: 1 });
      const auditRecordMock = vi.fn().mockResolvedValue(undefined);
      const createdAt = new Date('2026-12-29T00:00:00.000Z');

      const mockPrisma = {
        agentRun: {
          findMany: vi.fn().mockResolvedValue([]),
          findFirst: vi.fn().mockResolvedValue(null),
          findUnique: vi.fn().mockResolvedValue({
            id: 'run-2',
            status: AgentRunStatus.RUNNING,
          }),
          create: vi.fn().mockResolvedValue({
            id: 'run-2',
            caseId: 'case-2',
            status: AgentRunStatus.QUEUED,
            createdAt,
          }),
        },
        case: {
          findUnique: vi.fn().mockResolvedValue({
            id: 'case-2',
            status: CaseStatus.OPEN,
          }),
          update: vi.fn().mockResolvedValue({}),
          updateMany: caseUpdateManyMock,
        },
        $transaction: vi.fn(async (fn: (tx: unknown) => Promise<unknown>) => {
          const tx = {
            $queryRaw: vi.fn().mockResolvedValue([]),
            case: mockPrisma.case,
            agentRun: {
              ...mockPrisma.agentRun,
              update: runUpdateMock,
              updateMany: vi.fn(),
            },
            resolutionProposal: { findUnique: vi.fn().mockResolvedValue(null) },
          };
          return fn(tx);
        }),
      };

      const service = new AgentRunsService(
        mockPrisma as never,
        { record: auditRecordMock } as never,
        makeConfig({
          'agent.baseUrl': `http://127.0.0.1:${addr.port}`,
          'agent.coreToAgentSecret': 'core-secret-32-chars-minimum-123456',
          'agent.holdStream': true,
          'agent.dispatchTimeoutMs': 2000,
        }) as never,
      );

      await service.startRun('case-2', {} as never, 'user-1');
      expect(waitUntilPromises).toHaveLength(1);
      await Promise.all(waitUntilPromises);

      expect(runUpdateMock).toHaveBeenCalledWith(
        expect.objectContaining({
          where: { id: 'run-2' },
          data: expect.objectContaining({
            status: AgentRunStatus.FAILED,
            failureCode: 'DISPATCH_STREAM_INTERRUPTED',
          }),
        }),
      );
      expect(caseUpdateManyMock).toHaveBeenCalledWith({
        where: { id: 'case-2', status: CaseStatus.INVESTIGATING },
        data: { status: CaseStatus.OPEN },
      });
      expect(auditRecordMock).toHaveBeenCalledWith(
        expect.objectContaining({
          actorType: ActorType.SYSTEM,
          action: 'AGENT_RUN_STREAM_INTERRUPTED',
          entityId: 'run-2',
        }),
        expect.anything(),
      );
    } finally {
      server.close();
    }
  });

  it('includes runId in timeline metadata for AGENT_EVENT and AgentRun audits', async () => {
    const now = new Date('2026-12-29T00:00:00.000Z');
    const mockPrisma = {
      agentRun: {
        findMany: vi
          .fn()
          .mockResolvedValueOnce([]) // reapStaleRuns
          .mockResolvedValueOnce([
            {
              id: 'run-abc',
              events: [
                {
                  id: 'ev-1',
                  agentRunId: 'run-abc',
                  eventType: 'RUN_STARTED',
                  toolName: null,
                  summary: 'Started',
                  details: null,
                  createdAt: now,
                },
              ],
            },
          ]),
      },
      case: {
        findUnique: vi.fn().mockResolvedValue({ id: 'case-1' }),
      },
      auditLog: {
        findMany: vi.fn().mockResolvedValue([
          {
            id: 'log-1',
            actorType: ActorType.USER,
            action: 'AGENT_RUN_STARTED',
            entityType: 'AgentRun',
            entityId: 'run-abc',
            metadata: { caseId: 'case-1' },
            actorUser: { fullName: 'Siti CS' },
            createdAt: now,
          },
        ]),
      },
    };

    const service = new AgentRunsService(
      mockPrisma as never,
      { record: vi.fn() } as never,
      makeConfig({}) as never,
    );

    const timeline = await service.getCaseTimeline('case-1');
    expect(timeline).toHaveLength(2);
    expect(timeline.every((e) => e.metadata?.runId === 'run-abc')).toBe(true);
  });
});
