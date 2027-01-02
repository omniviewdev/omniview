import { describe, expect, it } from 'vitest';
import {
  address,
  changePage,
  edge,
  incarnate,
  keyEdge,
  keyOf,
  neighbourhood,
  node,
  nodeChange,
  resource,
  stubNode,
} from '../testing';
import { COMPARE } from '../words';
import { changeRowsOf, compareOf, gapsIn, type CompareRead } from './compare';

// The picture of a neighbourhood at two times, and the changes between them: what is marked as added, removed or changed, what is left unmarked because it cannot be told, and the list the changes make.

const key = (type: string, id: string): string => keyOf(address(type, id));
const read = (
  a: CompareRead['a'],
  b: CompareRead['b'],
  changes: CompareRead['changes'] = [],
  changesCut = false,
): CompareRead => ({ a, b, changes, changesCut });
const ENDS = { a: '100', b: '200' };

describe('the marks of a comparison', () => {
  const A = neighbourhood(
    [node('widgets', 'w1', 0), node('sprockets', 's1', 1), node('sprockets', 's3', 1)],
    [edge(0, 1), edge(0, 2)],
  );
  const B = neighbourhood(
    [node('widgets', 'w1', 0), node('sprockets', 's2', 1), node('sprockets', 's3', 1)],
    [edge(0, 1), edge(0, 2)],
  );

  it('marks what only the later time has as added, what only the earlier had as removed, and what is at both with a change between them as changed', () => {
    const data = compareOf(
      read(A, B, [changePage([nodeChange('modified', '150', 'sprockets', 's3')])]),
      ENDS,
    );

    expect(Object.fromEntries(data.marks.nodes)).toEqual({
      [key('sprockets', 's2')]: 'added',
      [key('sprockets', 's1')]: 'removed',
      [key('sprockets', 's3')]: 'changed',
    });
    expect(data.counts).toEqual({ added: 1, removed: 1, changed: 1, replaced: 0, unknown: 0 });
    expect(data.read.nodes.map((held) => held.resource.reference.address.id)).toEqual([
      'w1',
      's2',
      's3',
      's1',
    ]);
    expect(data.read.edges).toHaveLength(3);
    expect([...data.marks.edges.values()].sort()).toEqual(['added', 'removed']);
  });

  it('marks nothing for what is the same at both times and has no change between them', () => {
    const data = compareOf(read(A, A), ENDS);

    expect(data.marks.nodes.size).toBe(0);
    expect(data.marks.edges.size).toBe(0);
  });

  it('does not call a resource added or removed when what it is was not observed at the other time: that it was not there is unknown', () => {
    const unobserved = {
      partial: true,
      unobserved: [{ type: 'sprockets', scope: '' }],
      unobservedTotal: 1,
    };
    const data = compareOf(
      read(neighbourhood([node('widgets', 'w1', 0)], [], unobserved), B),
      ENDS,
    );

    expect(data.marks.nodes.get(key('sprockets', 's2'))).toBeUndefined();
    expect(data.unknown.has(key('sprockets', 's2'))).toBe(true);
    expect(data.counts.unknown).toBe(2);
    expect(data.marks.edges.size).toBe(0);
  });

  it('does not call anything added when the earlier time is before the history starts: nothing is known of a time before it', () => {
    const data = compareOf(read(neighbourhood([], [], { beforeHistoryStart: true }), B), ENDS);

    expect(data.marks.nodes.size).toBe(0);
    expect(data.marks.edges.size).toBe(0);
    expect(data.counts).toEqual({ added: 0, removed: 0, changed: 0, replaced: 0, unknown: 3 });
    expect(data.beforeStart).toEqual({ a: true, b: false });
  });

  it('counts a resource as there when the read of that time holds it, whatever state it has now: one removed since is still added or removed by what the two reads held', () => {
    const before = neighbourhood(
      [node('widgets', 'w1', 0), node('sprockets', 's1', 1, 'removed')],
      [edge(0, 1)],
    );
    const after = neighbourhood(
      [
        node('widgets', 'w1', 0),
        node('sprockets', 's1', 1, 'removed'),
        node('sprockets', 's2', 1, 'removed'),
      ],
      [edge(0, 1), edge(0, 2)],
    );
    const data = compareOf(read(before, after), ENDS);

    expect(Object.fromEntries(data.marks.nodes)).toEqual({ [key('sprockets', 's2')]: 'added' });
  });

  it('marks nothing of a resource that one read holds only because a relationship names it: the history has no state of it then, so that it was not there is unknown', () => {
    const named = neighbourhood(
      [node('widgets', 'w1', 0), node('sprockets', 's2', 1, 'live', [], true)],
      [edge(0, 1)],
    );
    const recorded = neighbourhood(
      [node('widgets', 'w1', 0), node('sprockets', 's2', 1)],
      [edge(0, 1)],
    );

    for (const data of [
      compareOf(read(named, recorded), ENDS),
      compareOf(read(recorded, named), ENDS),
      compareOf(read(named, named), ENDS),
    ]) {
      expect(data.marks.nodes.get(key('sprockets', 's2'))).toBeUndefined();
      expect(data.unknown.has(key('sprockets', 's2'))).toBe(true);
      expect(data.counts).toEqual({ added: 0, removed: 0, changed: 0, replaced: 0, unknown: 1 });
      expect(data.marks.edges.size).toBe(0);
    }

    const drawn = compareOf(read(recorded, named), ENDS).read.nodes.find(
      (held) => held.resource.reference.address.id === 's2',
    );
    expect(drawn?.unresolved, 'the union draws the read that holds a state of it').toBe(false);
    expect(
      compareOf(read(named, recorded), ENDS).read.nodes.find(
        (held) => held.resource.reference.address.id === 's2',
      )?.unresolved,
    ).toBe(false);
  });

  it('says a change was found after a gap, and what bound cut each neighbourhood', () => {
    const data = compareOf(
      read(
        neighbourhood([node('widgets', 'w1', 0)], [], {}, ['depth']),
        B,
        [changePage([nodeChange('modified', '150', 'widgets', 'w1', '120')])],
        true,
      ),
      ENDS,
    );

    expect(data.undated).toBe(true);
    expect(data.changesCut).toBe(true);
    expect(data.truncation).toEqual({ a: ['depth'], b: [] });
  });
});

