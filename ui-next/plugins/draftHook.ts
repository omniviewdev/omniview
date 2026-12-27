import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { useCallback, useContext, useEffect, useId, useInsertionEffect, useState, useSyncExternalStore } from 'react';
import { draftLost } from '../shell/core/drafts';
import { dropDraft, keepDraft, keptDraft, readKept, watchKept } from '../shell/core/keptDrafts';
import { DraftPlace } from './draftPlace';

/** The most JSON that the window keeps of one value, in characters. */
export const KEPT_LIMIT = 1_048_576;

/** Whether two values are one as JSON says them: the order of keys is none of it. */
function same(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) {
    return true;
  }

  if (typeof a !== 'object' || a === null || typeof b !== 'object' || b === null || Array.isArray(a) !== Array.isArray(b)) {
    return false;
  }

  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((key) => Object.hasOwn(b, key) && same(Reflect.get(a, key), Reflect.get(b, key)));
}

/** Whether a value that was kept has the shape of the one that the form opens with: the same types and the same keys. What an array holds is as the first of it, and a key that opens with nothing takes anything. */
function shaped(value: unknown, like: unknown): boolean {
  if (like === null || value === null) {
    return like === value;
  }

  if (typeof like !== 'object') {
    return typeof value === typeof like;
  }

  if (typeof value !== 'object' || Array.isArray(value) !== Array.isArray(like)) {
    return false;
  }

  if (Array.isArray(like)) {
    return like.length === 0 || (value as readonly unknown[]).every((each) => shaped(each, like[0]));
  }

  return Object.keys(value).every((key) => Object.hasOwn(like, key))
    && Object.entries(like).every(([key, part]) => part === undefined || (Object.hasOwn(value, key) && shaped(Reflect.get(value, key), part)));
}

function jsonOf(value: unknown): string | undefined {
  try {
    return JSON.stringify(value);
  } catch {
    return undefined;
  }
}

/**
 * `useDraft` of the curated entry for one load of a plugin, beside `useUnsaved` (`unsavedHook.ts`): what it keeps is that plugin's, whatever calls it, and another plugin has no way to it. A value that is not kept is the component's that wrote it, as state is,
 * and held as `useUnsaved` holds, so that a dev save which drops it says so.
 */
export function draftHook(plugin: string, load: AbortSignal, development: boolean, name?: string): typeof Runtime.useDraft {
  let warned = false;
  return function useDraft<T>(title: string, initial: T, parse?: (kept: unknown) => T | undefined) {
    const place = useContext(DraftPlace);
    const label = typeof title === 'string' ? title : '';
    const key = JSON.stringify([place?.tab, plugin, place?.offer, place?.page, label]);
    // As `useState`: the first `initial` of this draft is what it opens with.
    const [start, setStart] = useState(() => ({ key, initial }));
    if (start.key !== key) {
      setStart({ key, initial });
    }

    const writer = useId();
    const opening = start.key === key ? start.initial : initial;
    const accept = useCallback((json: unknown): T | undefined => (parse ? parse(json) : shaped(json, opening) ? json as T : undefined), [parse, opening]);
    const read = useCallback(() => readKept(key, load, accept), [key, accept]);
    const stored = useSyncExternalStore(watchKept, read);
    // A kept `null` is a value: only nothing kept is the opening one.
    const orOpening = useCallback((kept: T | undefined): T => {
      if (kept === undefined) {
        return opening;
      }

      return kept;
    }, [opening]);

    // A value that this load cannot use is let go of.
    useEffect(() => {
      if (keptDraft(key) !== undefined && read() === undefined) {
        dropDraft(key);
      }
    }, [key, read, stored]);

    // What is not kept goes with the component that wrote it. An insertion effect: a section or a tab that is hidden keeps it, as it keeps state.
    useInsertionEffect(() => () => {
      const draft = keptDraft(key);
      if (draft?.writer !== writer || draft.text !== undefined) {
        return;
      }

      const lost = development && load.aborted;
      // Nothing may be drawn again from here.
      queueMicrotask(() => {
        if (keptDraft(key)?.writer === writer) {
          dropDraft(key);
          if (lost) {
            draftLost(plugin, name);
          }
        }
      });
    }, [key, writer]);

    const set = useCallback((next: T | ((previous: T) => T)) => {
      // Read here and not from the render, so that two changes in one event both count.
      const value = typeof next === 'function' ? (next as (previous: T) => T)(orOpening(read())) : next;
      if (same(value, opening)) {
        dropDraft(key);
        return;
      }

      const json = jsonOf(value);
      const text = json !== undefined && json.length <= KEPT_LIMIT ? json : undefined;
      if (text === undefined && !warned) {
        warned = true;
        console.warn(`[drafts] ${plugin}: "${label}" is not kept: its value is ${json === undefined ? 'no JSON' : `over ${String(KEPT_LIMIT)} characters of JSON`}. It is held while its form is drawn.`);
      }

      const where = place?.where();
      keepDraft(key, {
        plugin, owner: place?.owner ?? plugin, offer: place?.offer, tab: place?.tab, connection: place?.connection,
        name: where === undefined || where === '' || where === label ? label : `${label} · ${where}`,
        text, value, by: load, writer,
      });
    }, [key, label, opening, place, read, orOpening, writer]);

    const clear = useCallback(() => {
      dropDraft(key);
    }, [key]);

    return [orOpening(stored), set, clear] as const;
  };
}
