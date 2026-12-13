import { useState } from 'react';
import { useChordRoute } from '../../../../shell/chords/router';
import { chordFromEvent, isReservedChord, parseChord, resolveChord, type Platform } from '../../../../shell/core/chords';
import type { ActionHost } from '../host';
import { triggerAction } from '../run';
import type { ActionItemV1 } from '../types';

/** Resource action IDs are unique per registration, not per plugin. Never save the target or its evidence. */
export type ActionChordKey = {
  readonly pluginID: string;
  readonly action: string;
  readonly scope: ActionItemV1['descriptor']['scope'];
  readonly resourceType?: string;
};
export type ActionChordBinding = ActionChordKey & { readonly chord: string };
// Every rebind gets a fresh identity, even if its chord matches a previous binding.
export type AcceptedBinding = ActionChordBinding & { readonly revision: string };
export type ActionChordBindingError = 'invalid' | 'reserved' | 'collision' | 'changed' | 'storage';
export type ActionChordLock = <T>(apply: () => T) => Promise<T>;
export type ActionChordBindings = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly snapshot: () => readonly AcceptedBinding[];
  readonly get: (key: ActionChordKey) => string | undefined;
  readonly conflict: (key: ActionChordKey, chord: string) => ActionChordBinding | undefined;
  readonly validate: (key: ActionChordKey, chord: string) => ActionChordBindingError | undefined;
  /** Compare the observed assignment under lock; undefined means it was unassigned. */
  readonly set: (key: ActionChordKey, chord: string, expectedRevision: string | undefined) => Promise<ActionChordBindingError | undefined>;
  readonly remove: (key: ActionChordKey, expectedRevision: string | undefined) => Promise<'changed' | 'storage' | undefined>;
};

export const ACTION_CHORD_STORAGE_KEY = 'omniview.action-shortcuts.v1';
const EMPTY_BINDINGS: readonly AcceptedBinding[] = Object.freeze([]);
const EMPTY_CHORDS: readonly ProjectedChord[] = Object.freeze([]);

function resourceTypeOf(item: ActionItemV1): string | undefined {
  const target = item.ref.target;
  switch (item.descriptor.scope) {
    case 'instance': return target.reference?.address.type;
    case 'type': return target.typeTarget?.type;
    case 'connection':
    case 'plugin': return undefined;
  }
}

export function actionChordKey(item: ActionItemV1): ActionChordKey {
  const resourceType = resourceTypeOf(item);
  const key = { pluginID: item.ref.target.pluginID, action: item.ref.action, scope: item.descriptor.scope };
  return resourceType === undefined ? key : { ...key, resourceType };
}

function sameKey(left: ActionChordKey, right: ActionChordKey): boolean {
  return left.pluginID === right.pluginID && left.action === right.action && left.scope === right.scope && left.resourceType === right.resourceType;
}

function copyBinding({ pluginID, action, scope, resourceType }: ActionChordKey, chord: string, revision: string): AcceptedBinding {
  return Object.freeze({ pluginID, action, scope, ...(resourceType === undefined ? {} : { resourceType }), chord, revision });
}

function validKey(key: ActionChordKey): boolean {
  if (typeof key.pluginID !== 'string' || key.pluginID === '' || typeof key.action !== 'string' || key.action === '') {
    return false;
  }

  if (key.scope === 'instance' || key.scope === 'type') {
    return typeof key.resourceType === 'string' && key.resourceType !== '';
  }

  return (key.scope === 'plugin' || key.scope === 'connection') && key.resourceType === undefined;
}

function conflicting(bindings: readonly ActionChordBinding[], key: ActionChordKey, chord: string): ActionChordBinding | undefined {
  const mac = resolveChord(chord, 'mac');
  const other = resolveChord(chord, 'other');
  if (mac === undefined || other === undefined) {
    return undefined;
  }

  return bindings.find(one => !sameKey(one, key) && (resolveChord(one.chord, 'mac') === mac || resolveChord(one.chord, 'other') === other));
}

