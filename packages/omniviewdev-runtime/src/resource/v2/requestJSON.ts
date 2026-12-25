// The transport corpus loads this file directly with Node.
import { actionNumberToken } from '../../action/catalogJSON.ts';
import type { HostActionBudgetRequest, HostActionRequest } from '../../action/hostTypes';
import { assertActivityProposals } from '../../activity/proposals.ts';
import type { ActivityPresentation } from '../../activity/types';

type Position =
  | 'request' | 'actionEnvelope' | 'actionRequests' | 'descriptor' | 'schema' | 'properties' | 'number' | 'count' | 'literal'
  | 'resourceEnvelope' | 'resourceRequest' | 'resourceReference' | 'resourceAddress' | 'resourceTypeTarget'
  | 'resourceType' | 'resourceRoute' | 'resourceConnection';

export class ResourceActionTargetError extends Error {
  constructor() {
    super('The action requires a resource target.');
  }
}

function childPosition(position: Position, key: string): Position | undefined {
  // The guarded target path accepts only canonical wire spellings, not aliases.
  switch (position) {
    case 'resourceEnvelope':
      if (key === 'request') return 'resourceRequest';
      if (key === 'pluginID' || key === 'presentation') return;
      throw new ResourceActionTargetError();
    case 'resourceRequest':
      if (key === 'reference') return 'resourceReference';
      if (key === 'typeTarget') return 'resourceTypeTarget';
      if (key === 'expectedDescriptor') return 'descriptor';
      if (key === 'route') return 'resourceRoute';
      if (key === 'action' || key === 'input' || key === 'operationId') return;
      throw new ResourceActionTargetError();
    case 'resourceRoute':
      if (key === 'connection') return 'resourceConnection';
      throw new ResourceActionTargetError();
    case 'resourceReference':
      if (key === 'address') return 'resourceAddress';
      if (key === 'incarnation') return;
      throw new ResourceActionTargetError();
    case 'resourceAddress':
    case 'resourceTypeTarget':
      if (key === 'type') return 'resourceType';
      if (key === 'authority' || key === 'provider' || key === 'scope' || (position === 'resourceAddress' && key === 'id')) return;
      throw new ResourceActionTargetError();
    case 'actionEnvelope':
      if (key === 'request') return 'request';
      if (key === 'requests') return 'actionRequests';
      break;
    case 'request':
      if (key === 'expectedDescriptor') return 'descriptor';
      break;
    case 'descriptor':
      if (key === 'paramsSchema' || key === 'outputSchema' || key === 'progressSchema') return 'schema';
      break;
    case 'schema':
      if (key === 'items') return 'schema';
      if (key === 'properties') return 'properties';
      if (key === 'minimum' || key === 'maximum') return 'number';
      if (key === 'minLength') return 'count';
      if (key === 'default') return 'literal';
      break;
    case 'properties':
      return 'schema';
  }
}

/** Transport encoding only: canonical DTOs remain unchanged, including double -0. */
export function encodeRequestJSON(input: unknown, routing: readonly string[] = []): string {
  return encodeJSON(input, routing);
}

export function encodeActionRequestJSON(input: HostActionRequest, routing: readonly string[] = []): string {
  return encodeJSON(input, routing, 'request');
}

/** Prove the curated caller's resource scope from the members actually emitted. */
export function encodeResourceActionRequestJSON(input: HostActionRequest, routing: readonly string[]) {
  return encodeGuardedAction(input, routing, 'resourceRequest');
}

type TargetEvidence = { resourceType: string; hasConnection: boolean };

function encodeGuardedAction(input: unknown, routing: readonly string[], position: 'resourceRequest' | 'resourceEnvelope') {
  const result = { encoded: '', resourceType: '', hasConnection: false };
  result.encoded = encodeJSON(input, routing, position, result);
  if (!result.hasConnection || result.resourceType === '') throw new ResourceActionTargetError();
  return result;
}

export function encodeActionEnvelopeJSON(
  input: { request: HostActionRequest } | { requests: readonly HostActionRequest[] },
  routing: readonly string[] = [],
): string {
  return encodeJSON(input, routing, 'actionEnvelope');
}

export function encodeActivityRequestJSON(
  input: { presentation?: ActivityPresentation }, routing: readonly string[] = [], resourceOnly = false,
): string {
  assertActivityProposals(input.presentation);
  return resourceOnly ? encodeGuardedAction(input, routing, 'resourceEnvelope').encoded : encodeJSON(input, routing, 'actionEnvelope');
}

/** Check the complete host lane request without retaining a second encoded payload. */
export function assertHostActionRequestBudget(pluginID: string, input: HostActionBudgetRequest): void {
  const { lane, request } = input;
  if (input.lane === 'tracked') assertActivityProposals(input.request.presentation);
  visitRequestJSON(request, [pluginID, lane], lane === 'unary' || lane === 'stream' ? 'request' : 'actionEnvelope');
}

