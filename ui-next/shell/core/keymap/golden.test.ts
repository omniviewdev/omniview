import { describe, expect, it } from 'vitest';
import type { Platform } from '../chords';
import {
  blocks,
  drive,
  type GoldenAnswer,
  type GoldenKey,
  type GoldenRoute,
  type GoldenWindow,
} from './golden.driver';

// Every chord that works in the window today, and nothing else. What answers is written below as physical chords (Control, Alt, Shift, Meta in that order, then the key);
// every key of a grid of keys and modifier sets, in both platforms, in the app's own window and in a browser tab, with the focus inside the panel and outside it, must
// answer exactly what these rows say, and every key that no row names must answer nothing. The rows are the recording: they are not changed to fit new code. `golden.driver.ts`
// is the one place that says how the window is asked. The grid holds no Escape with a modifier: the overlay's old Escape handler never read one, so Shift+Escape and
// Control+Escape also turned it off, which no chord of the window says.
//
// The rows were checked once against the matchers they record: the same table and grid, driven through `chordOf`, `panelChordOf`, `paneChordOf`, `paletteChordOf`, `settingsChordOf`, the slots
// chord, the terminal's clear key and the inline matches of the regions, the Settings window and the overlay's Escape, as `origin/main` (fb269403a) has them: 22 of 22 tests passed, so no row
// differs from what the window did before the keymap, apart from the Escape with a modifier that the grid leaves out.

type Spec = {
  readonly route: GoldenRoute;
  readonly command: string;
  readonly chords: readonly string[];
  readonly platform?: Platform;
  readonly window?: 'app' | 'browser';
  readonly focus?: 'panel';
};

const JUMPS = ['1', '2', '3', '4', '5', '6', '7', '8'] as const;

