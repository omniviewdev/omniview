import { describe, expect, it } from 'vitest';
import { lineOfEntry, linesOfBatch, logPageOf, pluginOf, pluginsOfBatch, snapshotOf } from './read';
import { BOUNDS, MAX_PROBLEMS } from './text';

const wire = (overrides: Record<string, unknown> = {}): Record<string, unknown> => ({
  id: 'orders',
  name: 'Orders',
  version: '1.2.0',
  source: '/work/orders',
  phase: 'ready',
  ui: true,
  backend: true,
  devServer: '127.0.0.1:5173',
  generation: 'g1',
  stages: [{ name: 'build', state: 'ready' }],
  lastBuild: { at: '2026-12-08T10:30:00Z', durationMs: 3100 },
  problems: [],
  errors: 0,
  warnings: 0,
  actions: [{ action: 'restart' }, { action: 'stop', disabled: 'The plugin is stopping.' }],
  ...overrides,
});

describe('pluginOf', () => {
  it('reads the members it names and builds a new object from them', () => {
    const plugin = pluginOf(wire({ secret: 'token', extra: { nested: true } }));
    expect(plugin).toEqual({
      id: 'orders',
      name: 'Orders',
      version: '1.2.0',
      source: '/work/orders',
      phase: 'ready',
      busy: undefined,
      ui: true,
      backend: true,
      devServer: '127.0.0.1:5173',
      generation: 'g1',
      stages: [{ name: 'build', state: 'ready' }],
      lastBuild: { at: Date.parse('2026-12-08T10:30:00Z'), durationMs: 3100 },
      error: undefined,
      problems: [],
      errors: 0,
      warnings: 0,
      actions: [
        { action: 'restart', disabled: undefined },
        { action: 'stop', disabled: 'The plugin is stopping.' },
      ],
    });
    expect(JSON.stringify(plugin)).not.toContain('token');
  });

  it('is nothing for a record with no id, or an id that is not text or is absurdly long', () => {
    expect(pluginOf(wire({ id: '' }))).toBeUndefined();
    expect(pluginOf(wire({ id: 7 }))).toBeUndefined();
    expect(pluginOf(wire({ id: 'x'.repeat(BOUNDS.id + 1) }))).toBeUndefined();
    expect(pluginOf(null)).toBeUndefined();
    expect(pluginOf('orders')).toBeUndefined();
  });

  it('names a plugin by its id when the host gave it no name', () => {
    expect(pluginOf(wire({ name: '' }))?.name).toBe('orders');
  });

  it("keeps a word of the host's that it promised and reads another as unknown", () => {
    expect(pluginOf(wire({ phase: 'building' }))?.phase).toBe('building');
    expect(pluginOf(wire({ phase: 'melting' }))?.phase).toBe('unknown');
    expect(pluginOf(wire({ busy: 'rebuild' }))?.busy).toBe('rebuild');
    expect(pluginOf(wire({ busy: 'dance' }))?.busy).toBeUndefined();
  });

  it("drops an action it has no words for, and keeps the host's order of the others", () => {
    const actions = pluginOf(
      wire({ actions: [{ action: 'rebuild' }, { action: 'dance' }, { action: 'start' }] }),
    )?.actions;
    expect(actions?.map((action) => action.action)).toEqual(['rebuild', 'start']);
  });

  it('reads lists Go sent as null as empty', () => {
    const plugin = pluginOf(wire({ stages: null, problems: null, actions: null, lastBuild: null }));
    expect(plugin).toMatchObject({ stages: [], problems: [], actions: [], lastBuild: undefined });
  });

  it('is no build for a time that is not a time, and for the zero time the host sends where it knows none', () => {
    expect(
      pluginOf(wire({ lastBuild: { at: 'yesterday', durationMs: 1 } }))?.lastBuild,
    ).toBeUndefined();
    expect(
      pluginOf(wire({ lastBuild: { at: '0001-01-01T00:00:00Z', durationMs: 1 } }))?.lastBuild,
    ).toBeUndefined();
  });

  it('cleans and bounds the text of a plugin and of what its tools said', () => {
    const plugin = pluginOf(
      wire({
        name: `\u001b[31mOrders\u001b[0m\u202eevil\n${'n'.repeat(500)}`,
        error: `Build failed:\n  ${'e'.repeat(2000)}`,
        problems: [
          {
            source: 'go-build',
            severity: 'error',
            location: 'src/main.go:1:1',
            message: `undefined:\tfoo ${'m'.repeat(5000)}`,
          },
        ],
      }),
    );
    expect(plugin?.name).not.toMatch(/[\u001b\u202e\n]/);
    expect(plugin?.name.length).toBeLessThanOrEqual(BOUNDS.name);
    expect(plugin?.error?.length).toBeLessThanOrEqual(BOUNDS.sentence);
    expect(plugin?.error?.startsWith('Build failed: ')).toBe(true);
    expect(plugin?.problems[0]?.message.length).toBeLessThanOrEqual(BOUNDS.message);
    expect(plugin?.problems[0]?.message.startsWith('undefined: foo')).toBe(true);
  });

  it('reads a severity other than warning as an error, and drops a problem that says nothing', () => {
    const problems = pluginOf(
      wire({
        problems: [
          { source: 'vite', severity: 'warning', message: 'a' },
          { source: 'vite', severity: 'fatal', message: 'b' },
          { source: 'vite', severity: 'error', message: '' },
        ],
      }),
    )?.problems;
    expect(problems?.map((problem) => [problem.severity, problem.message])).toEqual([
      ['warning', 'a'],
      ['error', 'b'],
    ]);
  });

  it("keeps at most the problems it can hold, and the host's own counts", () => {
    const many = Array.from({ length: MAX_PROBLEMS + 50 }, (_, index) => ({
      source: 'go-build',
      severity: 'error',
      message: `m${String(index)}`,
    }));
    const plugin = pluginOf(wire({ problems: many, errors: MAX_PROBLEMS + 50 }));
    expect(plugin?.problems).toHaveLength(MAX_PROBLEMS);
    expect(plugin?.errors).toBe(MAX_PROBLEMS + 50);
  });

  it("reads a count that is not a whole number of the host's as none", () => {
    const plugin = pluginOf(wire({ errors: -1, warnings: 1.5 }));
    expect(plugin).toMatchObject({ errors: 0, warnings: 0 });
  });
});

