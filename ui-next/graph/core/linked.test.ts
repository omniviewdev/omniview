import { describe, expect, it } from 'vitest';
import type { GraphHistoryEdge, GraphHistoryNode } from '@omniviewdev/runtime/models';
import { edge, neighbourhood, node, resource } from '../testing';
import { linkedConnectionsOf } from './linked';

// What a page that shows links follows besides its own connection: the connections that the links of what it has read reach.

const CENTRE = { pluginID: 'acme', connectionID: 'north' };

/** A resource of a connection of a plugin, `depth` steps from the centre. */
const at = (plugin: string, key: string, depth = 1): GraphHistoryNode => {
  const id = `${plugin}-${key}-${String(depth)}`;
  return { ...node('gadgets', id, depth), resource: { ...resource('gadgets', id), pluginID: plugin, route: { connection: key } } };
};

/** A resource that the caller may not read, as the hub answers it: the plugin and the type, and no connection. */
const stub = (depth = 1): GraphHistoryNode => ({
  resource: { pluginID: 'globex', route: { connection: '' }, addressKey: '' } as unknown as GraphHistoryNode['resource'],
  depth,
  state: 'live',
  unresolved: false,
  stub: { plugin: 'globex', type: 'gadgets' },
});

const keyed = (source: number, target: number): GraphHistoryEdge => ({ ...edge(source, target, 'uses'), origin: 'keys' });

const reached = (nodes: readonly GraphHistoryNode[], edges: readonly GraphHistoryEdge[]) => linkedConnectionsOf(neighbourhood(nodes, edges), CENTRE);

describe('the connections that the links of an answer reach', () => {
  it('are the connections of the ends of its edges of keys, other than the connection the page follows', () => {
    expect(reached([node('widgets', 'w1', 0), at('globex', 'east'), at('initech', 'south')], [keyed(0, 1), keyed(0, 2)])).toEqual([
      { pluginID: 'globex', connectionID: 'east' },
      { pluginID: 'initech', connectionID: 'south' },
    ]);
  });

  it('are none for an edge that a resource declared, or one that a walk of the live connection made: a link is what keys made', () => {
    const nodes = [node('widgets', 'w1', 0), at('globex', 'east'), at('globex', 'west')];
    expect(reached(nodes, [edge(0, 1), { ...edge(0, 2), origin: 'stored' }, { ...edge(0, 2), origin: 'live' }])).toEqual([]);
  });

  it('are none in the connection the page follows, though another connection of the same plugin is one', () => {
    expect(reached([node('widgets', 'w1', 0), node('sprockets', 's1', 1), at('acme', 'south')], [keyed(0, 1), keyed(0, 2)])).toEqual([{ pluginID: 'acme', connectionID: 'south' }]);
  });

  it('are the ends of an edge between two resources that are not the centre, as well as the ones of the centre\'s own', () => {
    expect(reached([node('widgets', 'w1', 0), node('sprockets', 's1', 1), at('globex', 'east', 2)], [keyed(1, 2)])).toEqual([{ pluginID: 'globex', connectionID: 'east' }]);
  });

  it('are each listed once, the nearest first and by name after that, whatever the order of the answer', () => {
    const nodes = [node('widgets', 'w1', 0), at('initech', 'south', 3), at('globex', 'west', 1), at('globex', 'east', 1), at('initech', 'south', 1), at('globex', 'east', 2), at('aws', 'prod', -2)];
    const edges = [keyed(0, 1), keyed(0, 2), keyed(0, 3), keyed(0, 4), keyed(0, 5), keyed(0, 6)];

    expect(reached(nodes, edges)).toEqual([
      { pluginID: 'globex', connectionID: 'east' },
      { pluginID: 'globex', connectionID: 'west' },
      { pluginID: 'initech', connectionID: 'south' },
      { pluginID: 'aws', connectionID: 'prod' },
    ]);
    expect(reached(nodes, [...edges].reverse()), 'the same whatever the order the answer lists its edges in').toEqual(reached(nodes, edges));
  });

  it('are none for a stub, which stands for a resource that the caller may not read and names no connection', () => {
    expect(reached([node('widgets', 'w1', 0), stub(), at('globex', 'east')], [keyed(0, 1), keyed(0, 2)])).toEqual([{ pluginID: 'globex', connectionID: 'east' }]);
  });

  it('are none for a node that names no plugin or no connection, or that an edge names and the answer does not hold', () => {
    const nameless = { ...at('globex', ''), resource: { ...at('globex', '').resource, route: { connection: '' } } };
    const unowned = { ...at('', 'east'), resource: { ...at('', 'east').resource, pluginID: '' } };
    expect(reached([node('widgets', 'w1', 0), nameless, unowned], [keyed(0, 1), keyed(0, 2), keyed(0, 7), keyed(-1, 0)])).toEqual([]);
  });

  it('are the same connections for the same answer: what the page says again is the set it said', () => {
    const nodes = [node('widgets', 'w1', 0), at('globex', 'east'), at('initech', 'south')];
    expect(reached(nodes, [keyed(0, 2), keyed(0, 1)])).toEqual(reached(nodes, [keyed(0, 1), keyed(0, 2)]));
  });
});