describe('a resource whose name holds another object at the later time', () => {
  /** The neighbourhood of the widget as a read gives it: the widget names the object that holds its name, or none. */
  const around = (incarnation: string | undefined) => {
    const widget = node('widgets', 'w1', 0);
    return neighbourhood(
      [
        incarnation === undefined ? widget : incarnate(widget, incarnation),
        node('sprockets', 's1', 1),
        node('sprockets', 's3', 1),
      ],
      [edge(0, 1), edge(0, 2)],
    );
  };

  it('is marked as replaced, with the mark of a change even when the changes say nothing of it, and counted by itself and not as changed', () => {
    const data = compareOf(read(around('old'), around('new')), ENDS);

    expect([...data.replaced]).toEqual([key('widgets', 'w1')]);
    expect(Object.fromEntries(data.marks.nodes)).toEqual({ [key('widgets', 'w1')]: 'changed' });
    expect(data.counts).toEqual({ added: 0, removed: 0, changed: 0, replaced: 1, unknown: 0 });
  });

  it('is counted as replaced and not as changed when the changes say it was modified too, and what else changed is counted as it was', () => {
    const later = neighbourhood(
      [
        incarnate(node('widgets', 'w1', 0), 'new'),
        node('sprockets', 's2', 1),
        node('sprockets', 's3', 1),
      ],
      [edge(0, 1), edge(0, 2)],
    );
    const data = compareOf(
      read(around('old'), later, [
        changePage([
          nodeChange('modified', '150', 'widgets', 'w1'),
          nodeChange('modified', '160', 'sprockets', 's3'),
        ]),
      ]),
      ENDS,
    );

    expect([...data.replaced]).toEqual([key('widgets', 'w1')]);
    expect(data.marks.nodes.get(key('widgets', 'w1'))).toBe('changed');
    expect(data.marks.nodes.get(key('sprockets', 's3'))).toBe('changed');
    expect(data.counts).toEqual({ added: 1, removed: 1, changed: 1, replaced: 1, unknown: 0 });
  });

  it('is not replaced while the same object holds the name at both times: it is changed only when the changes say so', () => {
    expect(compareOf(read(around('same'), around('same')), ENDS).marks.nodes.size).toBe(0);

    const data = compareOf(
      read(around('same'), around('same'), [
        changePage([nodeChange('modified', '150', 'widgets', 'w1')]),
      ]),
      ENDS,
    );
    expect(data.replaced.size).toBe(0);
    expect(data.counts).toEqual({ added: 0, removed: 0, changed: 1, replaced: 0, unknown: 0 });
  });

  it('is not called replaced when a read names no incarnation for it: nothing says the object is another', () => {
    for (const data of [
      compareOf(read(around(undefined), around('new')), ENDS),
      compareOf(read(around('old'), around(undefined)), ENDS),
      compareOf(read(around(undefined), around(undefined)), ENDS),
    ]) {
      expect(data.replaced.size).toBe(0);
      expect(data.marks.nodes.size).toBe(0);
    }
  });
});

