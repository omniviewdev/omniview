import { graphLenses, typeVisualKey, type GraphLens, type VisualStyle } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { createGraphDouble } from '../../testing/graphDouble';
import { paramsOf } from '../route';
import { drawn, edge, fakeConnections, fakeKinds, fakeMemory, fakeRecorded, fakeTimers, info, neighbourhood, node, PLUGIN, REQUEST, settle, world } from '../testing';
import { createGraphModel } from './model';
import { createWindowMemory } from './windowMemory';

const centre = node('widgets', 'w1', 0, 'live', [['region', 'checkout']]);
const before = node('sprockets', 's1', -1, 'live', [['region', 'east']]);
const after = node('gears', 'g1', 1, 'live', [['region', 'west']]);
const path = neighbourhood([centre, before, after], [edge(1, 0, 'exposes'), edge(0, 2, 'selects'), edge(2, 0, 'uses')]);

const { traffic, dependencies, placement } = graphLenses;

describe('the structure of a Graph tab', () => {
  it('offers lenses for the centre, not distant relations or a relationship the person hid', async () => {
    const { model, host } = await drawn(neighbourhood([centre, before, after], [edge(0, 1, 'uses'), edge(1, 2, 'exposes')]));
    model.setProjection(undefined, false, 'flow');
    expect(model.getSnapshot().graphLensChoices).toContain(dependencies);
    expect(model.getSnapshot().graphLensChoices).not.toContain(traffic);
    model.toggleRelationship('uses');
    expect(model.getSnapshot().graphLensChoices).not.toContain(dependencies);
    model.toggleRelationship('uses');
    expect(model.getSnapshot().graphLensChoices).toContain(dependencies);
    expect(host.calls.neighbourhood).toHaveLength(1);
  });

  it('keeps signed depth, the original selection and both sides of a cycle across drawings', async () => {
    const { model, host } = await drawn(path);
    const id = before.resource.addressKey;
    model.select({ kind: 'node', id });
    const step = () => model.getSnapshot().scene?.nodes.find((item) => item.id === id)?.step;
    expect(step()).toBe(1);
    model.setProjection(undefined, false, 'flow');
    expect(model.getSnapshot().graphLensChoices).toEqual(expect.arrayContaining([traffic, dependencies]));
    model.setProjection(traffic, false);
    const network = model.getSnapshot().scene;
    expect(step()).toBe(-1);
    expect(network?.lanes.map(({ tier }) => tier)).toEqual([0, 1, 2]);
    expect(network?.groups.map(({ kind }) => kind)).toEqual(['network', 'network', 'network']);
    expect(network?.boundaries).toMatchObject([{ kind: 'network', memberIds: [after.resource.addressKey] }]);
    expect(network?.edges.map(({ role }) => role)).toEqual(['flow', 'flow']);
    model.setProjection(traffic, false, 'flow', undefined, 'down');
    expect(model.getSnapshot().scene?.direction).toBe('down');
    model.setProjection(traffic, false);
    expect(model.getSnapshot().scene?.direction).toBe('right');

    model.setProjection(dependencies, false);
    const graph = model.getSnapshot().scene;
    expect(graph?.direction).toBe('down');
    expect(graph?.spine).toContain('reference');
    expect(graph?.edges).toEqual(expect.arrayContaining([
      expect.objectContaining({ role: 'flow', from: centre.resource.addressKey, to: after.resource.addressKey }),
      expect.objectContaining({ role: 'reference', from: after.resource.addressKey, to: centre.resource.addressKey }),
    ]));
    model.setProjection(dependencies, false, 'rings');
    expect(step()).toBe(1);
    expect(model.getSnapshot().scene?.spine).toEqual([]);
    expect(model.getSnapshot().selection).toEqual({ kind: 'node', id });
    expect(host.calls.history).toHaveLength(1);
    expect(host.calls.neighbourhood).toHaveLength(1);
  });

  it('requests only the active frame and boundary facts and keeps a read when only their order changes', async () => {
    const { model, host } = await drawn(neighbourhood([centre]));
    const calls = host.calls.neighbourhood;
    model.setProjection(placement, false, 'flow', [{ by: 'kind' }]);
    expect(model.getSnapshot().scene?.groups).toMatchObject([{ label: 'widgets' }]);
    model.setProjection(placement, false, 'flow', []);
    expect(model.getSnapshot().scene?.groups).toEqual([]);
    expect(calls).toHaveLength(1);

    const team = { by: 'fact', name: 'team' } as const;
    const zone = { by: 'fact', name: 'zone' } as const;
    model.setProjection(undefined, false, 'flow', [team, zone]);
    expect(calls[1]?.request.attributes).toEqual(['team', 'zone']);
    model.setProjection(undefined, false, 'flow', [zone, team]);
    expect(calls[1]?.cancelled()).toBe(false);
    expect(calls).toHaveLength(2);
    calls[1]?.resolve(neighbourhood([{ ...centre, attributes: { zone: 'east', team: 'gold' } }]));
    await settle();
    expect(model.getSnapshot().scene?.groups.find(({ parentId }) => parentId === undefined)?.label).toBe('east');

    model.setProjection({ ...placement, boundaries: [team] }, false, 'flow', []);
    expect(calls[2]?.request.attributes).toEqual(['team']);
    expect(model.getSnapshot().scene?.boundaries).toMatchObject([{ label: 'team=gold' }]);
    model.setProjection(placement, false, 'flow');
    expect(calls[2]?.cancelled()).toBe(true);
    expect(calls[3]?.request.attributes).toEqual(['zone']);
    model.setProjection(placement, false, 'rings');
    expect(calls[4]?.request).not.toHaveProperty('attributes');
  });

  it('resolves a saved centre preset against the current pack, including its relation roles and type defaults', async () => {
    const host = createGraphDouble();
    const key = typeVisualKey(PLUGIN, 'widgets');
    const preset: GraphLens = { ...dependencies, id: 'acme.team', label: 'Team', groupBy: [{ by: 'fact', name: 'team' }] };
    const styles = new Map<string, VisualStyle>([[key, { id: 1, graph: {
      lenses: [preset],
      relations: [{ type: 'passes_to', first: 'source', role: 'flow' }],
      types: [{ target: { provider: PLUGIN, type: 'widgets' }, groupBy: { fact: 'team' } }],
    } }]]);
    const listeners = new Map<string, () => void>();
    const model = createGraphModel({
      history: host.reads, kinds: fakeKinds().port, connections: fakeConnections().source, recorded: fakeRecorded().source,
      graphVisuals: {
        get: (id) => styles.get(id),
        subscribe: (id, listener) => {
          listeners.set(id, listener);
          return () => {
            listeners.delete(id);
          };
        },
      },
      writeRoute: vi.fn(), memory: fakeMemory({ projection: { layout: 'flow', lens: preset.id } }), window: createWindowMemory(),
      clock: { now: () => 1_700_000_000_000, tick: () => 0 }, timers: fakeTimers().timers,
    }, paramsOf(REQUEST));
    const stop = model.attach();
    host.calls.info[0]?.resolve(info());
    await settle();
    const calls = host.calls.neighbourhood;
    const edges = [edge(1, 0, 'passes_to')];
    expect(calls[0]?.request).not.toHaveProperty('attributes');
    calls[0]?.resolve(neighbourhood([centre, before], edges));
    await settle();
    expect(calls[1]?.request.attributes).toEqual(['team']);
    calls[1]?.resolve(neighbourhood([{ ...centre, attributes: { team: 'gold' } }, before], edges));
    await settle();
    expect(model.getSnapshot().projection.lens).toBe(preset);
    expect(model.getSnapshot().graphLensChoices).toContain(traffic);
    expect(model.getSnapshot().scene?.groups).toMatchObject([{ label: 'gold' }]);
    model.setProjection(undefined, false, 'flow', []);
    expect(model.getSnapshot().scene?.groups).toEqual([]);
    model.setProjection(undefined, false, 'flow');
    expect(model.getSnapshot().scene?.groups).toMatchObject([{ label: 'gold' }]);
    model.setProjection(preset, false);
    expect(calls).toHaveLength(2);

    styles.clear();
    listeners.get(key)?.();
    expect(model.getSnapshot().projection.lens).toBeUndefined();
    expect(model.getSnapshot().graphLensChoices).not.toContain(traffic);
    expect(model.getSnapshot().graphLensChoices).toContain(dependencies);
    expect(calls[2]?.request).not.toHaveProperty('attributes');
    stop();
  });

  it('restores independent explorer and result choices only in their own tab, without querying for a result lens', async () => {
    const first = await drawn(path);
    first.model.setProjection(traffic, false, 'rings', [{ by: 'plugin' }], 'down');
    first.model.setQueryProjection({ layout: 'flow', lens: placement, groupBy: [], direction: 'right', display: 'list' });
    expect(first.host.calls.neighbourhood).toHaveLength(1);
    expect(first.host.calls.statement).toHaveLength(0);
    expect(first.routes).toEqual([]);

    const restored = await drawn(path, { memory: first.memory.read() });
    const { projection, queryProjection } = restored.model.getSnapshot();
    expect(projection.lens).toBe(traffic);
    expect(queryProjection.lens).toBe(placement);
    expect(queryProjection).toMatchObject({ layout: 'flow', display: 'list', direction: 'right', groupBy: [] });
    expect(restored.model.getSnapshot().scene?.groups).toEqual([]);
    restored.model.setProjection(projection.lens, false, 'flow', projection.groupBy, projection.direction);
    expect(restored.model.getSnapshot().scene).toMatchObject({ direction: 'down', groups: [{ label: centre.resource.pluginID }] });
    expect(restored.host.calls.neighbourhood).toHaveLength(1);
    const other = world({ window: first.window }).model.getSnapshot();
    expect(other.projection.layout).toBe('rings');
    expect(other.queryProjection.layout).toBe('rings');
  });
});