function decode(raw: string | null): readonly AcceptedBinding[] {
  if (raw === null) {
    return EMPTY_BINDINGS;
  }

  let value: unknown;
  try {
    value = JSON.parse(raw);
  } catch (error) {
    if (error instanceof SyntaxError) {
      return EMPTY_BINDINGS;
    }

    throw error;
  }

  if (!Array.isArray(value)) {
    return EMPTY_BINDINGS;
  }

  const entries: AcceptedBinding[] = [];
  const occupied = new Map<string, AcceptedBinding>();
  const conflicts = new Set<AcceptedBinding>();
  for (const rawEntry of value as unknown[]) {
    if (rawEntry === null || typeof rawEntry !== 'object') {
      continue;
    }

    const entry = rawEntry as AcceptedBinding;
    if (!validKey(entry) || typeof entry.chord !== 'string' || typeof entry.revision !== 'string' || entry.revision === '' || isReservedChord(entry.chord)) {
      continue;
    }

    const mac = resolveChord(entry.chord, 'mac');
    const other = resolveChord(entry.chord, 'other');
    if (mac === undefined || other === undefined) {
      continue;
    }

    const binding = copyBinding(entry, entry.chord, entry.revision);
    entries.push(binding);
    // A damaged or externally edited store never awards a collision to whichever row came first.
    for (const lock of [`mac:${mac}`, `other:${other}`, JSON.stringify([binding.pluginID, binding.scope, binding.resourceType, binding.action])]) {
      const prior = occupied.get(lock);
      if (prior === undefined) {
        occupied.set(lock, binding);
      } else {
        conflicts.add(prior);
        conflicts.add(binding);
      }
    }
  }

  return Object.freeze(conflicts.size === 0 ? entries : entries.filter(entry => !conflicts.has(entry)));
}

function validateBinding(bindings: readonly ActionChordBinding[], key: ActionChordKey, chord: string): 'invalid' | 'reserved' | 'collision' | undefined {
  if (!validKey(key) || parseChord(chord) === undefined) {
    return 'invalid';
  }

  if (isReservedChord(chord)) {
    return 'reserved';
  }

  if (conflicting(bindings, key, chord) !== undefined) {
    return 'collision';
  }

  return undefined;
}

export function createActionChordBindings(
  storage: Pick<Storage, 'getItem' | 'setItem'>,
  lock: ActionChordLock,
  watch?: (listener: () => void) => () => void,
): ActionChordBindings {
  const listeners = new Set<() => void>();
  let stop: (() => void) | undefined;
  let raw: string | null = null;
  let bindings = EMPTY_BINDINGS;
  const notify = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const read = (): readonly AcceptedBinding[] | undefined => {
    let latest: string | null;
    try {
      latest = storage.getItem(ACTION_CHORD_STORAGE_KEY);
    } catch {
      // Private browsing or a blocked origin can make Web Storage inaccessible.
      return undefined;
    }

    if (latest !== raw) {
      raw = latest;
      bindings = decode(latest);
    }

    return bindings;
  };

  const save = (next: readonly AcceptedBinding[]): 'storage' | undefined => {
    const encoded = JSON.stringify(next);
    try {
      storage.setItem(ACTION_CHORD_STORAGE_KEY, encoded);
    } catch {
      return 'storage';
    }

    raw = encoded;
    bindings = Object.freeze(next);
    return undefined;
  };

  const snapshot = () => read() ?? EMPTY_BINDINGS;

  // Every window uses the same transaction. A storage event is a notification,
  // not a fence: read the actual value once the exclusive lock is held.
  const update = async <Problem extends ActionChordBindingError>(
    edit: (latest: readonly AcceptedBinding[]) => readonly AcceptedBinding[] | Problem | undefined,
  ): Promise<Problem | 'storage' | undefined> => {
    let written = false;
    let outcome: Problem | 'storage' | undefined;
    try {
      outcome = await lock(() => {
        const latest = read();
        if (latest === undefined) {
          return 'storage';
        }

        const next = edit(latest);
        if (next === undefined || typeof next === 'string') {
          return next;
        }

        const error = save(next);
        written = error === undefined;
        return error;
      });
    } catch {
      return 'storage';
    }

    if (written) {
      notify();
    }

    return outcome;
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        stop = watch?.(notify);
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop?.();
          stop = undefined;
        }
      };
    },
    snapshot,
    get: (key) => snapshot().find(one => sameKey(one, key))?.chord,
    conflict: (key, chord) => conflicting(snapshot(), key, chord),
    validate: (key, chord) => {
      const latest = read();
      return latest === undefined ? 'storage' : validateBinding(latest, key, chord);
    },
    set: async (key, chord, expectedRevision) => update(latest => {
      const index = latest.findIndex(one => sameKey(one, key));
      const previous = latest[index];
      if (previous?.revision !== expectedRevision) {
        return 'changed';
      }

      const error = validateBinding(latest, key, chord);
      if (error !== undefined) {
        return error;
      }

      if (previous?.chord === chord) {
        return undefined;
      }

      const next = latest.slice();
      const entry = copyBinding(key, chord, crypto.randomUUID());
      if (index < 0) {
        next.push(entry);
      } else {
        next[index] = entry;
      }

      return next;
    }),
    remove: async (key, expectedRevision) => update<'changed'>(latest => {
      const index = latest.findIndex(one => sameKey(one, key));
      if (latest[index]?.revision !== expectedRevision) {
        return 'changed';
      }

      if (index < 0) {
        return undefined;
      }

      const next = latest.slice();
      next.splice(index, 1);
      return next;
    }),
  };
}

