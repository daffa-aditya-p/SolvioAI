const UUID_SEGMENT = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function safeReturnTo(value: string | null, mode?: 'mock' | 'live'): string {
  if (value === '/cases' || value === '/cases/new') return value;
  const match = /^\/cases\/([a-zA-Z0-9_-]+)$/.exec(value ?? '');
  if (!match) return '/cases';
  if (mode === 'live' && !UUID_SEGMENT.test(match[1])) return '/cases';
  if (mode === 'mock' && UUID_SEGMENT.test(match[1])) return '/cases';
  return value!;
}
