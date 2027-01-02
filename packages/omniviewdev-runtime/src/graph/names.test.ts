import { describe, expect, it } from 'vitest';
import { calledOf, recordedName } from './names';
import type { ReadResource } from './read';
import { sceneOf, type NamedResource, type SceneOptions } from './scene';

const resource = (id: string, scope: string[] = []): NamedResource<ReadResource> => ({
  pluginID: 'acme',
  route: { connection: 'north' },
  reference: {
    address: {
      provider: 'acme',
      authority: 'a',
      type: 'records',
      scope: scope.map((value) => ({ dimension: 'region', value })),
      id,
    },
  },
  addressKey: id,
});

describe('what a person calls a resource', () => {
  it('is the declared name, with the id beside it, and the id alone where there is none', () => {
    expect(
      calledOf({ resource: resource('Z1/api./A'), attributes: { displayName: 'api' } }),
    ).toEqual({ name: 'api', id: 'Z1/api./A' });
    expect(calledOf({ resource: resource('r1'), attributes: { displayName: 'r1' } })).toEqual({
      name: 'r1',
      id: undefined,
    });
    for (const displayName of [
      undefined,
      null,
      7,
      '',
      ' \u200b\n',
      '\u3164',
      '\u2800\u115f \ufe0f\u034f',
    ]) {
      expect(calledOf({ resource: resource('r1'), attributes: { displayName } })).toEqual({
        name: 'r1',
        id: undefined,
      });
    }
  });

  it('is one line of plain text, cut in its middle', () => {
    expect(recordedName({ displayName: '\u001b[31m a\n\u202eb\t ' })).toBe('a b');
    expect(recordedName({ displayName: 'a\u3164\u2800b\ufe0f' })).toBe('ab');
    const long = recordedName({ displayName: `${'a'.repeat(200)}\u{1f600}` });
    expect([...(long ?? '')]).toHaveLength(128);
    expect(long).toMatch(/^a+…a+\u{1f600}$/u);
  });

  it('is the label of a card in rings and in a flow, and the id is beside it, never in its second line, so that two of one name are told apart', () => {
    const read = {
      nodes: ['e-1', 'e-2'].map((id, depth) => ({
        resource: resource(id, ['east']),
        depth,
        state: 'live' as const,
        unresolved: false,
        attributes: { displayName: 'web' },
      })),
      edges: [{ source: 0, target: 1, type: 'uses', label: '', from: '1', to: '' }],
      coverage: { unobserved: [] },
      truncation: { truncated: false, causes: [] },
    };
    const options: SceneOptions = {
      hiddenKinds: new Set(),
      hiddenRelationships: new Set(),
      showRemoved: true,
      kindName: (type) => type,
      words: { relationship: (type) => type, stateLabel: () => '' },
    };
    for (const layout of ['rings', 'flow'] as const) {
      expect(
        sceneOf(read, { ...options, layout }).nodes.map(({ label, sublabel, identifier }) => [
          label,
          sublabel,
          identifier,
        ]),
      ).toEqual([
        ['web', 'east', 'e-1'],
        ['web', 'east', 'e-2'],
      ]);
    }
  });
});
