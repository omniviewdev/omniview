import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import {
  useCallback,
  useContext,
  useEffect,
  useInsertionEffect,
  useState,
  useSyncExternalStore,
} from 'react';
import { draftId, draftLost } from '../shell/core/drafts';
import {
  dropDraft,
  dropWithLoad,
  formDrawn,
  keepDraft,
  keptBeside,
  keptDraft,
  KEPT_IN_ALL,
  mountForm,
  readKept,
  watchKept,
  type Kept,
} from '../shell/core/keptDrafts';
import { DraftPlace } from './draftPlace';

/** The most JSON that the window keeps of one value, in characters. */
export const KEPT_LIMIT = 1_048_576;

/** Whether two values are one as JSON says them: the order of keys is none of it. */
function same(a: unknown, b: unknown): boolean {
  if (Object.is(a, b)) {
    return true;
  }

  if (
    typeof a !== 'object' ||
    a === null ||
    typeof b !== 'object' ||
    b === null ||
    Array.isArray(a) !== Array.isArray(b)
  ) {
    return false;
  }

  const keys = Object.keys(a);
  return (
    keys.length === Object.keys(b).length &&
    keys.every((key) => Object.hasOwn(b, key) && same(Reflect.get(a, key), Reflect.get(b, key)))
  );
}

/** Whether a value has the shape of the one that the form opens with: the same types and the same keys. What an array holds is as the first of it, and a key that opens with nothing takes anything. */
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
    return (
      like.length === 0 || (value as readonly unknown[]).every((each) => shaped(each, like[0]))
    );
  }

  return (
    Object.keys(value).every((key) => Object.hasOwn(like, key)) &&
    Object.entries(like).every(
      ([key, part]) =>
        part === undefined || (Object.hasOwn(value, key) && shaped(Reflect.get(value, key), part)),
    )
  );
}

function jsonOf(value: unknown): string | undefined {
  try {
    return JSON.stringify(value);
  } catch {
    return undefined;
  }
}

/** Why no later load gets a value, or nothing for one that it does. One that a later load without `parse` could not read is such: an update that did not wait for it would lose it. */
function whyNot(
  key: string,
  value: unknown,
  json: string | undefined,
  opening: unknown,
  parsed: boolean,
): string | undefined {
  if (json === undefined) {
    return 'its value is no JSON';
  }

  if (json.length > KEPT_LIMIT) {
    return `its value is over ${String(KEPT_LIMIT)} characters of JSON`;
  }

  if (keptBeside(key) + json.length > KEPT_IN_ALL) {
    return `the window keeps at most ${String(KEPT_IN_ALL)} characters of JSON`;
  }

  // What a later load gets is the JSON, which is not always the value (`NaN` is `null` there). A string and a boolean are.
  return parsed ||
    shaped(
      typeof value === 'string' || typeof value === 'boolean' ? value : JSON.parse(json),
      opening,
    )
    ? undefined
    : 'its JSON has not the shape of `initial`, so it needs `parse`';
}

/**
 * `useDraft` of the curated entry for one load of a plugin, beside `useUnsaved` (`unsavedHook.ts`): what it keeps is that plugin's, whatever calls it, and another plugin has no way to it. Every value stays for this load, whatever draws its form; its size
 * and shape decide only whether a later load gets it, and one that gets none is waited for and asked about as `useUnsaved` is. A change is taken only from a form that is drawn, of a load that stands.
 */
