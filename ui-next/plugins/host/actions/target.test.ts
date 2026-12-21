import type { GraphSignalSubject, NamedResource, ReadResource } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';

import { targetOfSubject } from './target';

// What the graph hub sends for one resource of an answer (the JSON of the Go `graphquery.Resource`, which embeds the `Subject`).
const GRAPH_RESOURCE = `{
  "pluginID": "widgets",
  "route": { "connection": "c1" },
  "reference": {
    "address": { "provider": "widgets", "authority": "acme", "type": "gadgets", "scope": [{ "dimension": "zone", "value": "north" }], "id": "g-1" },
    "incarnation": "uid-1"
  },
  "addressKey": "widgets/acme/gadgets/g-1"
}`;

const resource = () => JSON.parse(GRAPH_RESOURCE) as NamedResource<ReadResource>;

it('maps a graph result and a signals subject to equal targets', () => {
  const fromGraph = resource();
  const signal: GraphSignalSubject = { id: 'node-7', resource: resource() };

  const a = targetOfSubject(fromGraph.pluginID, fromGraph);
  const b = targetOfSubject(signal.resource.pluginID, signal.resource);

  expect(a).toEqual(b);
  expect(a).toEqual({
    pluginID: 'widgets',
    route: { connection: 'c1' },
    reference: { address: fromGraph.reference.address, incarnation: 'uid-1' },
  });
});

it('keeps no member of the hub resource that is not the subject', () => {
  const target = targetOfSubject('widgets', resource());

  expect(Object.keys(target ?? {}).sort()).toEqual(['pluginID', 'reference', 'route']);
  expect(JSON.stringify(target)).not.toContain('addressKey');
});

it('drops an incarnation the hub leaves null and takes a part as it is', () => {
  const { reference } = resource();
  const target = targetOfSubject('widgets', {
    route: { connection: 'c1' },
    reference: { address: reference.address, incarnation: null },
    part: { kind: 'container', name: 'main' },
  });

  expect(target?.reference).toEqual({ address: reference.address });
  expect(target?.part).toEqual({ kind: 'container', name: 'main' });
});

it('refuses an empty incarnation instead of drawing an unpinned reference', () => {
  const { reference } = resource();

  expect(targetOfSubject('widgets', { route: { connection: 'c1' }, reference: { address: reference.address, incarnation: '' } })).toBeUndefined();
});

it('refuses a part the SDK refuses', () => {
  const { reference } = resource();
  const route = { connection: 'c1' };
  const withPart = (part: { kind: string; name: string }, held: typeof reference | null = reference) => targetOfSubject('widgets', { route, reference: held, part });

  expect(withPart({ kind: 'container', name: 'main' }, null)).toBeUndefined();
  expect(withPart({ kind: '', name: 'main' })).toBeUndefined();
  expect(withPart({ kind: 'container', name: '' })).toBeUndefined();
  expect(withPart({ kind: 'container', name: 'n'.repeat(257) })).toBeUndefined();
  expect(withPart({ kind: 'container', name: 'é'.repeat(129) })).toBeUndefined();
  expect(withPart({ kind: 'container', name: '\uD800' })).toBeUndefined();
  expect(withPart({ kind: 'container', name: 'n'.repeat(256) })).toBeDefined();
  expect(withPart({ kind: 'container', name: 'é'.repeat(128) })).toBeDefined();
  expect(withPart({ kind: 'container', name: '😀' })).toBeDefined();
});

it('is a connection target when the subject names no resource', () => {
  const target = targetOfSubject('widgets', JSON.parse('{ "route": { "connection": "c1" }, "reference": null, "part": null }'));

  expect(target).toEqual({ pluginID: 'widgets', route: { connection: 'c1' } });
});
