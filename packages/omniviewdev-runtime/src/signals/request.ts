/**
 * What a signal call asks, admitted once from the caller's values into a copy of its own: only the members that the contract names, read without running a getter, each list and text bounded before anything is made of it.
 */

import type { AppError } from '../errors/types';
import type { ResourceReference, ScopeEntry } from '../resource/v2/reference';

/** A resource, or a connection alone, that signals are asked of. A page's own plugin is the plugin of it, whatever it says. */
export interface SignalSubjectRequest {
  readonly pluginId?: string | undefined;
  readonly route: { readonly connection: string };
  readonly reference?: ResourceReference | undefined;
  readonly part?: { readonly kind: string; readonly name: string } | undefined;
}

export interface AdmittedSubject {
  readonly pluginId: string;
  readonly route: { readonly connection: string };
  readonly reference?: ResourceReference;
  readonly part?: { readonly kind: string; readonly name: string };
}

// The bounds of the host's contract (`backend/pkg/signals/desktop/doc.go`).
export const maxSubjects = 256;
export const maxSignals = 32;
const maxScope = 16;
const maxSubjectText = 16 * 1024;

// One object for each sentence, so that the same refusal is the same error at every render.
const errors = new Map<string, AppError>();

/** A request that is refused before it is made. Its sentence says nothing of what was asked. */
export class SignalRequestError extends Error {
  readonly appError: AppError;
  constructor(detail = 'The window cannot ask for these signals.') {
    super(detail);
    this.appError = errors.get(detail) ?? {
      type: 'omniview:signals/invalid-request',
      title: 'Signals not read',
      status: 400,
      detail,
      code: 'INVALID_REQUEST',
    };
    errors.set(detail, this.appError);
  }
}

/** What a failure of admission is said as. */
export const refusalOf = (error: unknown): AppError =>
  (error instanceof SignalRequestError ? error : new SignalRequestError()).appError;

const refuse = (detail?: string): never => {
  throw new SignalRequestError(detail);
};

/** A member of the caller's value that is the value's own data. */
export function own(value: unknown, name: string): unknown {
  if (typeof value !== 'object' || value === null) {
    return undefined;
  }

  try {
    return Object.getOwnPropertyDescriptor(value, name)?.value;
  } catch {
    return undefined;
  }
}

/** The members of a list of at most `most`, each read as its own data. */
function list(value: unknown, most: number, tooMany?: string): readonly unknown[] {
  if (!Array.isArray(value)) {
    return refuse();
  }

  const { length } = value;
  return length <= most
    ? Array.from({ length }, (_, at) => own(value, String(at)))
    : refuse(tooMany);
}

const order = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** The one order of a scope, whatever order it was written in. */
const byDimension = (a: ScopeEntry, b: ScopeEntry): number =>
  order(a.dimension, b.dimension) || order(a.value, b.value);

export function admitSubject(value: unknown, owner: string | undefined): AdmittedSubject {
  let left = maxSubjectText;
  const text = (given: unknown): string => {
    if (typeof given !== 'string' || given.length > left) {
      return refuse();
    }

    left -= given.length;
    return given;
  };

  const pluginId = text(owner ?? own(value, 'pluginId'));
  const route = { connection: text(own(own(value, 'route'), 'connection')) };
  const reference = own(value, 'reference');
  const part = own(value, 'part');
  let admitted: AdmittedSubject = pluginId === '' ? refuse() : { pluginId, route };
  if (reference !== undefined) {
    const address = own(reference, 'address');
    const incarnation = own(reference, 'incarnation');
    admitted = {
      ...admitted,
      reference: {
        address: {
          provider: text(own(address, 'provider')),
          authority: text(own(address, 'authority')),
          type: text(own(address, 'type')),
          scope: list(own(address, 'scope'), maxScope)
            .map((entry) => ({
              dimension: text(own(entry, 'dimension')),
              value: text(own(entry, 'value')),
            }))
            .sort(byDimension),
          id: text(own(address, 'id')),
        },
        ...(incarnation === undefined ? {} : { incarnation: text(incarnation) }),
      },
    };
  }

  if (part !== undefined) {
    admitted = {
      ...admitted,
      part: { kind: text(own(part, 'kind')), name: text(own(part, 'name')) },
    };
  }

  return admitted;
}

export function admitSubjects(
  value: unknown,
  owner: string | undefined,
): readonly AdmittedSubject[] {
  return list(
    value,
    maxSubjects,
    `A signal request takes at most ${String(maxSubjects)} subjects.`,
  ).map((subject) => admitSubject(subject, owner));
}

export function admitSignals(value: unknown): readonly string[] {
  return list(
    value,
    maxSignals,
    `A signal request takes at most ${String(maxSignals)} signals.`,
  ).map((id) => (typeof id === 'string' && id.length <= maxSubjectText ? id : refuse()));
}

/** What tells a subject from another: its plugin, its connection, its address and part, and its incarnation where `incarnation` is kept. */
export function subjectKey(
  { pluginId, route, reference, part }: AdmittedSubject,
  incarnation = true,
): string {
  const address = reference?.address;
  return JSON.stringify([
    pluginId,
    route.connection,
    // A frame's subject says its scope in the order the host wrote it.
    address === undefined
      ? null
      : [
          address.provider,
          address.authority,
          address.type,
          [...address.scope].sort(byDimension).map(({ dimension, value }) => [dimension, value]),
          address.id,
        ],
    incarnation ? (reference?.incarnation ?? null) : null,
    part === undefined ? null : [part.kind, part.name],
  ]);
}