describe('the list of changes', () => {
  const names = (type: string): string => type;
  const rows = (
    changes: CompareRead['changes'],
    gaps: ReadonlyArray<{ readonly from: string; readonly to: string }> = [],
    nodes: CompareRead['a']['nodes'] = [],
  ) => changeRowsOf({ changes, gaps, nodes, kindName: names, relationshipName: (type) => type });

  it('calls a resource what the picture calls it', () => {
    const { rows: list } = rows(
      [changePage([nodeChange('added', '150', 'sprockets', 's2')], [])],
      [],
      [
        {
          resource: resource('sprockets', 's2'),
          depth: 1,
          state: 'live',
          unresolved: false,
          attributes: { displayName: 'gear' },
        },
      ],
    );
    expect(list).toMatchObject([{ subject: { name: 'gear' } }]);
  });

  it('lists them newest first with the stretches in which nothing was observed in line, and says what each stands for in the picture', () => {
    const joined = {
      kind: 'added',
      at: '180',
      atGap: '',
      source: resource('widgets', 'w1'),
      target: resource('sprockets', 's2'),
      type: 'owns',
      label: '',
    } as const;
    const { rows: list, targets } = rows(
      [
        changePage(
          [
            nodeChange('added', '150', 'sprockets', 's2'),
            nodeChange('modified', '190', 'widgets', 'w1'),
          ],
          [joined],
        ),
      ],
      [{ from: '120', to: '140' }],
    );

    expect(
      list.map((row) => (row.kind === 'change' ? `${row.change}:${row.subject.name}` : row.kind)),
    ).toEqual(['updated:w1', 'relationship:w1 → s2', 'created:s2', 'gap']);
    expect(targets.get('n:added:150:' + key('sprockets', 's2'))).toEqual({
      kind: 'node',
      id: key('sprockets', 's2'),
    });
    const edgeRow = list.find((row) => row.kind === 'change' && row.change === 'relationship');
    expect(edgeRow?.kind === 'change' ? targets.get(edgeRow.id) : undefined).toMatchObject({
      kind: 'edge',
      type: 'owns',
    });
    expect(edgeRow).toMatchObject({ chips: [{ text: COMPARE.chipJoined, tone: 'added' }] });
  });

  it('dates a change that was found after a gap by the moments it must have happened between, and keeps two changes of the same thing apart', () => {
    const { rows: list } = rows([
      changePage([
        nodeChange('modified', '150', 'widgets', 'w1', '120'),
        nodeChange('modified', '150', 'widgets', 'w1', '120'),
      ]),
    ]);

    expect(list).toHaveLength(2);
    expect(new Set(list.map((row) => row.id)).size).toBe(2);
    expect(list[0]).toMatchObject({ between: { from: '120', to: '150' } });
  });
});