const SPEC: readonly Spec[] = [
  { route: 'tabs', command: 'host.tab.new', chords: ['Meta+T'], platform: 'mac', window: 'app' },
  {
    route: 'tabs',
    command: 'host.tab.new',
    chords: ['Control+T'],
    platform: 'other',
    window: 'app',
  },
  {
    route: 'panel',
    command: 'host.terminal.new',
    chords: ['Meta+T'],
    platform: 'mac',
    window: 'app',
    focus: 'panel',
  },
  { route: 'tabs', command: 'host.tab.close', chords: ['Meta+W'], platform: 'mac' },
  { route: 'tabs', command: 'host.tab.close', chords: ['Control+W'], platform: 'other' },
  { route: 'tabs', command: 'host.tab.close', chords: ['Control+Alt+W'] },
  ...JUMPS.flatMap((n): Spec[] => [
    { route: 'tabs', command: `host.tab.jump.${n}`, chords: [`Meta+${n}`], platform: 'mac' },
    { route: 'tabs', command: `host.tab.jump.${n}`, chords: [`Control+${n}`], platform: 'other' },
    { route: 'tabs', command: `host.tab.jump.${n}`, chords: [`Control+Alt+${n}`] },
  ]),
  { route: 'tabs', command: 'host.tab.last', chords: ['Meta+9'], platform: 'mac' },
  { route: 'tabs', command: 'host.tab.last', chords: ['Control+9'], platform: 'other' },
  { route: 'tabs', command: 'host.tab.last', chords: ['Control+Alt+9'] },
  { route: 'tabs', command: 'host.tab.reopen', chords: ['Shift+Meta+T'], platform: 'mac' },
  {
    route: 'tabs',
    command: 'host.tab.reopen',
    chords: ['Control+Shift+T'],
    platform: 'other',
    window: 'browser',
  },
  { route: 'tabs', command: 'host.tab.reopen', chords: ['Control+Alt+Shift+T'] },
  { route: 'tabs', command: 'host.tab.next', chords: ['Control+Tab', 'Control+Alt+ArrowRight'] },
  { route: 'tabs', command: 'host.tab.next', chords: ['Shift+Meta+]'], platform: 'mac' },
  {
    route: 'tabs',
    command: 'host.tab.previous',
    chords: ['Control+Shift+Tab', 'Control+Alt+ArrowLeft'],
  },
  { route: 'tabs', command: 'host.tab.previous', chords: ['Shift+Meta+['], platform: 'mac' },
  { route: 'tabs', command: 'host.tab.back', chords: ['Meta+['], platform: 'mac' },
  { route: 'tabs', command: 'host.tab.forward', chords: ['Meta+]'], platform: 'mac' },

  { route: 'panel', command: 'host.panel.toggle', chords: ['Meta+J'], platform: 'mac' },
  { route: 'panel', command: 'host.panel.toggle', chords: ['Control+J'], platform: 'other' },
  { route: 'panel', command: 'host.panel.toggle', chords: ['Control+Alt+J'] },
  { route: 'panel', command: 'host.sidebar.toggle', chords: ['Meta+B'], platform: 'mac' },
  { route: 'panel', command: 'host.sidebar.toggle', chords: ['Control+B'], platform: 'other' },
  { route: 'panel', command: 'host.panel.maximize', chords: ['Shift+Meta+J'], platform: 'mac' },
  { route: 'panel', command: 'host.panel.maximize', chords: ['Control+Alt+Shift+J'] },
  {
    route: 'panel',
    command: 'host.panel.session.close',
    chords: ['Meta+W'],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.session.close',
    chords: ['Control+Shift+W'],
    platform: 'other',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.session.close',
    chords: ['Control+Alt+W'],
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.left',
    chords: ['Alt+Meta+ArrowLeft'],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.right',
    chords: ['Alt+Meta+ArrowRight'],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.up',
    chords: ['Alt+Meta+ArrowUp'],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.down',
    chords: ['Alt+Meta+ArrowDown'],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.next',
    chords: ['Alt+Meta+]'],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.previous',
    chords: ['Alt+Meta+['],
    platform: 'mac',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.left',
    chords: ['Control+Shift+ArrowLeft'],
    platform: 'other',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.right',
    chords: ['Control+Shift+ArrowRight'],
    platform: 'other',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.next',
    chords: ['Control+Shift+]'],
    platform: 'other',
    focus: 'panel',
  },
  {
    route: 'panel',
    command: 'host.panel.pane.previous',
    chords: ['Control+Shift+['],
    platform: 'other',
    focus: 'panel',
  },

  { route: 'palette', command: 'host.search', chords: ['Meta+K'], platform: 'mac' },
  { route: 'palette', command: 'host.search', chords: ['Control+K'], platform: 'other' },
  { route: 'terminal-clear', command: 'host.terminal.clear', chords: ['Meta+K'], platform: 'mac' },
  { route: 'settings', command: 'host.settings.open', chords: ['Meta+,'], platform: 'mac' },
  { route: 'settings', command: 'host.settings.open', chords: ['Control+,'], platform: 'other' },
  { route: 'settings', command: 'host.settings.open', chords: ['Control+Alt+,'] },
  { route: 'slots', command: 'host.extensions.slots', chords: ['Shift+Meta+E'], platform: 'mac' },
  {
    route: 'slots',
    command: 'host.extensions.slots',
    chords: ['Control+Shift+E'],
    platform: 'other',
  },
  { route: 'slots-escape', command: 'host.extensions.slots.hide', chords: ['Escape'] },
  { route: 'regions', command: 'host.region.next', chords: ['F6'] },
  { route: 'regions', command: 'host.region.previous', chords: ['Shift+F6'] },
  { route: 'regions', command: 'host.region.escape', chords: ['Escape'] },
  { route: 'settings-window', command: 'host.settings.close', chords: ['Escape'] },
  { route: 'settings-window', command: 'host.settings.close', chords: ['Meta+W'], platform: 'mac' },
  {
    route: 'settings-window',
    command: 'host.settings.close',
    chords: ['Control+W'],
    platform: 'other',
  },
];

function expected(chord: string, window: GoldenWindow): GoldenAnswer {
  const answer: Partial<Record<GoldenRoute, string>> = {};
  for (const row of SPEC) {
    if (
      !row.chords.includes(chord) ||
      (row.platform ?? window.platform) !== window.platform ||
      (row.window !== undefined && (row.window === 'app') !== window.nativeWindow) ||
      (row.focus === 'panel' && !window.inPanel)
    ) {
      continue;
    }

    expect(answer[row.route], `${chord}: two rows answer ${row.route}`).toBeUndefined();
    answer[row.route] = row.command;
  }

  return answer;
}