describe('snapshotOf', () => {
  it('reads each plugin once by id, the first of a repeated id, in the order the host sent them', () => {
    const snapshot = snapshotOf({
      revision: 4,
      plugins: [
        wire({ id: 'b' }),
        wire({ id: 'a' }),
        wire({ id: 'b', name: 'Again' }),
        { name: 'no id' },
      ],
      worst: 'failed',
    });
    expect(snapshot.plugins.map((plugin) => [plugin.id, plugin.name])).toEqual([
      ['b', 'Orders'],
      ['a', 'Orders'],
    ]);
    expect(snapshot).toMatchObject({ revision: 4, worst: 'failed' });
  });

  it('has no worst phase with no plugin, whatever the host says', () => {
    expect(snapshotOf({ revision: 1, plugins: null, worst: 'ready' })).toEqual({
      revision: 1,
      plugins: [],
      worst: undefined,
    });
    expect(snapshotOf(undefined)).toEqual({ revision: 0, plugins: [], worst: undefined });
  });
});

describe('the output', () => {
  const entry = (overrides: Record<string, unknown> = {}): Record<string, unknown> => ({
    seq: 1,
    timestamp: '2026-12-08T10:30:00Z',
    source: 'go-build',
    level: 'info',
    message: 'hello',
    pluginID: 'orders',
    ...overrides,
  });

  it('reads a line as it was written, with its colours, and its level when the host promised it', () => {
    expect(lineOfEntry(entry({ message: '\u001b[32mok\u001b[0m', level: 'warn' }))).toEqual({
      seq: 1,
      timestamp: '2026-12-08T10:30:00Z',
      level: 'warn',
      text: '\u001b[32mok\u001b[0m',
    });
    expect(lineOfEntry(entry({ level: 'loud' }))?.level).toBeUndefined();
  });

  it('is nothing for a line with no number: the cursor is what a reader continues after', () => {
    expect(lineOfEntry(entry({ seq: 0 }))).toBeUndefined();
    expect(lineOfEntry(entry({ seq: '3' }))).toBeUndefined();
    expect(lineOfEntry(null)).toBeUndefined();
  });

  it('cuts a line that is absurdly long, and reads nothing else of it', () => {
    expect(lineOfEntry(entry({ message: 'x'.repeat(40_000) }))?.text).toHaveLength(BOUNDS.output);
  });

  it('reads a page in the order the host sent it, with its cursor and whether there is more', () => {
    expect(
      logPageOf({ entries: [entry({ seq: 5 }), entry({ seq: 6 })], next: 6, more: true }),
    ).toMatchObject({ next: 6, more: true, lines: [{ seq: 5 }, { seq: 6 }] });
    expect(logPageOf({ entries: null, next: 0, more: false })).toEqual({
      lines: [],
      next: 0,
      more: false,
    });
  });

  it('takes the lines of one plugin out of a batch that carries those of every plugin', () => {
    const batch = [
      entry({ seq: 1, pluginID: 'orders' }),
      entry({ seq: 1, pluginID: 'billing' }),
      entry({ seq: 2, pluginID: 'orders' }),
      'junk',
      null,
    ];
    expect(linesOfBatch(batch, 'orders').map((line) => line.seq)).toEqual([1, 2]);
    expect(linesOfBatch(batch, 'billing').map((line) => line.seq)).toEqual([1]);
    expect(linesOfBatch(batch, 'nobody')).toEqual([]);
    expect(linesOfBatch('not a batch', 'orders')).toEqual([]);
  });

  it('names the plugins a batch has lines of, once each, in the order they first appear', () => {
    expect(
      pluginsOfBatch([
        entry({ pluginID: 'b' }),
        entry({ pluginID: 'a' }),
        entry({ pluginID: 'b' }),
        entry({ pluginID: '' }),
      ]),
    ).toEqual(['b', 'a']);
  });
});
