import { isMap, isScalar, isSeq, parseDocument } from 'yaml';

import type { Value } from '../../packages/omniviewdev-runtime/src/resource/v2/domain';

const intMin = -(1n << 63n);
const intMax = (1n << 63n) - 1n;
const uintMax = (1n << 64n) - 1n;

function sourceNode(node: unknown): Value | undefined {
  if (isMap(node)) {
    const fields: Array<[string, Value]> = [];
    for (const pair of node.items) {
      if (!isScalar(pair.key) || typeof pair.key.value !== 'string') {
        return undefined;
      }

      const value = sourceNode(pair.value);
      if (value === undefined) {
        return undefined;
      }

      fields.push([pair.key.value, value]);
    }

    return { kind: 'map', value: Object.fromEntries(fields) };
  }

  if (isSeq(node)) {
    const items: Value[] = [];
    for (const item of node.items) {
      const value = sourceNode(item);
      if (value === undefined) {
        return undefined;
      }

      items.push(value);
    }

    return { kind: 'list', value: items };
  }

  if (!isScalar(node)) {
    return undefined;
  }

  const { value } = node;
  if (value === null) {
    return { kind: 'null' };
  }

  switch (typeof value) {
    case 'string': return { kind: 'string', value };
    case 'boolean': return { kind: 'bool', value };
    // Native YAML writes integral doubles with a fractional suffix. Do not
    // reinterpret the parsed double as an integer, even when JS rounds it.
    case 'number': return Number.isFinite(value) ? { kind: 'double', value } : undefined;
    case 'bigint': return value >= intMin && value <= uintMax
      ? { kind: value > intMax ? 'uint64' : 'int64', value: value.toString() } : undefined;
    case 'function':
    case 'object':
    case 'symbol':
    case 'undefined':
      return undefined;
  }
}

/** Read display metadata only. Unsupported ownership evidence never blocks editing. */
export function readEditorMetadata(text: string) {
  const source = parseDocument(text, { prettyErrors: false, intAsBigInt: true });
  const kind = source.get('kind');
  const apiVersion = source.get('apiVersion');
  return {
    kind: typeof kind === 'string' ? kind : 'Resource',
    apiVersion: typeof apiVersion === 'string' ? apiVersion : undefined,
    ownership: source.errors.length === 0 && isSeq(source.getIn(['metadata', 'managedFields'])) ? sourceNode(source.contents) : undefined,
  };
}
