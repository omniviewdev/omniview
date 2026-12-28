import { describe, expect, it } from 'vitest';
import { cardOf, headerState, problemRows, statusOf } from './model';
import { pluginOf, snapshotOf } from './read';
import type { Plugin } from './types';

const plugin = (overrides: Record<string, unknown> = {}): Plugin => {
  const read = pluginOf({
    id: 'orders',
    name: 'Orders',
    version: '1.0.0',
    source: '/work/orders',
    phase: 'ready',
    ui: true,
    backend: true,
    generation: 'g1',
    stages: [
      { name: 'build', state: 'ready' },
      { name: 'ui', state: 'pending' },
      { name: 'backend', state: 'error' },
      { name: 'weird', state: 'sideways' },
    ],
    problems: [],
    errors: 0,
    warnings: 0,
    actions: [
      { action: 'restart' },
      { action: 'rebuild', disabled: 'A build is running.' },
      { action: 'stop' },
    ],
    ...overrides,
  });
  if (read === undefined) {
    throw new Error('The plugin did not read.');
  }

  return read;
};

describe('statusOf', () => {
  it('says each phase in its own word and the role of its glyph: a plugin that starts or builds is progress, one that is stopped is nothing wrong', () => {
    expect(
      ['ready', 'starting', 'building', 'failed', 'stopped', 'unknown'].map((phase) =>
        statusOf(plugin({ phase })),
      ),
    ).toEqual([
      { role: 'healthy', word: 'Ready' },
      { role: 'progress', word: 'Starting' },
      { role: 'progress', word: 'Building' },
      { role: 'error', word: 'Failed' },
      { role: 'stopped', word: 'Stopped' },
      { role: 'stopped', word: 'Unknown' },
    ]);
  });
});

describe('headerState', () => {
  it('is the face of the worst phase, and none with no plugin', () => {
    expect(
      headerState(
        snapshotOf({
          revision: 1,
          plugins: [{ id: 'a', phase: 'failed', ui: false, backend: false }],
          worst: 'failed',
        }),
      ),
    ).toEqual({ role: 'error', word: 'Failed' });
    expect(headerState(snapshotOf({ revision: 1, plugins: [] }))).toBeUndefined();
  });
});

describe('cardOf', () => {
  it("puts the host's stages in the page's words and glyphs, keeping the host's order and the name of a stage it has no word for", () => {
    expect(cardOf(plugin(), undefined).stages).toEqual([
      { name: 'Build', face: { role: 'healthy', word: 'Ready' } },
      { name: 'Interface', face: { role: 'progress', word: 'Pending', queued: true } },
      { name: 'Backend', face: { role: 'error', word: 'Failed' } },
      { name: 'weird', face: { role: 'stopped', word: 'sideways' } },
    ]);
  });

  it("lists the host's actions in the host's order, each with its verb, glyph and the host's reason when it cannot run, and decides none of it", () => {
    const actions = cardOf(plugin(), undefined).actions;
    expect(
      actions.map((action) => [action.action, action.label, action.icon, action.disabled]),
    ).toEqual([
      ['restart', 'Restart', 'rotate-cw', undefined],
      ['rebuild', 'Rebuild', 'wrench', 'A build is running.'],
      ['stop', 'Stop', 'power-off', undefined],
    ]);
  });

  it('shows an action busy while the host runs it, and while this window asked for it and has not been answered', () => {
    expect(
      cardOf(plugin({ busy: 'rebuild' }), undefined).actions.map((action) => action.busy),
    ).toEqual([false, true, false]);
    expect(cardOf(plugin(), 'stop').actions.map((action) => action.busy)).toEqual([
      false,
      false,
      true,
    ]);
  });

  it("says what the problems come to from the host's counts, and how many the page does not keep", () => {
    const card = cardOf(
      plugin({
        errors: 3,
        warnings: 1,
        problems: [{ source: 'go-build', severity: 'error', location: 'a.go:1:1', message: 'm1' }],
      }),
      undefined,
    );
    expect(card.summary).toBe('3 errors, 1 warning');
    expect(card.omitted).toBe(3);
    expect(cardOf(plugin(), undefined)).toMatchObject({ summary: '', omitted: 0 });
  });
});

describe('problemRows', () => {
  const problems = [
    {
      source: 'go-build',
      severity: 'error',
      location: 'src/main.go:42:9',
      message: 'undefined: x',
    },
    { source: 'vite', severity: 'warning', location: '', message: 'slow' },
    {
      source: 'go-build',
      severity: 'error',
      location: 'src/main.go:42:9',
      message: 'undefined: x',
    },
  ];

  it("words the tool, draws no place for a problem that names none, and keeps the host's order", () => {
    const rows = problemRows(plugin({ problems }));
    expect(rows.map((row) => [row.severity, row.message, row.location, row.source])).toEqual([
      ['error', 'undefined: x', 'src/main.go:42:9', 'Go build'],
      ['warning', 'slow', undefined, 'Vite'],
      ['error', 'undefined: x', 'src/main.go:42:9', 'Go build'],
    ]);
  });

  it('names a problem by what it says and where, with the number of the earlier ones that say the same, so that two alike are two rows and one that is still there keeps its row', () => {
    const rows = problemRows(plugin({ problems }));
    expect(new Set(rows.map((row) => row.id)).size).toBe(3);
    const again = problemRows(plugin({ problems: [problems[2], problems[1], problems[0]] }));
    expect(again.map((row) => row.id)).toEqual([rows[0]?.id, rows[1]?.id, rows[2]?.id]);
  });
});
