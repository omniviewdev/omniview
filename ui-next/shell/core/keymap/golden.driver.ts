import { ignoresChord, type Platform } from '../chords';
import { createKeymap, type Keymap } from './keymap';

// What the golden test asks of the window's chords: for one key event in one window, the command each route of the router answers. The answers are the keymap's, over the host's defaults
// alone: `Keymap.route` for each route, asked in the contexts the route asks in. Before the keymap, the same questions were put to the literal matchers each route had (`chordOf`,
// `panelChordOf`, `paneChordOf`, `paletteChordOf`, `settingsChordOf`, `slotsChordOf`, the inline matches of `useSettingsWindowChord` and `useRegionKeys`, and the terminal's `clear` key),
// and the recorded rows of `golden.test.ts` are what those answered. The router's own gate is applied first, as the router does: one guard for IME, `defaultPrevented` and AltGraph,
// and the phase rule that a capture phase and a late bubble phase take no key without Control or Command (F6 and Escape excepted).

export type GoldenKey = {
  readonly code: string;
  readonly key: string;
  readonly ctrlKey: boolean;
  readonly altKey: boolean;
  readonly shiftKey: boolean;
  readonly metaKey: boolean;
  readonly isComposing?: boolean | undefined;
  readonly keyCode?: number | undefined;
  readonly defaultPrevented?: boolean | undefined;
  readonly getModifierState?: ((key: string) => boolean) | undefined;
};

export type GoldenWindow = {
  readonly platform: Platform;
  /** The page is in the app's own window and not in a browser tab. */
  readonly nativeWindow: boolean;
  /** The keyboard focus is inside the bottom panel. */
  readonly inPanel: boolean;
};

export type GoldenRoute =
  | 'terminal-clear' | 'settings' | 'palette' | 'slots' | 'panel' | 'regions' | 'tabs' | 'settings-window' | 'slots-escape';

export type GoldenAnswer = Partial<Record<GoldenRoute, string>>;

const keymaps = new Map<string, Keymap>();

function keymapOf({ platform, nativeWindow }: GoldenWindow): Keymap {
  const key = `${platform}:${String(nativeWindow)}`;
  let keymap = keymaps.get(key);
  if (keymap === undefined) {
    keymap = createKeymap({ platform, nativeWindow });
    keymaps.set(key, keymap);
  }

  return keymap;
}

/** The command each route answers to this key in this window: only the routes that answer are present. */
export function drive(event: GoldenKey, window: GoldenWindow): GoldenAnswer {
  if (ignoresChord(event)) {
    return {};
  }

  const answer: { -readonly [Route in GoldenRoute]?: string } = {};
  const keymap = keymapOf(window);
  const modified = event.ctrlKey || event.metaKey;
  const late = event.key === 'F6' || event.key === 'Escape';
  const ask = (route: GoldenRoute, state?: { readonly inPanel?: boolean }): void => {
    const command = keymap.route(route, event, state)?.command;
    if (command !== undefined) {
      answer[route] = command;
    }
  };

  if (modified) {
    ask('terminal-clear');
    ask('settings');
    ask('palette');
    ask('slots');
    ask('panel', { inPanel: window.inPanel });
  }

  if (modified || late) {
    ask('regions');
    ask('tabs');
    ask('settings-window');
  }

  ask('slots-escape');
  return answer;
}

/** Whether an open palette keeps this key from the page behind it. */
export function blocks(event: GoldenKey, window: GoldenWindow): boolean {
  return !ignoresChord(event) && keymapOf(window).blocks(event);
}
