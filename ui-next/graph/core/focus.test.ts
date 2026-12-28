import { describe, expect, it } from 'vitest';
import { subjectKey } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { paramsOf } from '../route';
import {
  address,
  changePage,
  drawn,
  edge,
  farNode,
  incarnate,
  keyEdge,
  keyOf,
  neighbourhood,
  node,
  nodeChange,
  opened,
  PLUGIN,
  REQUEST,
  settle,
  stubNode,
  type World,
} from '../testing';
import { focusOf } from './focus';

// What the Graph page says it is focused on: the resource that is selected on the canvas, through the real model and the scene it draws. The model's own selection is all there is to read (the canvas is the kit's).

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
const idOf = (held: typeof CENTRE): string => keyOf(held.resource.reference.address);

/** What the page says as the route the tab is at asks for the same as the model: the one the model holds. */
const focusNow = (made: World) =>
  focusOf(made.model.getSnapshot(), made.model.getSnapshot().request);

describe('the focus of the Graph page', () => {
  it('is the resource of the selected node, in the route its own node came with, labelled with its name', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });

    const focus = focusNow(made);
    expect(focus).toEqual({
      kind: 'resource',
      route: { connection: 'north' },
      reference: { address: address('sprockets', 's1') },
      label: 's1',
    });
    expect(subjectKey(focus!)).toBeDefined();
  });

  it('carries the incarnation the history recorded for the node, so that two objects of one name are two focuses', async () => {
    const made = await drawn(neighbourhood([incarnate(CENTRE, 'first-incarnation')]));
    made.model.select({ kind: 'node', id: idOf(CENTRE) });
    const first = focusNow(made);
    expect(first).toMatchObject({
      kind: 'resource',
      reference: { incarnation: 'first-incarnation' },
    });

    const again = await drawn(neighbourhood([incarnate(CENTRE, 'second-incarnation')]));
    again.model.select({ kind: 'node', id: idOf(CENTRE) });
    expect(subjectKey(focusNow(again)!)).not.toBe(subjectKey(first!));
  });

  it('is none while nothing is selected, though the inspector says what the graph is centred on', async () => {
    const made = await drawn(neighbourhood([CENTRE]));
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'node' });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a relationship', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    const id = [...(made.model.getSnapshot().scene?.edgeById.keys() ?? [])][0] ?? '';
    made.model.select({ kind: 'edge', id });
    expect(made.model.getSnapshot().selection).toEqual({ kind: 'edge', id });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a stub, which stands for a resource the window may not read and names none', async () => {
    const made = await drawn(
      neighbourhood([CENTRE, stubNode('vault', 'secrets', 1)], [keyEdge(0, 1)]),
    );
    const id = [...(made.model.getSnapshot().scene?.stubs.keys() ?? [])][0] ?? '';
    made.model.select({ kind: 'node', id });
    expect(made.model.getSnapshot().inspector).toMatchObject({ kind: 'stub' });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a resource that is gone, which stays selected and drawn where it was after a read that no longer holds it', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    const gone = keyOf(address('sprockets', 's1'));
    made.model.select({ kind: 'node', id: gone });
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });

    made.signal({ data: true });
    made.host.calls.neighbourhood
      .at(-1)
      ?.resolve(neighbourhood([CENTRE, node('sprockets', 's2', 1)], [edge(0, 1)]));
    await settle();

    const { selection, inspector } = made.model.getSnapshot();
    expect(selection).toEqual({ kind: 'node', id: gone });
    expect(inspector).toMatchObject({ kind: 'node', node: { state: 'removed' } });
    expect(focusNow(made)).toBeUndefined();
  });

  it("is of the connection of a node a link brought from another connection of the page's plugin: a focus may cross connections", async () => {
    const made = await drawn(
      neighbourhood([CENTRE, farNode('acme', 'east', 'widgets', 'w9', 1)], [keyEdge(0, 1)]),
    );
    const far = made.model.getSnapshot().scene?.nodes.find((held) => held.label === 'w9')?.id ?? '';
    made.model.select({ kind: 'node', id: far });
    expect(focusNow(made)).toMatchObject({
      kind: 'resource',
      route: { connection: 'east' },
      reference: { address: { provider: 'acme', id: 'w9' } },
    });
  });

  it("is none for a node of another plugin: a resource subject names no plugin, and the record would say it is the page's", async () => {
    const made = await drawn(
      neighbourhood([CENTRE, farNode('orbit', 'east', 'balancers', 'lb-1', 1)], [keyEdge(0, 1)]),
    );
    const far =
      made.model.getSnapshot().scene?.nodes.find((held) => held.label === 'lb-1')?.id ?? '';
    made.model.select({ kind: 'node', id: far });
    expect(made.model.getSnapshot().selection).toEqual({ kind: 'node', id: far });
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a request that the route the page is drawn for does not make: the page is on its way to another', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    const snapshot = made.model.getSnapshot();
    expect(focusOf(snapshot, snapshot.request)).toBeDefined();
    expect(focusOf(snapshot, { ...snapshot.request, connection: 'south' })).toBeUndefined();
    expect(focusOf(snapshot, { ...snapshot.request, resource: undefined })).toBeUndefined();
  });

  it('is none while the last read failed and what is drawn is the read before it, and comes back with a read that answers', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    expect(focusNow(made)).toBeDefined();

    made.signal({ data: true });
    made.host.calls.neighbourhood.at(-1)?.reject(new Error('boom'));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({
      kind: 'ready',
      stale: { kind: 'other' },
    });
    expect(made.model.getSnapshot().selection).toBeDefined();
    expect(focusNow(made)).toBeUndefined();

    made.signal({ data: true });
    made.host.calls.neighbourhood
      .at(-1)
      ?.resolve(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    await settle();
    expect(made.model.getSnapshot().graph).toMatchObject({ kind: 'ready', stale: undefined });
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });
  });

  it('is none while the host does not keep the page told, and is there again when it does', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    expect(made.model.getSnapshot().following).toBe(true);
    expect(focusNow(made)).toBeDefined();

    made.bindings.live(false);
    expect(focusNow(made)).toBeUndefined();
    made.bindings.live(true);
    expect(made.model.getSnapshot().following, 'told again').toBe(true);
    expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's1' });
  });

  it('is none for a graph of a fixed time, which stops following what happens after it', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]), {
      params: { ...paramsOf(REQUEST), at: '1699990000000000' },
    });
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    expect(made.model.getSnapshot().selection).toBeDefined();
    expect(made.model.getSnapshot().following).toBe(false);
    expect(focusNow(made)).toBeUndefined();
  });

  it('is none for a resource that only a relationship names, and for one the read could not observe: a name, or what was last known', async () => {
    const unobserved = {
      partial: true,
      unobserved: [{ type: 'gadgets', scope: '' }],
      unobservedTotal: 1,
    };
    const made = await drawn(
      neighbourhood(
        [CENTRE, node('sprockets', 's1', 1, 'live', [], true), node('gadgets', 'g1', 1)],
        [edge(0, 1), edge(0, 2)],
        unobserved,
      ),
    );
    expect(made.model.getSnapshot().following).toBe(true);

    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    expect(made.model.getSnapshot().selection).toBeDefined();
    expect(focusNow(made), 'only named').toBeUndefined();
    made.model.select({ kind: 'node', id: keyOf(address('gadgets', 'g1')) });
    expect(made.model.getSnapshot().scene?.byId.get(keyOf(address('gadgets', 'g1')))).toMatchObject(
      { unobserved: true },
    );
    expect(focusNow(made), 'last known').toBeUndefined();
  });

  describe('on a comparison that ends now', () => {
    const A = '1699990000000000';
    const THEN = neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]);
    const NOW = neighbourhood([CENTRE, node('sprockets', 's2', 1)], [edge(0, 1)]);

    async function compared(now = NOW) {
      const made = await opened({
        params: {
          plugin: PLUGIN,
          connection: 'north',
          resource: idOf(CENTRE),
          at: A,
          compare: 'live',
        },
      });
      made.host.calls.neighbourhood[0]?.resolve(THEN);
      made.host.calls.neighbourhood[1]?.resolve(now);
      made.host.calls.changes
        .filter((call) => call.request.from === A)
        .at(-1)
        ?.resolve(
          changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT)]),
        );
      await settle();
      return made;
    }

    it('is the resource that is there now, and none for one that was there only at the earlier time', async () => {
      const made = await compared();
      expect(made.model.getSnapshot().compare.view.kind).toBe('ready');
      expect(made.model.getSnapshot().following).toBe(true);

      made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's2')) });
      expect(focusNow(made)).toMatchObject({ kind: 'resource', label: 's2' });
      made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
      expect(made.model.getSnapshot().selection).toBeDefined();
      expect(focusNow(made)).toBeUndefined();
    });

    it('is none for one that is in one read only because the other could not observe it: that it is there now is not known', async () => {
      const made = await compared(
        neighbourhood([CENTRE], [], {
          partial: true,
          unobserved: [{ type: 'sprockets', scope: '' }],
          unobservedTotal: 1,
        }),
      );
      made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
      const { view } = made.model.getSnapshot().compare;
      expect(
        view.kind === 'ready' && view.data.unknown.has(keyOf(address('sprockets', 's1'))),
      ).toBe(true);
      expect(made.model.getSnapshot().selection).toBeDefined();
      expect(focusNow(made)).toBeUndefined();
    });
  });

  it('is none in the Query view, which draws results and no neighbourhood', async () => {
    const made = await drawn(neighbourhood([CENTRE, node('sprockets', 's1', 1)], [edge(0, 1)]));
    made.model.select({ kind: 'node', id: keyOf(address('sprockets', 's1')) });
    expect(focusNow(made)).toBeDefined();
    made.model.setView('query');
    expect(focusNow(made)).toBeUndefined();
  });
});
