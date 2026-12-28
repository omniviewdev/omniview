import type { GraphSignalSubject } from '@omniviewdev/runtime/api';
import type { NamedResource, ReadResource } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';

import {
  subjectFromJSON,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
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

/** The action target of the JSON of a subject: the one decoder, then the one projection. */
const targetOfJSON = (pluginID: string, json: unknown) => {
  const subject = subjectFromJSON(json);
  return subject === undefined ? undefined : targetOfSubject(pluginID, subject);
};

it('maps a graph result and a signals subject to equal targets', () => {
  const fromGraph = resource();
  const signal: GraphSignalSubject = { id: 'node-7', resource: resource() };

  const a = targetOfJSON(fromGraph.pluginID, fromGraph);
  const b = targetOfJSON(signal.resource.pluginID, signal.resource);

  expect(a).toEqual(b);
  expect(a).toEqual({
    pluginID: 'widgets',
    route: { connection: 'c1' },
    reference: { address: fromGraph.reference.address, incarnation: 'uid-1' },
  });
});

it('keeps no member of the hub resource that is not the subject', () => {
  const target = targetOfJSON('widgets', resource());

  expect(Object.keys(target ?? {}).sort()).toEqual(['pluginID', 'reference', 'route']);
  expect(JSON.stringify(target)).not.toContain('addressKey');
});

it('drops an incarnation the hub leaves null and takes a part as it is', () => {
  const { reference } = resource();
  const target = targetOfJSON('widgets', {
    route: { connection: 'c1' },
    reference: { address: reference.address, incarnation: null },
    part: { kind: 'container', name: 'main' },
  });

  expect(target?.reference).toEqual({ address: reference.address });
  expect(target?.part).toEqual({ kind: 'container', name: 'main' });
});

it('has no label in the target of a subject that has one', () => {
  const { reference } = resource();
  const subject: SubjectV1 = {
    kind: 'resource',
    route: { connection: 'c1' },
    reference: { address: reference.address, incarnation: 'uid-1' },
    label: 'Gadget one',
  };

  expect(targetOfSubject('widgets', subject)).toEqual({
    pluginID: 'widgets',
    route: { connection: 'c1' },
    reference: { address: reference.address, incarnation: 'uid-1' },
  });
});

it('refuses an empty incarnation instead of drawing an unpinned reference', () => {
  const { reference } = resource();
  const route = { connection: 'c1' };

  expect(
    targetOfJSON('widgets', { route, reference: { address: reference.address, incarnation: '' } }),
  ).toBeUndefined();
  expect(
    targetOfSubject('widgets', {
      kind: 'resource',
      route,
      reference: { address: reference.address, incarnation: '' },
    }),
  ).toBeUndefined();
});

it('refuses a part the SDK refuses', () => {
  const { reference } = resource();
  const route = { connection: 'c1' };
  const withPart = (
    part: { kind: string; name: string },
    held: typeof reference | null = reference,
  ) => targetOfJSON('widgets', { route, reference: held, part });

  expect(withPart({ kind: 'container', name: 'main' }, null)).toBeUndefined();
  expect(withPart({ kind: '', name: 'main' })).toBeUndefined();
  expect(withPart({ kind: 'container', name: '' })).toBeUndefined();
  expect(withPart({ kind: 'container', name: 'n'.repeat(257) })).toBeUndefined();
  expect(withPart({ kind: 'container', name: 'é'.repeat(129) })).toBeUndefined();
  expect(withPart({ kind: 'container', name: '\uD800' })).toBeUndefined();
  expect(withPart({ kind: 'container', name: 'n'.repeat(256) })).toBeDefined();
  expect(withPart({ kind: 'container', name: 'é'.repeat(128) })).toBeDefined();
  expect(withPart({ kind: 'container', name: '😀' })).toBeDefined();

  // A subject built in code is held to the same rule as one decoded.
  const built = (part: { kind: string; name: string }): SubjectV1 => ({
    kind: 'resource',
    route,
    reference: { address: reference.address },
    part,
  });
  expect(targetOfSubject('widgets', built({ kind: 'container', name: '' }))).toBeUndefined();
  expect(
    targetOfSubject('widgets', built({ kind: 'container', name: 'n'.repeat(257) })),
  ).toBeUndefined();
  expect(targetOfSubject('widgets', built({ kind: 'container', name: 'main' }))?.part).toEqual({
    kind: 'container',
    name: 'main',
  });
});

it('is a connection target when the subject names no resource', () => {
  const target = targetOfJSON(
    'widgets',
    JSON.parse('{ "route": { "connection": "c1" }, "reference": null, "part": null }'),
  );

  expect(target).toEqual({ pluginID: 'widgets', route: { connection: 'c1' } });
  expect(
    targetOfSubject('widgets', {
      kind: 'connection',
      route: { connection: 'c1' },
      label: 'Production',
    }),
  ).toEqual({ pluginID: 'widgets', route: { connection: 'c1' } });
});

it('has no target for a subject that holds the members of another arm, rather than a wider one', () => {
  const { reference } = resource();
  const route = { connection: 'c1' };
  // Inputs that are only structurally subjects, as a spread or a plugin's object can be: the type cannot rule out members of another arm.
  const loose = (members: Record<string, unknown>): SubjectV1 => members as unknown as SubjectV1;
  const withReference = loose({
    kind: 'connection',
    route,
    reference: { address: reference.address },
  });
  const withPart = loose({ kind: 'connection', route, part: { kind: 'container', name: 'main' } });
  const typed = loose({
    kind: 'resource',
    route,
    reference: { address: reference.address },
    plugin: 'widgets',
    provider: 'widgets',
    type: 'gadgets',
  });
  const unknown = { kind: 'bogus', route } as unknown as SubjectV1;

  // Each of these would otherwise be the connection's target, which is a wider one than the person pointed at.
  for (const subject of [withReference, withPart, typed, unknown]) {
    expect(targetOfSubject('widgets', subject), JSON.stringify(subject)).toBeUndefined();
  }
});

it('has no target for what is tagged as a type or an unknown arm when it is decoded', () => {
  const route = { connection: 'c1' };

  expect(
    targetOfJSON('widgets', {
      kind: 'type',
      route,
      plugin: 'widgets',
      provider: 'widgets',
      type: 'gadgets',
    }),
  ).toBeUndefined();
  expect(targetOfJSON('widgets', { kind: 'bogus', route })).toBeUndefined();
});

it('has no action target for a type', () => {
  expect(
    targetOfSubject('widgets', {
      kind: 'type',
      route: { connection: 'c1' },
      plugin: 'widgets',
      provider: 'widgets',
      type: 'gadgets',
    }),
  ).toBeUndefined();
});