type KeySpec = { readonly name: string; readonly code: string; readonly key: string };

const KEYS: readonly KeySpec[] = [
  ...['W', 'T', 'J', 'B', 'K', 'E', 'R', 'H', 'A', 'Q', 'Z'].map((letter): KeySpec => ({
    name: letter,
    code: `Key${letter}`,
    key: letter.toLowerCase(),
  })),
  ...['0', '1', '2', '3', '4', '5', '6', '7', '8', '9'].map((digit): KeySpec => ({
    name: digit,
    code: `Digit${digit}`,
    key: digit,
  })),
  ...['Tab', 'ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Escape', 'F6', 'F2', 'Enter'].map(
    (name): KeySpec => ({ name, code: name, key: name }),
  ),
  { name: ']', code: 'BracketRight', key: ']' },
  { name: '[', code: 'BracketLeft', key: '[' },
  { name: ',', code: 'Comma', key: ',' },
  { name: '/', code: 'Slash', key: '/' },
  { name: '`', code: 'Backquote', key: '`' },
  { name: 'Space', code: 'Space', key: ' ' },
];

const MODIFIERS = ['Control', 'Alt', 'Shift', 'Meta'] as const;
const SETS: ReadonlyArray<ReadonlyArray<(typeof MODIFIERS)[number]>> = Array.from(
  { length: 16 },
  (_, bits) => MODIFIERS.filter((_, index) => (bits & (1 << index)) !== 0),
);

function keyOf(mods: readonly string[], key: KeySpec, more: Partial<GoldenKey> = {}): GoldenKey {
  const shift = mods.includes('Shift');
  return {
    code: key.code,
    key: shift && key.name.length === 1 && /[A-Z]/u.test(key.name) ? key.name : key.key,
    ctrlKey: mods.includes('Control'),
    altKey: mods.includes('Alt'),
    shiftKey: shift,
    metaKey: mods.includes('Meta'),
    ...more,
  };
}

const WINDOWS: readonly GoldenWindow[] = (['mac', 'other'] as const).flatMap((platform) =>
  [true, false].flatMap((nativeWindow) =>
    [true, false].map((inPanel): GoldenWindow => ({ platform, nativeWindow, inPanel })),
  ),
);

const describeWindow = (window: GoldenWindow): string =>
  `${window.platform}, ${window.nativeWindow ? 'app window' : 'browser tab'}, focus ${window.inPanel ? 'in' : 'outside'} the panel`;

/** Every key of the grid in a window, with the answers it must have. */
function grid(
  window: GoldenWindow,
): Array<{
  readonly name: string;
  readonly event: GoldenKey;
  readonly want: GoldenAnswer;
  readonly wantBlocks: boolean;
}> {
  const cells: Array<{
    readonly name: string;
    readonly event: GoldenKey;
    readonly want: GoldenAnswer;
    readonly wantBlocks: boolean;
  }> = [];
  for (const mods of SETS) {
    for (const key of KEYS) {
      if (key.name === 'Escape' && mods.length > 0) {
        continue;
      }

      const chord = [...mods, key.name].join('+');
      const want = expected(chord, window);
      const modal = expected(chord, { ...window, inPanel: false });
      const wantBlocks =
        modal.tabs !== undefined ||
        modal.panel === 'host.panel.toggle' ||
        modal.panel === 'host.panel.maximize' ||
        modal.panel === 'host.sidebar.toggle';
      cells.push({ name: chord, event: keyOf(mods, key), want, wantBlocks });
    }
  }

  return cells;
}