describe('links that a read leaves out', () => {
  it('are incomplete when the index of keys is not, and when a read of a past time left out what only the live index knows', () => {
    const quiet = neighbourhood([node('widgets', 'w1', 0)]);
    const indexing = {
      ...quiet,
      coverage: {
        ...quiet.coverage,
        indexing: [
          { plugin: 'orbit', connection: 'east', type: 'balancers', state: 'cold' as const },
        ],
      },
    };
    const left = {
      ...quiet,
      coverage: {
        ...quiet.coverage,
        left: [{ plugin: 'orbit', connection: 'east', type: 'balancers' }],
      },
    };

    expect(compareOf(read(quiet, quiet), ENDS).linksIncomplete).toBe(false);
    expect(compareOf(read(quiet, indexing), ENDS).linksIncomplete).toBe(true);
    expect(compareOf(read(left, quiet), ENDS).linksIncomplete).toBe(true);
  });
});

describe('a resource the caller may not read', () => {
  /** The widget, and a stub of another plugin reached by each of the rules given. */
  const holding = (...rules: string[]) =>
    neighbourhood(
      [node('widgets', 'w1', 0), ...rules.map(() => stubNode('other', 'gizmos', 1))],
      rules.map((rule, index) => keyEdge(0, index + 1, 'strong', 'network.address', rule)),
    );
  const stubs = (data: ReturnType<typeof compareOf>) =>
    data.read.nodes.filter((held) => held.stub !== undefined);

  it('is one node when it is at both times, with one line that is not marked: the same link is the same stub, whatever place it has in either read', () => {
    const later = neighbourhood(
      [node('widgets', 'w1', 0), node('sprockets', 's9', 1), stubNode('other', 'gizmos', 1)],
      [edge(0, 1), keyEdge(0, 2, 'strong', 'network.address', 'shared')],
    );
    const data = compareOf(read(holding('shared'), later), ENDS);

    expect(stubs(data)).toHaveLength(1);
    expect([...data.marks.edges.entries()]).toEqual([[expect.any(String), 'added']]);
    expect(data.read.edges.filter((line) => line.origin === 'keys')).toHaveLength(1);
  });

  it('marks a link to it that was added or removed as any relationship is, and no resource: it is neither counted nor marked itself', () => {
    const data = compareOf(read(holding('gone', 'kept'), holding('kept', 'new')), ENDS);

    expect(stubs(data)).toHaveLength(3);
    expect(data.marks.nodes.size).toBe(0);
    expect(data.counts).toEqual({ added: 0, removed: 0, changed: 0, replaced: 0, unknown: 0 });
    expect([...data.marks.edges.values()].sort()).toEqual(['added', 'removed']);
  });

  it('is marked by nothing when it is the same at both times', () => {
    const data = compareOf(read(holding('shared'), holding('shared')), ENDS);

    expect(stubs(data)).toHaveLength(1);
    expect(data.marks.edges.size).toBe(0);
  });
});

describe('the stretches of the window in which nothing was observed', () => {
  const bands = [
    { kind: 'observed', span: { from: '0', to: '100' } },
    { kind: 'not-observed', span: { from: '100', to: '300' } },
    { kind: 'not-observed', span: { from: '500', to: '900' } },
  ] as const;

  it('are cut to the window, and the ones outside it are left out', () => {
    expect(gapsIn(bands, { from: '150', to: '600' })).toEqual([
      { from: '150', to: '300' },
      { from: '500', to: '600' },
    ]);
    expect(gapsIn(bands, { from: '1000', to: '2000' })).toEqual([]);
  });

  it('are not known while what was observed is not, which is not the same as there being none', () => {
    expect(gapsIn(undefined, { from: '0', to: '10' })).toBeUndefined();
  });
});
