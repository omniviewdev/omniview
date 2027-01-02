import {
  graphLenses,
  typeVisualKey,
  type GraphLens,
  type VisualStyle,
} from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { createGraphDouble } from '../../testing/graphDouble';
import { paramsOf } from '../route';
import {
  drawn,
  edge,
  fakeConnections,
  fakeKinds,
  fakeMemory,
  fakeRecorded,
  fakeTimers,
  HOST_FACTS,
  info,
  neighbourhood,
  node,
  PLUGIN,
  REQUEST,
  settle,
  world,
} from '../testing';
import { createGraphModel } from './model';
import { createWindowMemory } from './windowMemory';

const centre = node('widgets', 'w1', 0, 'live', [['region', 'checkout']]);
const before = node('sprockets', 's1', -1, 'live', [['region', 'east']]);
const after = node('gears', 'g1', 1, 'live', [['region', 'west']]);
const path = neighbourhood(
  [centre, before, after],
  [edge(1, 0, 'exposes'), edge(0, 2, 'selects'), edge(2, 0, 'uses')],
);

const { traffic, dependencies, placement } = graphLenses;

/** A model whose visual packs are a map the test fills and changes: `changed(key)` is the store telling the model that the pack of a type did. */
function packed(projection?: unknown) {
  const host = createGraphDouble();
  const styles = new Map<string, VisualStyle>();
  const listeners = new Map<string, () => void>();
  const model = createGraphModel(
    {
      history: host.reads,
      kinds: fakeKinds().port,
      connections: fakeConnections().source,
      recorded: fakeRecorded().source,
      graphVisuals: {
        get: (id) => styles.get(id),
        subscribe: (id, listener) => {
          listeners.set(id, listener);
          return () => {
            listeners.delete(id);
          };
        },
      },
      writeRoute: vi.fn(),
      memory: fakeMemory(projection === undefined ? undefined : { projection }),
      window: createWindowMemory(),
      clock: { now: () => 1_700_000_000_000, tick: () => 0 },
      timers: fakeTimers().timers,
    },
    paramsOf(REQUEST),
  );
  host.bindings.drive(model);
  return {
    host,
    model,
    styles,
    changed: (key: string) => {
      listeners.get(key)?.();
    },
  };
}

