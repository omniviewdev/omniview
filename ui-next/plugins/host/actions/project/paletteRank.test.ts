import { scoreExactTextMatch } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { rank } from '../../../../shell/core/palette/rank';
import type { PaletteCandidate, PaletteScope } from '../../../../shell';
import type { ActionItemV1 } from '../types';
import { projectPalette } from './palette';

// Action rows ranked by the palette's own ranking, beside the host's commands, as the palette's Commands section holds them: the host's commands first, then the actions.

const everywhere: PaletteScope = { kind: 'all', plugin: null, chips: [], scope: null };

function item(
  pluginID: string,
  action: string,
  label: string,
  changes: Partial<ActionItemV1['descriptor']> = {},
): ActionItemV1 {
  return {
    ref: { action, target: { pluginID, route: { connection: 'west' } } },
    descriptor: {
      id: action,
      label,
      description: '',
      icon: '',
      effect: 'read',
      streaming: false,
      scope: 'connection',
      ...changes,
    },
  };
}

const hostCommand = (title: string): PaletteCandidate => ({
  id: `host.${title}`,
  kind: 'command',
  title,
  keywords: title.toLowerCase(),
});

function ranking(
  query: string,
  items: readonly ActionItemV1[],
  commands: readonly string[] = [],
): string[] {
  const rows = [
    ...commands.map(hostCommand),
    ...projectPalette(items, everywhere, { get: () => 1 }),
  ];
  return rank([{ owner: 'host:commands', candidates: rows }], query.split(' '), 20).hits.map(
    ({ candidate }) => candidate.title,
  );
}

const hostAction = (label: string, changes: Partial<ActionItemV1['descriptor']> = {}) =>
  item('omniview', `omniview/fixture.${label.toLowerCase().replaceAll(' ', '-')}.v1`, label, {
    scope: 'plugin',
    presentation: { palette: true },
    ...changes,
  });

describe('action rows in the palette ranking', () => {
  it('puts a host command and a host action before a plugin action of the same title, whatever order the plugin gives', () => {
    const items = [
      item('fixture-plugin', 'a', 'Refresh', { order: -100 }),
      item('fixture-plugin', 'b', 'Scan', { order: -100 }),
      hostAction('Scan', { order: 50 }),
    ];

    expect(ranking('refresh', items, ['Refresh'])).toEqual(['Refresh', 'Refresh']);
    const [first] = rank(
      [
        {
          owner: 'host:commands',
          candidates: [
            hostCommand('Refresh'),
            ...projectPalette(items, everywhere, { get: () => 1 }),
          ],
        },
      ],
      ['refresh'],
      20,
    ).hits;
    expect(first?.candidate.id).toBe('host.Refresh');
    const [scan] = rank(
      [{ owner: 'host:commands', candidates: projectPalette(items, everywhere, { get: () => 1 }) }],
      ['scan'],
      20,
    ).hits;
    expect(scan?.candidate.id).toContain('omniview/fixture.scan.v1');
  });

  it('orders the actions of one plugin by their order, and never moves one plugin past another by it', () => {
    const items = [
      item('fixture-plugin', 'late', 'Sync late', { order: 2 }),
      item('other-plugin', 'first', 'Sync other', { order: -100 }),
      item('fixture-plugin', 'soon', 'Sync soon', { order: 1 }),
    ];

    expect(ranking('sync', items)).toEqual(['Sync soon', 'Sync late', 'Sync other']);
  });

  it('never ranks a keyword above an exact title of the host or of another plugin', () => {
    const items = [
      item('fixture-plugin', 'a', 'Resize', { keywords: ['copies'], order: -100 }),
      item('other-plugin', 'b', 'Copies', { order: 100 }),
    ];

    expect(ranking('copies', items)).toEqual(['Copies', 'Resize']);
    expect(ranking('copies', items.slice(0, 1), ['Copies'])).toEqual(['Copies', 'Resize']);
    // The scores alone say so, so that it holds across the sections too, which are ordered by their best score.
    const [resize] = rank(
      [
        {
          owner: 'host:commands',
          candidates: projectPalette(items.slice(0, 1), everywhere, { get: () => 1 }),
        },
      ],
      ['copies'],
      20,
    ).hits;
    expect(resize?.score).toBe(scoreExactTextMatch(1) - 1);
  });

  it('never ranks keywords with a phrase of the title up to an exact title of several words', () => {
    const items = [
      item('fixture-plugin', 'a', 'Copy all now', { keywords: ['copy', 'all'], order: -100 }),
      item('other-plugin', 'b', 'Copy all'),
    ];

    const { hits } = rank(
      [{ owner: 'host:commands', candidates: projectPalette(items, everywhere, { get: () => 1 }) }],
      ['copy', 'all'],
      20,
    );

    expect(hits.map(({ candidate }) => candidate.title)).toEqual(['Copy all', 'Copy all now']);
    expect(hits[1]?.score).toBeLessThan(hits[0]?.score ?? 0);
  });

  it('keeps a keyword above the titles that only hold the word', () => {
    const items = [
      item('fixture-plugin', 'a', 'Report on copies held'),
      item('fixture-plugin', 'b', 'Resize', { keywords: ['copies'] }),
    ];

    expect(ranking('copies', items)).toEqual(['Resize', 'Report on copies held']);
  });

  it('leaves out of the ranking a keyword that starts as a prefix the palette reads', () => {
    const [row] = projectPalette(
      [
        item('fixture-plugin', 'a', 'Resize', {
          keywords: ['#one', '@two', '>three', '/four', 'five'],
        }),
      ],
      everywhere,
      { get: () => 1 },
    );
    const [bare] = projectPalette(
      [item('fixture-plugin', 'a', 'Resize', { keywords: ['>three'] })],
      everywhere,
      { get: () => 1 },
    );

    expect(row).toMatchObject({ aliases: 'five' });
    expect(bare).not.toHaveProperty('aliases');
  });
});
