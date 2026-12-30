import { concealedValue } from '@omniviewdev/kit';
import { ResourceClient } from '@omniviewdev/runtime/api';
import { valueToJSON, type Value } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useState } from 'react';

// What of a record a page covers until the person asks for it. The host says which values may be secret (`ConcealedValues`): the page keeps no rule of names, marks or shapes of its own, and draws nothing of a body before it has the answer.

/** What the page's own words hold where a covered value is. */
export const COVERED = { kind: 'string', value: '(hidden: may be secret)' } as const;

/** The values to cover, each as the steps to it from the root of the body. */
export type Covered = ReadonlyArray<readonly string[]>;

/** The paths that go on through each step beneath `depth`, by the step. */
function beneath(paths: Covered, depth: number): ReadonlyMap<string, Covered> {
  const under = new Map<string, Array<readonly string[]>>();
  for (const path of paths) {
    const step = path[depth] ?? '';
    let held = under.get(step);
    if (held === undefined) {
      under.set(step, (held = []));
    }

    held.push(path);
  }

  return under;
}

/** `value` with `shown` at each of the paths. Only what a path goes through is copied. */
export function cover(value: Value, paths: Covered, shown: Value, depth = 0): Value {
  if (paths.some((path) => path.length === depth)) {
    return shown;
  }

  if ((value.kind !== 'map' && value.kind !== 'list') || paths.length === 0) {
    return value;
  }

  const under = beneath(paths, depth);
  const next = (item: Value, step: string): Value => {
    const on = under.get(step);
    return on === undefined ? item : cover(item, on, shown, depth + 1);
  };

  return value.kind === 'list'
    ? { kind: 'list', value: value.value.map((item, index) => next(item, String(index))) }
    : {
        kind: 'map',
        value: Object.fromEntries(
          Object.entries(value.value).map(([name, item]) => [name, next(item, name)]),
        ),
      };
}

/** `value` as the JSON a tree draws, with a value that the tree reads only when the person asks for it at each of the paths. `depth` is the steps already taken to `value`, and `of` names the object it is of. */
export function coveredJSON(value: Value, paths: Covered, depth: number, of: string): unknown {
  if (paths.length === 0) {
    return valueToJSON(value);
  }

  if (paths.some((path) => path.length === depth)) {
    const text = String(valueToJSON(value));
    // A value shown of one object is covered again on another at its place, as one made again under its name is.
    return concealedValue({ reveal: async () => text, resetKey: `${of}\u0000${text}` });
  }

  const under = beneath(paths, depth);
  const next = (item: Value, step: string) =>
    coveredJSON(item, under.get(step) ?? [], depth + 1, of);
  if (value.kind === 'list') {
    return value.value.map((item, index) => next(item, String(index)));
  }

  return value.kind === 'map'
    ? Object.fromEntries(
        Object.entries(value.value).map(([name, item]) => [name, next(item, name)]),
      )
    : valueToJSON(value);
}

/** The path of a name, as one text that no other path has. */
export const declaredKey = (path: ReadonlyArray<string | number>): string =>
  JSON.stringify(path.map(String));

type Concealed = Awaited<ReturnType<typeof ResourceClient.ConcealedValues>>;
type Ask = { readonly verdict: unknown; readonly of: string; readonly body: Value };
type Screen = Ask & { readonly paths: Covered | undefined; readonly declared: ReadonlySet<string> };

/**
 * The body a page may draw from, with the paths to cover in it: `undefined` until the host has said, and `paths` left out where it could not. One question is out at a time: while a newer body of the same object waits, the body and the paths the
 * host last answered for stand, and the newest is asked about when the answer is in, so that an object that changes faster than the host answers is still drawn. `verdict` is what the host said of the type's schema: another one asks again, and
 * nothing answered under the one before is drawn. `of` names the object: nothing answered for another, as one made again at the same address is, is drawn.
 */
export function useCovered(
  plugin: string,
  connection: string,
  type: string,
  verdict: unknown,
  of: string,
  body: Value | undefined,
): Pick<Screen, 'body' | 'paths' | 'declared'> | undefined {
  const [screen, setScreen] = useState<Screen>();
  const [asked, setAsked] = useState<Ask>();
  if (
    body !== undefined &&
    (asked?.verdict !== verdict || asked?.of !== of) &&
    (screen?.body !== body || screen.verdict !== verdict || screen.of !== of)
  ) {
    setAsked({ verdict, of, body });
  }

  useEffect(() => {
    if (asked === undefined) {
      return undefined;
    }

    let wanted = true;
    const answer = (said: Concealed | undefined) => {
      if (wanted) {
        setScreen({
          ...asked,
          paths: said?.covered,
          declared: new Set(said?.declared.map(declaredKey)),
        });
        setAsked(undefined);
      }
    };

    ResourceClient.ConcealedValues(plugin, { connection }, type, asked.body).then(answer, () => {
      answer(undefined);
    });
    return () => {
      wanted = false;
    };
  }, [plugin, connection, type, asked]);
  return body === undefined || screen?.verdict !== verdict || screen?.of !== of
    ? undefined
    : screen;
}
