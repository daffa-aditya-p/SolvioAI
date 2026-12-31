import { CaseType } from '@prisma/client';
import { describe, expect, it, vi } from 'vitest';
import { CasesService } from './cases.service.js';

const report = {
  orderId: '11111111-1111-4111-8111-111111111111',
  orderItemId: '22222222-2222-4222-8222-222222222222',
  componentId: null,
  caseType: CaseType.MISSING_COMPONENT,
  affectedQuantity: 1,
  description: 'Missing door hinge',
};

function existingSubmission() {
  const stored = { ...report, id: 'case-1', createdByUserId: 'actor-1' };
  const tx = {
    $executeRaw: vi.fn(),
    auditLog: {
      findFirst: vi.fn().mockResolvedValue({ entityId: stored.id }),
    },
    case: {
      findUnique: vi.fn().mockResolvedValue(stored),
      create: vi.fn(),
    },
  };
  const prisma = { $transaction: vi.fn((run) => run(tx)) };
  const service = new CasesService(prisma as never, {} as never);
  vi.spyOn(service, 'formatCaseDetail').mockImplementation((row) => row as never);
  return { service, tx, stored, prisma };
}

describe('case creation replay', () => {
  it('uses the original case before revalidating a possibly changed BOM', async () => {
    const { service, tx, stored } = existingSubmission();
    const result = await service.createCase(
      { ...report, componentId: undefined },
      'actor-1',
      ' retry-1 ',
    );
    expect(result).toBe(stored);
    expect(tx.auditLog.findFirst).toHaveBeenCalledWith(
      expect.objectContaining({
        where: expect.objectContaining({
          actorUserId: 'actor-1',
          metadata: { path: ['idempotencyKey'], equals: 'retry-1' },
        }),
      }),
    );
    expect(tx.case.create).not.toHaveBeenCalled();
  });

  it.each([
    { orderId: '33333333-3333-4333-8333-333333333333' },
    { orderItemId: '44444444-4444-4444-8444-444444444444' },
    { componentId: '55555555-5555-4555-8555-555555555555' },
    { caseType: CaseType.DAMAGED_COMPONENT },
    { affectedQuantity: 2 },
    { description: 'Missing a different part' },
  ])('rejects a changed payload %o with the same key', async (changes) => {
    const { service, tx } = existingSubmission();
    await expect(
      service.createCase({ ...report, ...changes }, 'actor-1', 'retry-1'),
    ).rejects.toMatchObject({ status: 409, code: 'IDEMPOTENCY_KEY_CONFLICT' });
    expect(tx.case.create).not.toHaveBeenCalled();
  });

  it.each(['   ', 'a'.repeat(129)])('rejects invalid keys without truncating them', async (key) => {
    const { service, prisma } = existingSubmission();
    await expect(service.createCase(report, 'actor-1', key)).rejects.toMatchObject({
      status: 400,
      code: 'VALIDATION_ERROR',
    });
    expect(prisma.$transaction).not.toHaveBeenCalled();
  });
});
