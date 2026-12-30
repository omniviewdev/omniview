import { describe, expect, it, vi } from 'vitest';
import type { ActionItemV1, ActionTargetV1 } from '../types';
import type { PaletteScope } from '../../../../shell';
import { PREVIEW_PALETTE_ACTION, projectPalette, RUN_PALETTE_ACTION } from './palette';

const everywhere: PaletteScope = { kind: 'all', plugin: null, chips: [], scope: null };
const firstReceipt = { get: () => 1 };
const plugin = { pluginID: 'fixture', route: { connection: '' } };
const connection = { ...plugin, route: { connection: 'west' } };
const type = {
  ...connection,
  typeTarget: { provider: 'fixture', authority: 'origin', type: 'fixture/item', scope: [] },
};
const instance = {
  ...connection,
  reference: { address: { ...type.typeTarget, id: 'sample' }, incarnation: 'one' },
};

function item(
  scope: ActionItemV1['descriptor']['scope'],
  target: ActionTargetV1,
  changes: Partial<ActionItemV1['descriptor']> = {},
): ActionItemV1 {
  return {
    ref: { action: 'inspect', target },
    descriptor: {
      id: 'inspect',
      label: 'Inspect',
      description: '',
      icon: '',
      effect: 'read',
      streaming: false,
      scope,
      ...changes,
    },
  };
}

const scopeOf = (
  ...keys: Array<[kind: 'scope' | 'type' | 'resource', id: string]>
): PaletteScope => {
  const chips = keys.map(([kind, id]) => ({
    kind,
    id,
    label: id,
    plugin: plugin.pluginID,
    noun: kind,
    icon: '',
  }));
  return { ...everywhere, plugin: plugin.pluginID, scope: chips[0] ?? null, chips };
};

function scopedItems(): ActionItemV1[] {
  const opts = { presentation: { palette: true } };
  return [
    item('plugin', plugin, opts),
    item('connection', connection),
    item('type', type),
    item('instance', instance, opts),
  ];
}