function encodeJSON(input: unknown, routing: readonly string[], position?: Position, target?: TargetEvidence): string {
  const chunks: string[] = [];
  visitRequestJSON(input, routing, position, chunks, target);
  return chunks.join('');
}

function visitRequestJSON(
  input: unknown, routing: readonly string[], position?: Position, chunks?: string[], target?: TargetEvidence,
): void {
  const maxBytes = 32 << 20;
  const maxOuterBytes = (64 << 20) - (64 << 10);
  // Reserve 64 KiB for Wails method/envelope fields and routing arguments.
  let routingBytes = 0;
  for (const part of routing) {
    if (part.length > (64 << 10)) throw new RangeError('Request routing byte limit');
    routingBytes += new TextEncoder().encode(JSON.stringify(part)).length + 1;
  }
  if (routingBytes > (64 << 10) - 8192) throw new RangeError('Request routing byte limit');
  let bytes = 0;
  let outerBytes = 2;
  let nodes = 0;
  let fields = 0;
  const append = (text: string): void => {
    for (let index = 0; index < text.length; index++) {
      const unit = text.charCodeAt(index);
      let size = unit < 0x80 ? 1 : unit < 0x800 ? 2 : 3;
      if (unit >= 0xd800 && unit <= 0xdbff) {
        const next = text.charCodeAt(++index);
        if (!(next >= 0xdc00 && next <= 0xdfff)) throw new TypeError('Invalid Unicode');
        size = 4;
      } else if (unit >= 0xdc00 && unit <= 0xdfff) throw new TypeError('Invalid Unicode');
      bytes += size;
      outerBytes += unit === 34 || unit === 92 ? 2 : size;
      if (bytes > maxBytes || outerBytes > maxOuterBytes) throw new RangeError('Request JSON byte limit');
    }
    chunks?.push(text);
  };
  const string = (value: string): void => {
    if (value.length > maxBytes) throw new RangeError('Request JSON byte limit');
    // Reject malformed Unicode before JSON.stringify can repair it into escapes.
    for (let i = 0; i < value.length; i++) {
      const unit = value.charCodeAt(i);
      if (unit >= 0xd800 && unit <= 0xdbff) {
        const next = value.charCodeAt(++i);
        if (!(next >= 0xdc00 && next <= 0xdfff)) throw new TypeError('Invalid Unicode');
      } else if (unit >= 0xdc00 && unit <= 0xdfff) throw new TypeError('Invalid Unicode');
    }
    append(JSON.stringify(value));
  };
  const visit = (value: unknown, depth: number, at?: Position, entries?: [string, unknown][]): void => {
    if (++nodes > 262144 || depth > 64) throw new RangeError('Request JSON structural limit');
    if (at === 'literal') {
      // The JSON text of a default (`catalogJSON.ts`), written back as it came.
      if (typeof value !== 'string') throw new TypeError('Invalid action schema default');
      const scalar: unknown = JSON.parse(value);
      if (typeof scalar === 'string') string(scalar);
      else append(typeof scalar === 'boolean' ? value : actionNumberToken(value, false));
      return;
    }
    if (at === 'number' || at === 'count') {
      append(actionNumberToken(value, at === 'count'));
      return;
    }
    if (value === null) { append('null'); return; }
    if (typeof value === 'string') {
      string(value);
      if (target && value !== '') {
        if (at === 'resourceType') target.resourceType = value;
        if (at === 'resourceConnection') target.hasConnection = true;
      }
      return;
    }
    if (typeof value === 'boolean') { append(value ? 'true' : 'false'); return; }
    if (typeof value === 'number') {
      if (!Number.isFinite(value)) throw new TypeError('Request numbers must be finite');
      append(Object.is(value, -0) ? '-0' : JSON.stringify(value));
      return;
    }
    if (Array.isArray(value)) {
      append('[');
      for (let index = 0; index < value.length; index++) {
        if (++fields > 1048576) throw new RangeError('Request JSON field limit');
        if (index) append(',');
        visit(value[index], depth + 1, at === 'actionRequests' ? 'request' : undefined);
      }
      append(']');
      return;
    }
    if (typeof value === 'object') {
      append('{');
      let first = true;
      for (const [key, item] of entries ?? Object.entries(value)) {
        if (item === undefined) continue; // Optional DTO fields are absent on the wire.
        let route: [string, unknown][] | undefined;
        if ((at === 'request' || at === 'resourceRequest') && key === 'route' &&
            item !== null && typeof item === 'object' && !Array.isArray(item)) {
          route = Object.entries(item);
          // The SDK represents plugin scope with an absent route, not an empty AccessRoute.
          if (route.length === 1 && route[0]?.[0] === 'connection' && route[0][1] === '') continue;
        }
        if (++fields > 1048576) throw new RangeError('Request JSON field limit');
        if (!first) append(',');
        first = false;
        string(key); append(':'); visit(item, depth + 1, at && childPosition(at, key), route);
      }
      append('}');
      return;
    }
    throw new TypeError('Unsupported request JSON value');
  };
  visit(input, 0, position);
}