describe('every chord of the window', () => {
  it.each(WINDOWS.map((window) => [describeWindow(window), window] as const))(
    'answers what is recorded, and nothing else: %s',
    (_name, window) => {
      const cells = grid(window);
      expect(cells.some((cell) => Object.keys(cell.want).length > 0)).toBe(true);
      const wrong = cells.flatMap(({ name, event, want }) => {
        const got = drive(event, window);
        return JSON.stringify(got, Object.keys(got).toSorted()) ===
          JSON.stringify(want, Object.keys(want).toSorted())
          ? []
          : [`${name}: wanted ${JSON.stringify(want)}, got ${JSON.stringify(got)}`];
      });
      expect(wrong).toEqual([]);
    },
  );

  it.each(WINDOWS.map((window) => [describeWindow(window), window] as const))(
    'keeps from an open palette the tab chords, the panel toggle and maximize and the sidebar toggle: %s',
    (_name, window) => {
      const wrong = grid(window).flatMap(({ name, event, wantBlocks }) =>
        blocks(event, window) === wantBlocks
          ? []
          : [`${name}: ${wantBlocks ? 'blocks' : 'passes'}`],
      );
      expect(wrong).toEqual([]);
    },
  );

  it('answers a recorded chord in every window it is recorded for', () => {
    const answered = new Set<string>();
    for (const window of WINDOWS) {
      for (const { name, want } of grid(window)) {
        if (Object.keys(want).length > 0) {
          answered.add(name);
        }
      }
    }

    // Every chord of every row is reached by the grid: a row whose key the grid lacks would never be checked.
    for (const row of SPEC) {
      for (const chord of row.chords) {
        expect(answered.has(chord), chord).toBe(true);
      }
    }
  });
});

describe('what is not a chord', () => {
  const press = (mods: readonly string[], name: string): GoldenKey => {
    const key = KEYS.find((candidate) => candidate.name === name);
    if (key === undefined) {
      throw new Error(`no key ${name}`);
    }

    return keyOf(mods, key);
  };

  it.each([
    ['a composition', { isComposing: true }],
    ['the key code of an input method', { keyCode: 229 }],
    ['a key that a handler before the router took', { defaultPrevented: true }],
    ['AltGr', { getModifierState: (key: string) => key === 'AltGraph' }],
  ] as const)('is ignored in every window while %s', (_name, flags) => {
    for (const window of WINDOWS) {
      for (const { name, event } of grid(window)) {
        const flagged = { ...event, ...flags };
        expect(drive(flagged, window), `${name} in ${describeWindow(window)}`).toEqual({});
        expect(blocks(flagged, window), `${name} in ${describeWindow(window)}`).toBe(false);
      }
    }
  });

  it('answers with the letter a key made when it is a Latin one, for Search; the physical key does for every other chord', () => {
    const mac: GoldenWindow = { platform: 'mac', nativeWindow: true, inPanel: false };
    const meta = { ctrlKey: false, altKey: false, shiftKey: false, metaKey: true };
    // Dvorak: the key that makes a k is the physical V, and the physical K makes a v.
    expect(drive({ ...meta, code: 'KeyV', key: 'k' }, mac)).toEqual({ palette: 'host.search' });
    expect(drive({ ...meta, code: 'KeyK', key: 'v' }, mac)).toEqual({
      'terminal-clear': 'host.terminal.clear',
    });
    // A layout with no Latin letter on the key (Cyrillic) and a Caps Lock press.
    expect(drive({ ...meta, code: 'KeyK', key: 'л' }, mac)).toEqual({
      palette: 'host.search',
      'terminal-clear': 'host.terminal.clear',
    });
    expect(drive({ ...meta, code: 'KeyK', key: 'K' }, mac)).toEqual({
      palette: 'host.search',
      'terminal-clear': 'host.terminal.clear',
    });
    // The tab strip reads the physical key: on a layout that moves the W, the key that is printed W closes nothing there, and the one at the W's place does.
    expect(drive({ ...meta, code: 'KeyW', key: 'z' }, mac)).toEqual({ tabs: 'host.tab.close' });
    // The Settings window reads the character.
    expect(drive({ ...meta, code: 'KeyZ', key: 'w' }, mac)).toEqual({
      'settings-window': 'host.settings.close',
    });
    expect(drive({ ...meta, code: 'KeyW', key: 'W' }, mac)).toEqual({
      tabs: 'host.tab.close',
      'settings-window': 'host.settings.close',
    });
    expect(drive(press(['Meta'], 'K'), mac)).toEqual({
      palette: 'host.search',
      'terminal-clear': 'host.terminal.clear',
    });
  });
});
