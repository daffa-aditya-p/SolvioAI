import type { CreateCaseInput } from '../types/domain';
import { SolvioApiError } from './errors';

// Keep only a digest and a random key in this tab. Several interrupted
// submissions can coexist without storing customer descriptions in plaintext.
async function pendingKey(userId: string, input: CreateCaseInput) {
  const fields = JSON.stringify([
    userId,
    input.orderId,
    input.orderItemId,
    input.componentId,
    input.caseType,
    input.affectedQuantity,
    input.description.trim(),
  ]);
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(fields));
  return 'solvio_pending_case_v1:' + btoa(String.fromCharCode(...new Uint8Array(digest)));
}

export async function submitLiveCase<T>(
  userId: string,
  input: CreateCaseInput,
  send: (idempotencyKey: string) => Promise<T>,
): Promise<T> {
  const storageKey = await pendingKey(userId, input);
  let key: string;
  try {
    const saved = sessionStorage.getItem(storageKey);
    key = saved ?? crypto.randomUUID();
    // Persist before dispatch. A reload can happen while the POST is in flight.
    if (!saved) sessionStorage.setItem(storageKey, key);
  } catch {
    throw new Error('The browser could not save this submission. Free up browser storage and try again.');
  }

  function forget() {
    try {
      if (sessionStorage.getItem(storageKey) === key) sessionStorage.removeItem(storageKey);
    } catch {
      // Storage errors must not turn a confirmed creation into a failed POST.
    }
  }

  try {
    const result = await send(key);
    forget();
    return result;
  } catch (error) {
    if (error instanceof SolvioApiError && [400, 404, 409, 422].includes(error.status)) {
      forget();
    }
    throw error;
  }
}
