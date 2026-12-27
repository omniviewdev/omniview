import { parseAppError } from '../errors/parseAppError';
import type { AppError } from '../errors/types';
import type { HostSourceStatus } from '../resource/v2/host';
import type { SourceViewSnapshot } from './store';

export const unknownSourceCount = { kind: 'unknown' } as const;
export const sourceSyncFailure = 'sourceViewSyncFailed';
type AccessCode = 'FORBIDDEN' | 'UNAUTHORIZED';

function accessCode(code?: string): AccessCode | undefined {
  switch (code) {
    case 'UNAUTHORIZED': return code;
    case 'FORBIDDEN':
    case 'PERMISSION_DENIED':
    case 'GRANT_DENIED':
    case 'DELEGATION_NOT_ACTIVE': return 'FORBIDDEN';
  }
}

function accessProblem(code: AccessCode): AppError & { code: AccessCode } {
  return {
    ...parseAppError({ code, title: '', message: '' }),
    code,
    detail: code === 'UNAUTHORIZED' ? 'Sign in again to read this source.' : 'You do not have permission to read this source.',
  };
}

/** `lentNotOffered` of the host. */
export const NOT_OFFERED = 'The owner of this does not offer it to other plugins.';

/** The open command admits a new read. A denial of sync or refresh does not imply this refusal. */
export class SourceReadAdmissionDenied extends Error {
  /** `notLent`: the refusal is of the lending between two plugins, and not of the person. `notOffered`: of those, the owner does not offer the type to any plugin. */
  constructor(readonly cause: AppError, readonly notLent = false, readonly notOffered = false) {
    super(cause.detail);
  }
}

export function openSourceDenial(reason: unknown): SourceReadAdmissionDenied | undefined {
  if (reason instanceof SourceReadAdmissionDenied) return reason;
  const problem = parseAppError(reason);
  const code = accessCode(problem.code) ?? (problem.status === 401 ? 'UNAUTHORIZED' : problem.status === 403 ? 'FORBIDDEN' : undefined);
  // The host's sentence for a type that is not offered is known by its whole text: no other text of an error goes on.
  if (code) return new SourceReadAdmissionDenied(accessProblem(code), problem.code === 'GRANT_DENIED', problem.code === 'GRANT_DENIED' && problem.detail === NOT_OFFERED);
}

export interface SourceMembershipFailure {
  readonly kind: 'access' | 'sync';
  readonly error: Error;
  readonly statusError: NonNullable<HostSourceStatus['error']>;
}

export function membershipFailureFromStatus(status?: HostSourceStatus, viewSyncFailed = false): SourceMembershipFailure | undefined {
  if ((status?.state !== 'failed' && status?.state !== 'closed') || !status.error) return;
  const code = accessCode(status.error.code);
  if (code) {
    const problem = accessProblem(code);
    return {
      kind: 'access',
      error: Object.assign(new Error(problem.detail), { cause: problem }),
      statusError: { code, title: problem.title, message: problem.detail },
    };
  }
  if (viewSyncFailed) {
    return { kind: 'sync', error: Object.assign(new Error(status.error.message), { cause: status.error }), statusError: status.error };
  }
}

// The accepted boundary owns the evidence of retirement. Status-only updates and retries
// cannot erase it, even if they arrive before a new observer receives the snapshot.
export const retiredSourceSnapshots = new WeakMap<SourceViewSnapshot, SourceMembershipFailure>();

export function sourceMembershipFailure(snapshot: SourceViewSnapshot): SourceMembershipFailure | undefined {
  return retiredSourceSnapshots.get(snapshot) ?? membershipFailureFromStatus(snapshot.status);
}
