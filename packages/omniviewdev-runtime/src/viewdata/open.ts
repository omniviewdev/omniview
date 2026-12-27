import type { HostSourceViewRequest } from '../resource/v2/host';
import { BINDING_VERSION, type Binding, type BindingProjection, type ObjectBinding, type ProblemsBinding } from './binding';
import type { OpenRequest } from './client';
import type { ViewOpen } from './store';

/**
 * The `resources` binding that a resolved target and its update mode say, as the text the host reads (`omniview.binding/v1`). The binding names a plugin, a connection and a type, and no provider or
 * authority: the host resolves the target itself when it opens the view, so the binding is never stale against the catalog of its route.
 */
export function resourcesBindingText(pluginID: string, { target, updates }: HostSourceViewRequest): string {
  return JSON.stringify({
    binding: BINDING_VERSION, source: 'resources', plugin: pluginID,
    connection: target.route?.connection, type: target.type, scope: target.scope, representation: target.representation, updates,
  });
}

/**
 * What a window asks the host to open for a target it holds: the binding that the target says, the label of its records, and the provider and authority of the target. The binding names neither provider nor authority, and
 * the host resolves the target again when it opens the view, so the open carries them: the host refuses it (`RESET_REQUIRED`) when its own resolution is of another, and every open does, a reopen after a reconnect included.
 */
export function resourcesOpenRequest(pluginID: string, request: HostSourceViewRequest): OpenRequest {
  const { targetId, target } = request;
  return { binding: resourcesBindingText(pluginID, request), targetId, expectedProvider: target.provider, expectedAuthority: target.authority };
}

/** What `dataOf` answers for a value it cannot take: one that holds itself, that holds more than it takes, or that throws as it is read. */
export const UNREADABLE = Symbol('unreadable');

/** The most members taken of what a caller wrote, and the deepest: far past what the host reads of a binding (16 KiB, and 64 KiB of its params) and of a projection (16 KiB). */
const MOST_MEMBERS = 65_536;
const MOST_DEPTH = 128;

/**
 * What a caller wrote, taken once as data alone: of an object its own enumerable data members, in a record with no prototype (one that is a function is `undefined`), and of a list the elements that are such members; no function. No getter is run, no member of a prototype is read, and
 * nothing of the caller's is left to answer for the copy when it is hashed or serialised (a `toJSON`), so that what is decided, hashed and sent is the one same value.
 */
export function dataOf(value: unknown): unknown {
  let left = MOST_MEMBERS;
  let over = false;
  const take = (held: unknown, depth: number): unknown => {
    if (typeof held !== 'object' || held === null) return typeof held === 'function' ? undefined : held;
    const names = Object.keys(held);
    left -= names.length;
    over ||= left < 0 || depth >= MOST_DEPTH;
    if (over) return undefined;
    const list: unknown[] | undefined = Array.isArray(held) ? [] : undefined;
    const record = Object.create(null) as Record<string, unknown>;
    for (const name of names) {
      // Of a list, its elements alone: any other member of one is nothing it lists.
      if (list !== undefined && String(Number(name) >>> 0) !== name) continue;
      const member = Object.getOwnPropertyDescriptor(held, name);
      if (member === undefined || !('value' in member)) continue;
      if (typeof member.value === 'function') {
        // Written, and no data: the name stays, so that what reads the copy does not take the member for one that nobody wrote.
        if (list === undefined) record[name] = undefined;
        continue;
      }
      const taken = take(member.value, depth + 1);
      if (list === undefined) record[name] = taken;
      else list.push(taken);
    }
    return list ?? record;
  };
  try {
    const taken = take(value, 0);
    return over ? UNREADABLE : taken;
  } catch {
    // Only a proxy throws as its own members are listed and described.
    return UNREADABLE;
  }
}

const isText = (value: unknown): value is string => typeof value === 'string';
const isTextOrAbsent = (value: unknown): boolean => value === undefined || isText(value);

/** A binding that is opened for a connection, in the views that connections share: every binding but the problems one, which is of none. */
export type ConnectionBinding = Exclude<Binding, ProblemsBinding>;

/**
 * Whether a binding holds what its open and the readiness of its connection read of it (`bindingOpenOf`). A value that a plugin's code wrote may lack any of it, or hold another kind of thing there; what else a binding holds is the host's to
 * refuse.
 */
export function isComplete(binding: ConnectionBinding): boolean {
  if (!isText(binding.plugin) || binding.plugin === '') return false;
  switch (binding.source) {
    case 'resources':
    case 'schema':
      return isText(binding.type) && isText(binding.connection);
    case 'counts':
      return isText(binding.connection) && Array.isArray(binding.types);
    case 'object':
      // A handle is opened before its binding is (`handleBinding.ts`), so what comes here names its subject.
      return 'subject' in binding && isText(binding.subject?.route?.connection) && isText(binding.subject.reference?.address?.type);
    case 'read': {
      const { target } = binding;
      return typeof target === 'object' && target !== null && isTextOrAbsent(target.route?.connection)
        && (!target.reference || isText(target.reference.address?.type)) && isTextOrAbsent(target.typeTarget?.type);
    }
  }
}

/**
 * What the store is asked to open for a binding. A reader of a binding holds no resolved target, so it gives the host no label for its records and no provider and authority to check the host's resolution against:
 * the host resolves the target itself, and answers the one it resolved (`ViewDataOpened.target`). The version of the format is written last, so that a value that came from elsewhere cannot name another.
 */
export function bindingOpenOf(binding: ConnectionBinding, projection?: BindingProjection, contributor?: string): ViewOpen {
  const text = JSON.stringify({ ...binding, binding: BINDING_VERSION });
  const request: OpenRequest = { binding: text, ...(projection === undefined ? {} : { projection: JSON.stringify(projection) }), ...(contributor === undefined ? {} : { contributor }) };
  switch (binding.source) {
    case 'resources':
    case 'schema':
      return { request, pluginID: binding.plugin, resourceType: binding.type, connection: binding.connection };
    case 'counts':
      return { request, pluginID: binding.plugin, resourceType: '', connection: binding.connection };
    case 'object': {
      const { subject } = binding as ObjectBinding;
      return { request, pluginID: binding.plugin, resourceType: subject.reference.address.type, connection: subject.route.connection };
    }
    case 'read':
      return { request, pluginID: binding.plugin, resourceType: binding.target.reference?.address.type ?? binding.target.typeTarget?.type ?? '', connection: binding.target.route?.connection, readAction: true };
  }
}