describe('the structure of a Graph tab', () => {
  it('offers lenses for the centre, not distant relations or a relationship the person hid', async () => {
    const { model, host } = await drawn(
      neighbourhood([centre, before, after], [edge(0, 1, 'uses'), edge(1, 2, 'exposes')]),
    );
    model.setProjection(undefined, false, 'flow');
    expect(model.getSnapshot().graphLensChoices).toContain(dependencies);
    expect(model.getSnapshot().graphLensChoices).not.toContain(traffic);
    model.toggleRelationship('uses');
    expect(model.getSnapshot().graphLensChoices).not.toContain(dependencies);
    model.toggleRelationship('uses');
    expect(model.getSnapshot().graphLensChoices).toContain(dependencies);
    // Turning to a flow asks once more, for the recorded facts its cards say. A lens or a hidden relationship asks for nothing.
    expect(host.calls.neighbourhood.map(({ request }) => request.attributes)).toEqual([
      ['displayName'],
      HOST_FACTS,
    ]);
  });

  it('keeps signed depth, the original selection and both sides of a cycle across drawings', async () => {
    const { model, host } = await drawn(path);
    const id = before.resource.addressKey;
    model.select({ kind: 'node', id });
    const step = () => model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.step;
    expect(step()).toBe(1);
    model.setProjection(undefined, false, 'flow');
    expect(model.getSnapshot().graphLensChoices).toEqual(
      expect.arrayContaining([traffic, dependencies]),
    );
    model.setProjection(traffic, false);
    const network = model.getSnapshot().scene;
    expect(step()).toBe(-1);
    expect(network?.lanes.map(({ tier }) => tier)).toEqual([0, 1, 2]);
    expect(network?.groups.map(({ kind }) => kind)).toEqual(['network', 'network', 'network']);
    expect(network?.boundaries).toMatchObject([
      { kind: 'network', memberIds: [after.resource.addressKey] },
    ]);
    expect(network?.edges.map(({ role }) => role)).toEqual(['flow', 'flow']);
    model.setProjection(traffic, false, 'flow', undefined, 'down');
    expect(model.getSnapshot().scene?.direction).toBe('down');
    model.setProjection(traffic, false);
    expect(model.getSnapshot().scene?.direction).toBe('right');

    model.setProjection(dependencies, false);
    const graph = model.getSnapshot().scene;
    expect(graph?.direction).toBe('down');
    expect(graph?.spine).toContain('reference');
    expect(graph?.edges).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          role: 'flow',
          from: centre.resource.addressKey,
          to: after.resource.addressKey,
        }),
        expect.objectContaining({
          role: 'reference',
          from: after.resource.addressKey,
          to: centre.resource.addressKey,
        }),
      ]),
    );
    model.setProjection(dependencies, false, 'rings');
    expect(step()).toBe(1);
    expect(model.getSnapshot().scene?.spine).toEqual([]);
    expect(model.getSnapshot().selection).toEqual({ kind: 'node', id });
    expect(host.calls.history).toHaveLength(1);
    // Only a change of drawing asks again, for the facts that drawing says: not the lenses, the directions or the selection.
    expect(host.calls.neighbourhood.map(({ request }) => request.attributes)).toEqual([
      ['displayName'],
      HOST_FACTS,
      ['displayName'],
    ]);
  });

  it('requests only the active frame and boundary facts and keeps a read when only their order changes', async () => {
    const { host, model } = packed({ layout: 'flow' });
    const stop = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    const calls = host.calls.neighbourhood;
    calls[0]?.resolve(neighbourhood([centre]));
    await settle();
    model.setProjection(placement, false, 'flow', [{ by: 'kind' }]);
    expect(model.getSnapshot().scene?.groups).toMatchObject([{ label: 'widgets' }]);
    model.setProjection(placement, false, 'flow', []);
    expect(model.getSnapshot().scene?.groups).toEqual([]);
    expect(calls).toHaveLength(1);

    const team = { by: 'fact', name: 'team' } as const;
    const zone = { by: 'fact', name: 'zone' } as const;
    model.setProjection(undefined, false, 'flow', [team, zone]);
    expect(calls[1]?.request.attributes).toEqual(['team', 'zone', ...HOST_FACTS]);
    model.setProjection(undefined, false, 'flow', [zone, team]);
    expect(calls[1]?.cancelled()).toBe(false);
    expect(calls).toHaveLength(2);
    calls[1]?.resolve(neighbourhood([{ ...centre, attributes: { zone: 'east', team: 'gold' } }]));
    await settle();
    expect(
      model.getSnapshot().scene?.groups.find(({ parentId }) => parentId === undefined)?.label,
    ).toBe('east');

    model.setProjection({ ...placement, boundaries: [team] }, false, 'flow', []);
    expect(calls[2]?.request.attributes).toEqual(['team', ...HOST_FACTS]);
    expect(model.getSnapshot().scene?.boundaries).toMatchObject([{ label: 'team=gold' }]);
    model.setProjection(placement, false, 'flow');
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.request.attributes).toEqual(['zone', ...HOST_FACTS]);
    model.setProjection(placement, false, 'rings');
    expect(calls[4]?.request.attributes).toEqual(['displayName']);
    stop();
  });

  it('resolves a saved centre preset against the current pack, including its relation roles and type defaults', async () => {
    const key = typeVisualKey(PLUGIN, 'widgets');
    const preset: GraphLens = {
      ...dependencies,
      id: 'acme.team',
      label: 'Team',
      groupBy: [{ by: 'fact', name: 'team' }],
    };
    const { host, model, styles, changed } = packed({ layout: 'flow', lens: preset.id });
    styles.set(key, {
      id: 1,
      graph: {
        lenses: [preset],
        relations: [{ type: 'passes_to', first: 'source', role: 'flow' }],
        types: [{ target: { provider: PLUGIN, type: 'widgets' }, groupBy: { fact: 'team' } }],
      },
    });
    const stop = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    const calls = host.calls.neighbourhood;
    const edges = [edge(1, 0, 'passes_to')];
    expect(calls[0]?.request.attributes).toEqual(HOST_FACTS);
    calls[0]?.resolve(neighbourhood([centre, before], edges));
    await settle();
    expect(calls[1]?.request.attributes).toEqual(['team', ...HOST_FACTS]);
    calls[1]?.resolve(neighbourhood([{ ...centre, attributes: { team: 'gold' } }, before], edges));
    await settle();
    expect(model.getSnapshot().projection.lens).toBe(preset);
    expect(model.getSnapshot().graphLensChoices).toContain(traffic);
    expect(model.getSnapshot().scene?.groups).toMatchObject([{ label: 'gold' }]);
    // The person's choice of no frames replaces the type's grouping, so its fact is no longer asked for: the read that held it is replaced by one that does not, and the answer that has it is drawn meanwhile.
    model.setProjection(undefined, false, 'flow', []);
    expect(model.getSnapshot().scene?.groups).toEqual([]);
    expect(calls[2]?.request.attributes).toEqual(HOST_FACTS);
    model.setProjection(undefined, false, 'flow');
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.request.attributes).toEqual(['team', ...HOST_FACTS]);
    expect(model.getSnapshot().scene?.groups).toMatchObject([{ label: 'gold' }]);
    // The preset asks for the same fact, so choosing it again asks for nothing.
    model.setProjection(preset, false);
    expect(calls).toHaveLength(4);

    styles.clear();
    changed(key);
    expect(model.getSnapshot().projection.lens).toBeUndefined();
    expect(model.getSnapshot().graphLensChoices).not.toContain(traffic);
    expect(model.getSnapshot().graphLensChoices).toContain(dependencies);
    expect(calls[4]?.request.attributes).toEqual(HOST_FACTS);
    stop();
  });

  it('reads the fact a type groups by only while nothing else decides the frames', async () => {
    const key = typeVisualKey(PLUGIN, 'widgets');
    const { host, model, styles } = packed({ layout: 'flow' });
    styles.set(key, {
      id: 1,
      graph: {
        types: [{ target: { provider: PLUGIN, type: 'widgets' }, groupBy: { fact: 'owner' } }],
      },
    });
    const stop = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    const calls = host.calls.neighbourhood;
    calls[0]?.resolve(neighbourhood([centre, before], [edge(1, 0, 'uses')]));
    await settle();
    expect(calls[1]?.request.attributes).toEqual(['owner', ...HOST_FACTS]);

    // The person's frames, even none, and a lens's own are the frames drawn: the fact of the type would be read for nothing.
    model.setProjection(undefined, false, 'flow', [{ by: 'kind' }]);
    expect(calls[1]?.cancelled()).toBe(true);
    expect(calls[2]?.request.attributes).toEqual(HOST_FACTS);
    model.setProjection(undefined, false, 'flow');
    expect(calls[3]?.request.attributes).toEqual(['owner', ...HOST_FACTS]);
    model.setProjection(dependencies, false);
    expect(calls[3]?.cancelled()).toBe(true);
    expect(calls[4]?.request.attributes).toEqual(HOST_FACTS);
    expect(calls).toHaveLength(5);
    stop();
  });

  it('keeps a saved preset that waits for its centre through a change of layout, and takes it when a read offers it', async () => {
    const key = typeVisualKey(PLUGIN, 'widgets');
    const preset: GraphLens = {
      ...dependencies,
      id: 'acme.team',
      label: 'Team',
      groupBy: [{ by: 'fact', name: 'team' }],
    };
    const { host, model, styles, changed } = packed({ layout: 'rings', lens: preset.id });
    const stop = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    host.calls.neighbourhood[0]?.resolve(neighbourhood([centre, before], [edge(1, 0, 'uses')]));
    await settle();
    expect(model.getSnapshot().projection.lens).toBeUndefined();

    // The page says the lens it draws with, which is none while the preset waits. Turning to a flow and back is no choice of another lens.
    model.setProjection(undefined, false, 'flow');
    model.setProjection(undefined, false, 'rings');
    model.setProjection(undefined, false, 'flow');
    expect(model.getSnapshot().projection.lens).toBeUndefined();

    styles.set(key, { id: 1, graph: { lenses: [preset] } });
    changed(key);
    expect(model.getSnapshot().projection.lens).toBe(preset);
    stop();
  });

  it('restores independent explorer and result choices only in their own tab, without querying for a result lens', async () => {
    const first = await drawn(path);
    first.model.setProjection(traffic, false, 'rings', [{ by: 'plugin' }], 'down');
    first.model.setQueryProjection({
      layout: 'flow',
      lens: placement,
      groupBy: [],
      direction: 'right',
      display: 'list',
    });
    expect(first.host.calls.neighbourhood).toHaveLength(1);
    expect(first.host.calls.statement).toHaveLength(0);
    expect(first.routes).toEqual([]);

    const restored = await drawn(path, { memory: first.memory.read() });
    const { projection, queryProjection } = restored.model.getSnapshot();
    expect(projection.lens).toBe(traffic);
    expect(queryProjection.lens).toBe(placement);
    expect(queryProjection).toMatchObject({
      layout: 'flow',
      display: 'list',
      direction: 'right',
      groupBy: [],
    });
    expect(restored.model.getSnapshot().scene?.groups).toEqual([]);
    restored.model.setProjection(
      projection.lens,
      false,
      'flow',
      projection.groupBy,
      projection.direction,
    );
    expect(restored.model.getSnapshot().scene).toMatchObject({
      direction: 'down',
      groups: [{ label: centre.resource.pluginID }],
    });
    // Drawing the restored choice as a flow asks once, for the facts of its cards; the result's choice asks for nothing.
    expect(restored.host.calls.neighbourhood.map(({ request }) => request.attributes)).toEqual([
      ['displayName'],
      HOST_FACTS,
    ]);
    const other = world({ window: first.window }).model.getSnapshot();
    expect(other.projection.layout).toBe('rings');
    expect(other.queryProjection.layout).toBe('rings');
  });
});
