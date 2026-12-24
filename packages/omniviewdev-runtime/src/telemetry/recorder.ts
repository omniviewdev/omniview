import type { FrontendSpanRecorder } from './frontendSpans';

export interface ViewTrace {
  readonly traceId: string;
  readonly resourceKind?: string | undefined;
  call<T>(method: 'Open' | 'Sync' | 'Refresh', invoke: () => T): T;
  finish: FrontendSpanRecorder;
}

// Private to the runtime. Only the sealed setter in frontendSpans is public.
export const frontendRecorder: { current: FrontendSpanRecorder | null } = { current: null };