describe('action palette projection', () => {
  it('defaults only type and connection actions into discovery, and displays disabled actions without a competing chord', () => {
    const reason = 'This target is not ready.';
    const rows = projectPalette(
      [
        item('plugin', plugin),
        item('instance', instance),
        item('type', type, { presentation: { palette: false } }),
        item('plugin', plugin, {
          effect: 'read',
          confirmation: { title: 'Read', label: 'Read' },
          presentation: { palette: true },
        }),
        item('connection', connection, { hidden: true, presentation: { palette: true } }),
        { ...item('connection', connection, { keybinding: 'Mod+K' }), disabledReason: reason },
      ],
      everywhere,
      firstReceipt,
    );
    expect(rows).toEqual([
      expect.objectContaining({ kind: 'command', title: 'Inspect', unavailable: reason }),
    ]);
    expect(rows[0]?.shortcut).toBeUndefined();
  });

  it('adds a "Preview <label>" row only for an action that declares a dry run and takes no parameters', () => {
    const closed = { type: 'object', additionalProperties: false } as const;
    const named = (id: string, changes: Partial<ActionItemV1['descriptor']>): ActionItemV1 => ({
      ...item('connection', connection, {
        id,
        label: id[0].toUpperCase() + id.slice(1),
        effect: 'write',
        ...changes,
      }),
      ref: { action: id, target: connection },
    });
    const rows = projectPalette(
      [
        named('restart', { preview: 'dryRun', paramsSchema: closed }),
        named('scale', {
          preview: 'dryRun',
          paramsSchema: { type: 'object', required: ['n'], properties: { n: { type: 'integer' } } },
        }),
        named('pause', { paramsSchema: closed }),
      ],
      everywhere,
      firstReceipt,
    );
    expect(rows.map((row) => [row.title, row.command?.id])).toEqual([
      ['Restart', RUN_PALETTE_ACTION],
      ['Preview restart', PREVIEW_PALETTE_ACTION],
      ['Scale', RUN_PALETTE_ACTION],
      ['Pause', RUN_PALETTE_ACTION],
    ]);
    expect(new Set(rows.map((row) => row.id)).size).toBe(rows.length);
    expect(rows[1]?.command?.arg).toEqual(rows[0]?.command?.arg);
  });

  it('narrows actions with plugin, connection, type and resource chips without treating one as another', () => {
    const items = scopedItems();
    const ids = (scope: PaletteScope) =>
      projectPalette(items, scope, firstReceipt).map((row) => row.id);
    const [p, c, t, i] = ids(everywhere);
    expect(ids(scopeOf())).toEqual([p, c, t, i]);
    expect(ids({ ...scopeOf(), plugin: 'other' })).toEqual([]);
    expect(ids(scopeOf(['scope', 'east']))).toEqual([]);
    expect(ids(scopeOf(['scope', 'west']))).toEqual([c, t, i]);
    expect(ids(scopeOf(['type', 'fixture/item']))).toEqual([t, i]);
    expect(
      ids(scopeOf(['scope', 'west'], ['type', 'fixture/item'], ['resource', 'sample'])),
    ).toEqual([i]);
    expect(ids(scopeOf(['resource', 'another']))).toEqual([]);
  });

  it('adds a row for each host entry that opts in, and does no work for the host entries that do not, beside a large catalog', () => {
    const host = { pluginID: 'omniview', route: { connection: '' } };
    const entry = (n: number, palette: boolean | undefined): ActionItemV1 => ({
      ref: { action: `omniview/fixture.entry${n}.v1`, target: host },
      descriptor: {
        id: `omniview/fixture.entry${n}.v1`,
        label: `Entry ${n}`,
        description: '',
        icon: '',
        effect: 'read',
        streaming: false,
        scope: 'plugin',
        ...(palette === undefined ? undefined : { presentation: { palette } }),
      },
    });
    // Plugin actions that no palette offers (an instance action keeps the default), then the host's: fifty that opt in and fifty that do not.
    const many = Array.from({ length: 10_000 }, (_, n) =>
      item('instance', {
        ...instance,
        reference: { ...instance.reference, incarnation: String(n) },
      }),
    );
    const hosted = Array.from({ length: 100 }, (_, n) =>
      entry(n, n < 50 ? true : n < 75 ? false : undefined),
    );
    const asked = vi.fn((_item: ActionItemV1) => 1);
    const rows = projectPalette([...many, ...hosted], everywhere, { get: asked });
    expect(rows.map((row) => row.title)).toEqual(
      hosted.slice(0, 50).map(({ descriptor }) => descriptor.label),
    );
    // A receipt is asked for only of an item the palette offers.
    expect(asked).toHaveBeenCalledTimes(50);
    expect(projectPalette(many, everywhere, firstReceipt)).toEqual([]);
  });

  it('gives an action, and its preview row, its keywords as names of the row, which are never drawn', () => {
    const closed = { type: 'object', additionalProperties: false } as const;
    const rows = projectPalette(
      [
        item('connection', connection, {
          id: 'resize',
          label: 'Resize',
          description: 'Sets how many copies of the widget run.',
          keywords: ['copies', 'widen'],
          preview: 'dryRun',
          paramsSchema: closed,
          effect: 'write',
        }),
      ],
      everywhere,
      firstReceipt,
    );

    const named = {
      context: 'Connection',
      aliases: 'copies widen',
      keywords: 'Sets how many copies of the widget run.',
    };
    expect(rows).toEqual([
      expect.objectContaining({ title: 'Resize', ...named }),
      expect.objectContaining({ title: 'Preview resize', ...named }),
    ]);
  });

  it('projects the row of an action without keywords as before', () => {
    const [row] = projectPalette([item('connection', connection)], everywhere, firstReceipt);
    expect(row).not.toHaveProperty('aliases');
  });

  it('draws the text of a host entry as the same string, never as markup', () => {
    const label = '<img src=x onerror=alert(1)> &amp; Scan';
    const rows = projectPalette(
      [
        {
          ref: {
            action: 'omniview/fixture.scan.v1',
            target: { pluginID: 'omniview', route: { connection: '' } },
          },
          descriptor: {
            id: 'omniview/fixture.scan.v1',
            label,
            description: '<b>bold</b>',
            icon: '',
            effect: 'read',
            streaming: false,
            scope: 'plugin',
            presentation: { palette: true },
          },
        },
      ],
      everywhere,
      firstReceipt,
    );
    expect(rows).toEqual([expect.objectContaining({ title: label, keywords: '<b>bold</b>' })]);
  });

  it('distinguishes equal action IDs by scope, connection, plugin and incarnation while retaining row identity across refreshes', () => {
    const items = [
      ...scopedItems(),
      item('connection', { ...connection, route: { connection: 'east' } }),
      item('connection', { ...connection, pluginID: 'other' }),
      item(
        'instance',
        { ...instance, reference: { ...instance.reference, incarnation: 'two' } },
        { presentation: { palette: true } },
      ),
    ];
    const first = projectPalette(items, everywhere, firstReceipt);
    const refreshed = projectPalette(items, everywhere, { get: () => 2 });
    expect(new Set(first.map((row) => row.id)).size).toBe(items.length);
    expect(refreshed.map((row) => row.id)).toEqual(first.map((row) => row.id));
    expect(refreshed[0]?.command).not.toEqual(first[0]?.command);
  });
});