const windowBindings = new WeakMap<Window, ActionChordBindings>();

export function useActionChordBindings(): ActionChordBindings {
  const [bindings] = useState(() => {
    const scope = window;
    const existing = windowBindings.get(scope);
    if (existing !== undefined) {
      return existing;
    }

    const lock: ActionChordLock = async <T>(apply: () => T): Promise<T> => {
      const locks = scope.navigator.locks;
      if (locks === undefined) {
        throw new Error('Web Locks unavailable');
      }

      return locks.request(ACTION_CHORD_STORAGE_KEY, apply);
    };

    const created = createActionChordBindings({
      getItem: key => scope.localStorage.getItem(key),
      setItem: (key, value) => {
        scope.localStorage.setItem(key, value); 
      },
    }, lock, (listener) => {
      const changed = (event: StorageEvent): void => {
        if (event.key === null || event.key === ACTION_CHORD_STORAGE_KEY) {
          listener();
        }
      };

      scope.addEventListener('storage', changed);
      return () => {
        scope.removeEventListener('storage', changed); 
      };
    });
    windowBindings.set(scope, created);
    return created;
  });
  return bindings;
}

export type ProjectedChord = { readonly item: ActionItemV1; readonly chord: string };

function actionFor(items: readonly ActionItemV1[], key: ActionChordKey): ActionItemV1 | undefined {
  let found: ActionItemV1 | undefined;
  for (const item of items) {
    if (item.ref.target.pluginID !== key.pluginID || item.ref.action !== key.action ||
        item.descriptor.scope !== key.scope || resourceTypeOf(item) !== key.resourceType) {
      continue;
    }

    if (found !== undefined && found !== item) {
      return undefined;
    }

    found = item;
  }

  if (found === undefined || found.disabledReason !== undefined || found.descriptor.hidden === true ||
      (found.descriptor.effect === 'read' && found.descriptor.confirmation !== undefined)) {
    return undefined;
  }

  return found;
}

/** A suggestion has no keyboard or palette presence unless the user accepted a binding. */
export function projectChords(items: readonly ActionItemV1[], bindings: readonly ActionChordBinding[], platform: Platform): readonly ProjectedChord[] {
  if (items.length === 0 || bindings.length === 0) {
    return EMPTY_CHORDS;
  }

  const projected = new Map<string, ProjectedChord | undefined>();
  for (const binding of bindings) {
    const physical = resolveChord(binding.chord, platform);
    if (physical === undefined || isReservedChord(binding.chord)) {
      continue;
    }

    const item = actionFor(items, binding);
    if (item !== undefined) {
      projected.set(physical, projected.has(physical) ? undefined : { item, chord: binding.chord });
    }
  }

  return [...projected.values()].filter(one => one !== undefined);
}

/** Run against the foreground target at the time of the press, not a captured catalog frame. */
export function useActionChords(host: Pick<ActionHost, 'active' | 'current' | 'runner'> | undefined): void {
  const bindings = useActionChordBindings();
  useChordRoute('actions', (event, { platform }) => {
    if (host === undefined) {
      return;
    }

    const chord = chordFromEvent(event, platform);
    if (chord === undefined) {
      return;
    }

    const physical = resolveChord(chord, platform);
    const binding = bindings.snapshot().find(one => resolveChord(one.chord, platform) === physical);
    if (binding === undefined) {
      return;
    }

    const item = actionFor(host.active(), binding);
    if (item === undefined || !host.current(item)) {
      return;
    }

    event.preventDefault();
    triggerAction(host.runner, item, {
      current: () => bindings.snapshot().some(one => one.revision === binding.revision && one.chord === binding.chord && sameKey(one, binding)) &&
        host.current(item) && actionFor(host.active(), binding) === item,
      watch: bindings.subscribe,
    });
  }, { enabled: host !== undefined });
}
