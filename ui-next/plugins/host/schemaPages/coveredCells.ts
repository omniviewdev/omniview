import { ResourceClient } from '@omniviewdev/runtime/api';
import { exactAt, type FieldPath, type HostRecord, type Value } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useEffect, useMemo, useState } from 'react';

// Which of the texts a list draws of a type are covered, by the one rule of the host's page of an object (`ConcealedRows`). Until the host has said of a row, and where it cannot say, the row's texts are not drawn.

/** The most rows one question is about. */
const ROWS = 500;

/** What stands for a text of a row: itself, or covered; nothing is known of one the host has not said. */
export type CellPrivacy = 'shown' | 'covered' | 'unread';

/** The texts of a row at the paths, as the part of its body they lie in. None where the row holds no text there. */
function partOf(row: HostRecord, paths: readonly FieldPath[]): { readonly key: string; readonly body: Value } | undefined {
  const texts: Array<readonly [FieldPath, string]> = [];
  for (const path of paths) {
    const value = exactAt(row.record, path);
    if (value?.kind === 'string' && value.value !== '') {
      texts.push([path, value.value]);
    }
  }

  if (texts.length === 0) {
    return undefined;
  }

  type Tree = { [name: string]: Tree | string };
  const tree: Tree = {};
  for (const [path, text] of texts) {
    let at = tree;
    for (const step of path.slice(0, -1)) {
      const next = at[step];
      at = typeof next === 'object' ? next : (at[step] = {});
    }

    at[path.at(-1) ?? ''] = text;
  }

  const valueOf = (node: Tree | string): Value => (typeof node === 'string'
    ? { kind: 'string', value: node }
    : { kind: 'map', value: Object.fromEntries(Object.entries(node).map(([name, member]) => [name, valueOf(member)])) });
  return { key: JSON.stringify(texts), body: valueOf(tree) };
}

export function useCoveredCells(plugin: string, connection: string, type: string, paths: readonly FieldPath[]): {
  /** The rows the list holds: what is not yet known of them is asked about. */
  readonly ask: (rows: readonly HostRecord[]) => void;
  readonly privacyOf: (row: HostRecord, path: FieldPath) => CellPrivacy;
} {
  // By the texts asked about, which the answer depends on and nothing else of a row does: the covered paths, or `null` where the host could not say.
  const [said, setSaid] = useState<ReadonlyMap<string, ReadonlySet<string> | null>>(() => new Map());
  const [rows, setRows] = useState<readonly HostRecord[]>([]);
  const wanted = useMemo(() => {
    const unknown = new Map<string, Value>();
    for (const row of rows) {
      const part = partOf(row, paths);
      if (part !== undefined && !said.has(part.key)) {
        unknown.set(part.key, part.body);
        if (unknown.size === ROWS) {
          break;
        }
      }
    }

    return unknown;
  }, [rows, paths, said]);

  useEffect(() => {
    if (wanted.size === 0) {
      return undefined;
    }

    let live = true;
    const answer = (found: ReadonlyArray<ReadonlyArray<readonly string[]>> | undefined) => {
      if (live) {
        setSaid((before) => new Map([...before, ...[...wanted.keys()].map((key, index) => [key, found === undefined ? null : new Set(found[index]?.map((path) => JSON.stringify(path)))] as const)]));
      }
    };

    ResourceClient.ConcealedRows(plugin, { connection }, type, [...wanted.values()]).then(answer, () => {
      answer(undefined);
    });
    return () => {
      live = false;
    };
  }, [plugin, connection, type, wanted]);

  const privacyOf = useCallback((row: HostRecord, path: FieldPath): CellPrivacy => {
    const part = partOf(row, paths);
    if (part === undefined || exactAt(row.record, path)?.kind !== 'string') {
      return 'shown';
    }

    const covered = said.get(part.key);
    return covered == null ? 'unread' : covered.has(JSON.stringify(path)) ? 'covered' : 'shown';
  }, [paths, said]);
  return { ask: setRows, privacyOf };
}
