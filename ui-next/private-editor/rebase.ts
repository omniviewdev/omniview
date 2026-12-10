import { isAlias, isMap, isScalar, isSeq, parseDocument, type Node, type Scalar } from 'yaml';

function read(source: string) {
  const document = parseDocument(source, { intAsBigInt: true, prettyErrors: false });
  return document.errors.length === 0 && document.warnings.length === 0 &&
    isMap<Node, Node | null>(document.contents) && supported(document.contents) ? document : undefined;
}

function supported(node: Node | null): boolean {
  if (node === null) {
    return true;
  }

  if (isAlias(node) || node.tag !== undefined || node.anchor !== undefined) {
    return false;
  }

  if (isMap<Node, Node | null>(node)) {
    return node.items.every(pair => isScalar(pair.key) && typeof pair.key.value === 'string' && supported(pair.key) && supported(pair.value));
  }

  return isScalar(node) || (isSeq<Node>(node) && node.items.every(supported));
}

function equal(a: Node | null | undefined, b: Node | null | undefined): boolean {
  if (a == null || b == null) {
    return a === b;
  }

  if (isScalar(a) && isScalar(b)) {
    return Object.is(a.value, b.value);
  }

  if (isSeq<Node>(a) && isSeq<Node>(b)) {
    return a.items.length === b.items.length && a.items.every((value, index) => equal(value, b.items[index]));
  }

  if (isMap<Node, Node | null>(a) && isMap<Node, Node | null>(b)) {
    return a.items.length === b.items.length && a.items.every(pair => equal(pair.value, b.get(pair.key, true)));
  }

  return false;
}

/** Replay draft edits into the latest authorized source. Lists are atomic without merge semantics. */
export function rebaseSource(baseText: string, draftText: string, latestText: string) {
  const base = read(baseText);
  const draft = read(draftText);
  const latest = read(latestText);
  if (base === undefined || draft === undefined || latest === undefined) {
    return { kind: 'invalid' } as const;
  }

  const conflicts: string[] = [];
  let changed = false;
  function merge(before: Node | null | undefined, ours: Node | null | undefined, theirs: Node | null | undefined, path: string): Node | null | undefined {
    if (equal(before, ours) || equal(ours, theirs)) {
      return theirs;
    }

    if (equal(before, theirs)) {
      return ours;
    }

    if (isMap<Node, Node | null>(ours) && isMap<Node, Node | null>(theirs) && (before === undefined || isMap<Node, Node | null>(before))) {
      const keys = new Map<string, Scalar>();
      for (const { key } of [...(before?.items ?? []), ...ours.items]) {
        if (isScalar(key) && typeof key.value === 'string') {
          keys.set(key.value, key);
        }
      }

      for (const [name, key] of keys) {
        const current = theirs.get(key, true);
        const value = merge(before?.get(key, true), ours.get(key, true), current, `${path}/${name.replaceAll('~', '~0').replaceAll('/', '~1')}`);
        if (value === current) {
          continue;
        }

        if (value === undefined) {
          theirs.delete(key);
        } else {
          theirs.set(key, value);
        }

        changed = true;
      }

      return theirs;
    }

    conflicts.push(path || '/');
    return theirs;
  }

  const result = merge(base.contents, draft.contents, latest.contents, '');
  if (conflicts.length !== 0) {
    return { kind: 'conflict', paths: conflicts } as const;
  }

  if (result === draft.contents) {
    return { kind: 'merged', text: draftText } as const;
  }

  return { kind: 'merged', text: changed ? latest.toString({ lineWidth: 0 }) : latestText } as const;
}