export function draftHook(
  plugin: string,
  load: AbortSignal,
  development: boolean,
  name?: string,
): typeof Runtime.useDraft {
  // What no later load gets ends with this one. Where a save of a linked plugin ends it, no one was asked.
  load.addEventListener(
    'abort',
    () => {
      if (dropWithLoad(load) && development) {
        draftLost(plugin, name);
      }
    },
    { once: true },
  );
  // What this load has warned of, so that each is said once.
  const warned = new Set<string>();
  const warn = (said: string) => {
    if (!warned.has(said)) {
      warned.add(said);
      console.warn(`[drafts] ${plugin}: ${said}`);
    }
  };

  return function useDraft<T>(title: string, initial: T, options?: Runtime.DraftOptions<T>) {
    const place = useContext(DraftPlace);
    const label = typeof title === 'string' ? title : '';
    const of = typeof options?.of === 'string' ? options.of : undefined;
    const parse = options?.parse;
    const key = JSON.stringify([place?.tab, plugin, place?.offer, place?.page, label, of]);
    // As `useState`: the first `initial` of this draft is what it opens with.
    const [start, setStart] = useState(() => ({ key, initial }));
    if (start.key !== key) {
      setStart({ key, initial });
    }

    // Unique in the window, also across its React roots.
    const [writer] = useState(draftId);
    const opening = start.key === key ? start.initial : initial;
    const accept = useCallback(
      (json: unknown): unknown => (parse ? parse(json) : shaped(json, opening) ? json : undefined),
      [parse, opening],
    );
    const read = useCallback(() => readKept(key, load, accept), [key, accept]);
    const stored = useSyncExternalStore(watchKept, read);
    // A kept `null` or `undefined` is a value: only no draft is the opening one.
    const valueOf = useCallback(
      (draft: Kept | undefined): T =>
        draft === undefined || draft.unreadable === true ? opening : (draft.value as T),
      [opening],
    );

    // A value that this load cannot use is let go of, and said lost: nobody was asked. One that the form opens with by now is no draft.
    useEffect(() => {
      const draft = read();
      if (draft?.unreadable === true) {
        dropDraft(key);
        draftLost(plugin, name);
      } else if (draft !== undefined && same(draft.value, opening)) {
        dropDraft(key);
      }
    }, [key, read, stored, opening]);

    // The forms that are drawn: a change is taken from these alone. An insertion effect: a section or a tab that is hidden keeps its form, as it keeps state.
    useInsertionEffect(() => {
      const form = mountForm(key, writer);
      if (form.count > 1 && development) {
        warn(
          `two forms of one place are "${label}"; say which thing each is for with \`of\`, or they share one value.`,
        );
      }

      return form.leave;
    }, [key, writer, label]);

    const set = useCallback(
      (next: T | ((previous: T) => T)) => {
        // What a form that is gone, or a load that ended, says late changes nothing: a newer form may hold what was typed since.
        const stands = () => !load.aborted && formDrawn(key, writer);
        if (!stands()) {
          return;
        }

        // Read here and not from the render, so that two changes in one event both count.
        const value =
          typeof next === 'function' ? (next as (previous: T) => T)(valueOf(read())) : next;
        if (!stands()) {
          return;
        }

        if (same(value, opening)) {
          dropDraft(key);
          return;
        }

        const json = jsonOf(value);
        const why = whyNot(key, value, json, opening, parse !== undefined);
        if (why !== undefined) {
          warn(`"${label}" is kept until the plugin loads again: ${why}. An update waits for it.`);
        }

        const where = place?.where();
        const thing = of === undefined || of === '' ? label : `${label} (${of})`;
        keepDraft(key, {
          plugin,
          owner: place?.owner ?? plugin,
          offer: place?.offer,
          tab: place?.tab,
          page: place?.page ?? '',
          connection: place?.connection,
          name:
            where === undefined || where === '' || where === label ? thing : `${thing} · ${where}`,
          text: why === undefined ? json : undefined,
          value,
          by: load,
          writer,
        });
      },
      [key, label, of, parse, opening, place, read, valueOf, writer],
    );

    const clear = useCallback(() => {
      // A form that sends, is taken away and clears afterwards clears what it wrote, and nothing that another has written since.
      if (!load.aborted && (formDrawn(key, writer) || keptDraft(key)?.writer === writer)) {
        dropDraft(key);
      }
    }, [key, writer]);

    return [valueOf(stored), set, clear] as const;
  };
}
