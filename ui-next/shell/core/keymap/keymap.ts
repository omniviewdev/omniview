import {
  isHostChord,
  isOwnersChord,
  isReservedChord,
  parseChord,
  physicalChord,
  resolveChord,
  type KeyEventLike,
  type Platform,
} from '../chords';
import { DEFAULT_ROWS } from './defaults';

// The keymap: what a key means in the window. A binding is `{ chord, command, context }`; the router (`../../chords/router.ts`) asks it, once for each key it takes, and runs what it answers. The router
// keeps what it had: its four DOM phases, its priority (terminal clear beats the palette; a panel session owns Close before the tab strip), its one guard (`ignoresChord`: the only IME, `defaultPrevented` and
// AltGraph check) and its one listener for each phase. Each route's handler asks this keymap for the contexts of its route instead of matching a literal.
//
// Where the bindings come from. The host's defaults are the rows of a built-in scheme (`./schemes.ts`: `internal/keymap/schemes/<id>.json`, which the native menu's Go code embeds and this module imports); the root
// scheme's rows are `./defaults.ts`. A person's choices are the settings category `keymap` (`internal/settings/keymap.go`), read and written by the window's store (`../../chords/bindings.ts`): the active scheme, the
// schemes they made over a built-in one (each with the chords it chose for host commands, or none) and the chords of the actions they accepted. A choice for a command replaces every default row of that command (its
// alternates and its other platform's rows too) and keeps their contexts unless it names its own; a command with no default row is `global`.
//
// What a person can bind. A host command is any command the palette registers (`plugins/host/palette/palette.ts`); to make a new command bindable, give it a palette id. Add a row to a built-in scheme (`internal/keymap/schemes/`) only if it
// has a default chord. Commands a plugin contributes and extension command offers are not bindable. A host command takes any chord of the SDK's grammar that no overlapping binding holds and that is
// not one the host keeps for editing, browsers, the platform and navigation (`isOwnersChord`): the host's own defaults are not reserved against the person. An action keeps the rule of the SDK and of
// the action plan: it takes no chord that `isReservedChord` holds, and a plugin's suggestion does nothing until the person accepts it.
//
// Contexts are a closed set; there is no expression language. Two bindings conflict when their chords are the same physical chord on either platform (`resolveChord`) and their contexts overlap:
//
//                 global  list  detail  panel  terminal  editor  palette  tabs  settings
//   global          x      x      x      x       x         x       x      x       x
//   list            x      x      .      .       x         x       .      .       .
//   detail          x      .      x      .       x         x       .      .       .
//   panel           x      .      .      x       x         x       .      .       .
//   terminal        x      x      x      x       x         x       x      x       x
//   editor          x      x      x      x       x         x       x      x       x
//   palette         x      .      .      .       x         x       x      .       .
//   tabs            x      .      .      .       x         x       .      x       .
//   settings        x      .      .      .       x         x       .      .       x
//
// Two different specific contexts do not overlap, so the same chord may be a panel's and the tab strip's (Close: the panel's session first). A terminal and an editor take every key, so a binding in
// either overlaps every context, except for a chord the SDK reserves: those chords stay the window's wherever the focus is, and they overlap nothing there (Command K clears a terminal that has the
// focus and opens Search elsewhere, by design). The terminal's and the editor's own key handlers (`panel/terminal/keys.ts`, `CodeEditor/runChord.ts`, `TextArea`, `LogView`) stay what they are.
//
// One lookup for a key. The bindings are indexed by their physical chord on the window's platform, so a key is one `Map` read however many bindings there are (and a second one for the few rows that read
// the character a key made); a route then picks the binding of its contexts. Nothing scans the bindings but a conflict check, which a person's edit asks for. The last key's answer is kept by the key, the
// character and the modifiers, and by nothing else, so a held key and the routes that ask about one press cost one lookup. The router asks first whether the key is bound at all (`binds`): a key that no binding
// is, with or without Control or Command, ends there, and a chord a person bound without either is a chord of the window like any other, with one rule: a text entry (the router's `WIDGET`: a field, a terminal, an editor, the palette's input) takes every key but a host chord, so a chord with no modifier runs its command only where nothing is typed, and is a character where something is.
//
// The keydown listeners that stay, because they are gestures and widgets and not chords: `ui-next/shell/panel/panes/sash.ts`, `packages/kit/src/splitter/splitter.ts` and `shell/stripDrag.ts` (Escape during a drag);
// `panel/terminal/gutter/useCommandGutter.tsx`, `terminal/links/useTerminalLinks.tsx` and `terminal/links/fileProvider.ts` (the terminal); `ui-next/consent/ActionConfirm.tsx` (the consent window,
// its own app); in the kit, `CodeEditor/presentation.ts` and `runtime.ts`, `DataTable/resize.ts` (two), `HoverCard/controller.ts`, `Matrix/MarkDetails.tsx`, `Menu/controller.ts`,
// `Sortable/sortable.ts` (two) and `TooltipHost/controller.ts`.

export type Context =
  | 'global'
  | 'list'
  | 'detail'
  | 'panel'
  | 'terminal'
  | 'editor'
  | 'palette'
  | 'tabs'
  | 'settings';

export const CONTEXTS: readonly Context[] = [
  'global',
  'list',
  'detail',
  'panel',
  'terminal',
  'editor',
  'palette',
  'tabs',
  'settings',
];

/** A chord that runs a command in a context. */
export type Binding = {
  readonly chord: string;
  readonly command: string;
  readonly context: Context;
};

/** A row of a built-in scheme file: a binding, and where it applies (see the header of `internal/keymap/keymap.go`). */
export type DefaultRow = Binding & {
  readonly platform?: Platform;
  readonly window?: 'app' | 'browser';
  readonly alternate?: true;
  readonly match?: 'character';
  readonly menu?: Readonly<Partial<Record<'mac' | 'windows' | 'linux', 'accelerator' | 'text'>>>;
  readonly menuOnly?: true;
};

/** The chord of an action a person accepted. The keymap holds it as a binding in each of the contexts the action runs in; what the command names is the store's to say. */
export type ActionBinding = {
  readonly command: string;
  readonly chord: string;
  readonly contexts: readonly Context[];
};

/** What a person chose for a host command. */
export type CommandChoice = {
  readonly chords: readonly string[];
  readonly contexts?: readonly Context[] | undefined;
};

export type KeymapInput = {
  readonly platform: Platform;
  /** The page is in the app's own window and not in a browser tab. */
  readonly nativeWindow: boolean;
  readonly defaults?: readonly DefaultRow[];
  /** What a person's scheme chose for host commands: the chords that run it (none leaves it unbound) and, if it says, where. A command that is absent is as the defaults have it. */
  readonly commands?: ReadonlyMap<string, CommandChoice>;
  readonly actions?: readonly ActionBinding[];
};

export type ChordOptions = {
  /** The platform to write the chord for. Default: the keymap's own. */
  readonly platform?: Platform;
  /** Whether the chord is for the app's own window, or for a browser tab, which keeps the native chord for itself and answers the alternate. Default: the keymap's own. */
  readonly native?: boolean;
  /** Includes a row that only the native menu answers (Close Window). */
  readonly menu?: boolean;
};

export type RouteName =
  | 'terminal-clear'
  | 'settings'
  | 'palette'
  | 'slots'
  | 'panel'
  | 'regions'
  | 'tabs'
  | 'settings-window'
  | 'slots-escape'
  | 'zoom'
  | 'actions';

/** What a route needs to know about the window to say which contexts are its own. */
export type RouteState = {
  /** The keyboard focus is inside the bottom panel. */
  readonly inPanel?: boolean;
  /** The palette is open. */
  readonly open?: boolean;
};

type Routed = Exclude<RouteName, 'actions'>;

/** The one definition of the page's search key: what `isPageSearchKey` recognises and what a search field's hint draws (`usePageSearchKeys`). */
export const PAGE_SEARCH_KEY = '/';

/**
 * The page's search key: `/` with no Ctrl, Alt or Meta, outside an input method's composition. Shift is not asked about: German, Spanish, Italian and Nordic layouts type `/` with it (Shift+7). It is a fixed key of the shell, not a row of the scheme: the plugin SDK reserves a fixed list of chords for the host (`isHostChord`) and `/` is not on it, so a scheme row for it is refused.
 * It cannot be rebound and is not listed in Keyboard settings. The `regions` route handles it (`useRegionKeys.ts`), and only where the page on screen has a search field to go to.
 */
export const isPageSearchKey = (event: KeyEventLike): boolean =>
  event.key === PAGE_SEARCH_KEY &&
  !event.ctrlKey &&
  !event.altKey &&
  !event.metaKey &&
  !event.isComposing;

const PANE = ['left', 'right', 'up', 'down', 'next', 'previous'].map(
  (move) => `host.panel.pane.${move}`,
);
const JUMPS = [1, 2, 3, 4, 5, 6, 7, 8].map((n) => `host.tab.jump.${String(n)}`);

// The contexts a route asks in are arrays made once: a key is asked about by up to ten routes, and none of them makes an array or a function to do it.
const GLOBAL: readonly Context[] = ['global'];
const TERMINAL: readonly Context[] = ['terminal'];
const PALETTE: readonly Context[] = ['palette'];
const PANEL: readonly Context[] = ['panel', 'global'];
const TABS: readonly Context[] = ['tabs'];
const SETTINGS: readonly Context[] = ['settings'];
const NO_STATE: RouteState = Object.freeze({});

type RouteTable = {
  readonly commands: ReadonlySet<string>;
  /** `commands.has`, made once. */
  readonly accepts: (command: string) => boolean;
  readonly contexts: (state: RouteState) => readonly Context[];
};

function tableOf(
  commands: readonly string[],
  contexts: (state: RouteState) => readonly Context[],
): RouteTable {
  const held = new Set(commands);
  return { commands: held, accepts: (command) => held.has(command), contexts };
}

/** The commands each route runs, and the contexts it asks in, in the order it asks. */
export const ROUTES: Readonly<Record<Routed, RouteTable>> = {
  'terminal-clear': tableOf(['host.terminal.clear'], () => TERMINAL),
  settings: tableOf(['host.settings.open'], () => GLOBAL),
  zoom: tableOf(['host.view.zoomIn'], () => GLOBAL),
  palette: tableOf(['host.search'], ({ open }) => (open === true ? PALETTE : GLOBAL)),
  slots: tableOf(['host.extensions.slots'], () => GLOBAL),
  panel: tableOf(
    [
      'host.panel.toggle',
      'host.panel.maximize',
      'host.panel.session.close',
      'host.sidebar.toggle',
      'host.terminal.new',
      ...PANE,
    ],
    ({ inPanel }) => (inPanel === true ? PANEL : GLOBAL),
  ),
  regions: tableOf(
    ['host.region.next', 'host.region.previous', 'host.region.escape'],
    () => GLOBAL,
  ),
  tabs: tableOf(
    [
      'host.tab.new',
      'host.tab.close',
      'host.tab.reopen',
      'host.tab.next',
      'host.tab.previous',
      'host.tab.last',
      'host.tab.back',
      'host.tab.forward',
      ...JUMPS,
    ],
    () => TABS,
  ),
  'settings-window': tableOf(['host.settings.close'], () => SETTINGS),
  'slots-escape': tableOf(['host.extensions.slots.hide'], () => GLOBAL),
};

/** The commands a route of its own runs: what the `actions` route leaves to them. */
const ROUTED: ReadonlySet<string> = new Set(
  Object.values(ROUTES).flatMap((route) => [...route.commands]),
);

/** Whether a command has a route of its own, and so is not the generic route's. */
export const isRouted = (command: string): boolean => ROUTED.has(command);

const BLOCKING = new Set(['host.panel.toggle', 'host.panel.maximize', 'host.sidebar.toggle']);
const blocking = (command: string): boolean => BLOCKING.has(command);

type Entry = Binding & {
  readonly platform?: Platform | undefined;
  readonly window?: 'app' | 'browser' | undefined;
  readonly alternate?: true | undefined;
  readonly match?: 'character' | undefined;
  readonly menuOnly?: true | undefined;
};

export type Keymap = {
  readonly platform: Platform;
  readonly nativeWindow: boolean;
  /** The binding this key has in the first of these contexts that has one for it, among the commands asked for. One indexed read. */
  readonly find: (
    event: KeyEventLike,
    contexts: readonly Context[],
    commands?: (command: string) => boolean,
  ) => Binding | undefined;
  /** What a route answers to this key: its command, or `undefined`. */
  readonly route: (name: Routed, event: KeyEventLike, state?: RouteState) => Binding | undefined;
  /** Whether any binding of the window, in any context, is this key: a key that nothing binds is not the router's to look at. */
  readonly binds: (event: KeyEventLike) => boolean;
  /** Whether an open palette keeps this key from the page behind it: the tab chords, the panel's toggle and maximize, and the sidebar's toggle. */
  readonly blocks: (event: KeyEventLike) => boolean;
  /** The chord to show for a command, in the SDK's notation, or `undefined` when it has none. */
  readonly chordOf: (command: string, options?: ChordOptions) => string | undefined;
  /** The same for the default rows alone, whatever a person chose. */
  readonly defaultChordOf: (command: string, options?: ChordOptions) => string | undefined;
  /** The contexts a command runs in: those of its default rows, and `global` for a command that has none. */
  readonly contextsOf: (command: string) => readonly Context[];
  /** The binding another command holds that this chord would collide with, if any. */
  readonly conflict: (
    command: string,
    contexts: readonly Context[],
    chord: string,
  ) => Binding | undefined;
  /** What a person's choice of a chord for a host command or an action comes to: what refuses it, or nothing. */
  readonly validate: (
    command: string,
    contexts: readonly Context[],
    chord: string,
    kind: 'command' | 'action',
  ) => 'invalid' | 'reserved' | 'collision' | undefined;
  /** Every binding the window holds, for a list of them. */
  readonly bindings: () => readonly Binding[];
  /**
   * The chords that are the application's in a code editor too: those of its own commands that run wherever the focus is (`global`, `tabs`, `palette`) and that neither type nor edit there (`leavesEditors`). An accepted action runs
   * from no editor and takes nothing from it.
   */
  readonly editorChords: () => readonly string[];
  /** Whether this press is one of `editorChords`. */
  readonly takesFromEditor: (event: KeyEventLike) => boolean;
  /** Whether a field of one line leaves this key to the application: Back and Forward, on a key that types, moves and deletes nothing there. */
  readonly takesFromField: (event: KeyEventLike) => boolean;
};

/** Whether a chord bound in one context can be pressed where a chord bound in another is: the table in the header. */
export function overlaps(a: Context, b: Context, chord: string): boolean {
  if (a === b) {
    return true;
  }

  if (a === 'terminal' || a === 'editor' || b === 'terminal' || b === 'editor') {
    return !isHostChord(chord);
  }

  return a === 'global' || b === 'global';
}

const PLATFORMS: readonly Platform[] = ['mac', 'other'];
/** The contexts whose commands run wherever the focus is. */
const EVERYWHERE: readonly Context[] = ['global', 'tabs', 'palette'];
/**
 * Whether a chord bound to the application is the application's in a code editor too. It is one that types nothing and edits nothing there: Command (Control where that is the platform's), Control with Alt, or a chord the host
 * reserves with a modifier. Command with a bracket indents, a Mac's Control alone is the text's editing keys (Control D deletes), and Alt alone types characters (Alt L is `@` on a German keyboard): those stay the editor's.
 */
const leavesEditors = (chord: string, platform: Platform): boolean =>
  chord !== 'Mod+[' && chord !== 'Mod+]' && isCommandKey(chord, platform);

/** The keys that move the caret or change the text whatever is held with them. */
const TEXT_KEY = /\+(?:Arrow\w+|Home|End|Page\w+|Backspace|Delete|Insert|Enter|Space)$/;
/** A field of one line has nothing to indent, and a list opens with the cursor in one: Back and Forward go from there. */
const leavesFields = ({ command, chord }: Entry, platform: Platform): boolean =>
  (command === 'host.tab.back' || command === 'host.tab.forward') &&
  isCommandKey(chord, platform) &&
  !TEXT_KEY.test(chord);

function isCommandKey(chord: string, platform: Platform): boolean {
  const parts = new Set(chord.split('+').slice(0, -1));
  if (
    parts.has('Mod') ||
    parts.has('Meta') ||
    (parts.has('Control') && (parts.has('Alt') || platform !== 'mac'))
  ) {
    return true;
  }

  return parts.has('Control') && isHostChord(chord);
}

const EMPTY: readonly Entry[] = Object.freeze([]);

function entriesOf(input: KeymapInput): {
  readonly entries: readonly Entry[];
  readonly defaults: ReadonlyMap<string, readonly Entry[]>;
} {
  const rows: readonly DefaultRow[] = input.defaults ?? DEFAULT_ROWS;
  const defaults = new Map<string, Entry[]>();
  for (const row of rows) {
    const held = defaults.get(row.command);
    if (held === undefined) {
      defaults.set(row.command, [row]);
    } else {
      held.push(row);
    }
  }

  const entries: Entry[] = [];
  for (const [command, choice] of input.commands ?? []) {
    const contexts = new Set(
      choice.contexts ??
        (defaults.get(command) ?? [{ context: 'global' as const }]).map(({ context }) => context),
    );
    for (const chord of choice.chords) {
      for (const context of contexts) {
        entries.push({ chord, command, context });
      }
    }
  }

  for (const { command, chord, contexts } of input.actions ?? []) {
    for (const context of contexts) {
      entries.push({ chord, command, context });
    }
  }

  // What a person bound to a key stays theirs when the host has a use for that key later. An action is asked after the tabs, so there the host's row would win.
  const actions = new Set((input.actions ?? []).map(({ command }) => command));
  const taken = (row: Entry): boolean =>
    entries.some(
      ({ chord, command, context }) =>
        resolveChord(chord, input.platform) === resolveChord(row.chord, input.platform) &&
        (overlaps(row.context, context, chord) || (actions.has(command) && row.context === 'tabs')),
    );
  const kept = [...defaults]
    .filter(([command]) => !(input.commands?.has(command) ?? false))
    .flatMap(([, held]) => held.filter((row) => !taken(row)));
  return { entries: [...kept, ...entries], defaults };
}

/** The chord a row list shows: in the app's window the first native one, and in a browser tab the first alternate, each falling back to the other kind. */
function pick(
  rows: readonly Entry[],
  platform: Platform,
  native: boolean,
  menu: boolean,
): string | undefined {
  const fits = rows.filter(
    (row) => (row.platform ?? platform) === platform && (menu || row.menuOnly !== true),
  );
  const natives = fits.filter(
    (row) =>
      row.alternate !== true && (row.window === undefined || (row.window === 'app') === native),
  );
  const alternates = fits.filter((row) => row.alternate === true);
  return (native ? (natives[0] ?? alternates[0]) : (alternates[0] ?? natives[0]))?.chord;
}

export function createKeymap(input: KeymapInput): Keymap {
  const { platform, nativeWindow } = input;
  const { entries, defaults } = entriesOf(input);
  const byCommand = new Map<string, Entry[]>();
  const physical = new Map<string, Entry[]>();
  const character = new Map<string, Entry[]>();
  const add = (map: Map<string, Entry[]>, key: string, entry: Entry): void => {
    const held = map.get(key);
    if (held === undefined) {
      map.set(key, [entry]);
    } else {
      held.push(entry);
    }
  };

  const actions = new Set((input.actions ?? []).map(({ command }) => command));
  const inEditors = new Set<Entry>();
  const inFields = new Set<Entry>();
  for (const entry of entries) {
    add(byCommand, entry.command, entry);
    const resolved = resolveChord(entry.chord, platform);
    if (
      resolved === undefined ||
      entry.menuOnly === true ||
      (entry.platform ?? platform) !== platform ||
      (entry.window !== undefined && (entry.window === 'app') !== nativeWindow)
    ) {
      continue;
    }

    add(entry.match === 'character' ? character : physical, resolved, entry);
    if (
      EVERYWHERE.includes(entry.context) &&
      leavesEditors(entry.chord, platform) &&
      !actions.has(entry.command)
    ) {
      inEditors.add(entry);
    }

    if (leavesFields(entry, platform)) {
      inFields.add(entry);
    }
  }

  // What a key is depends on its physical key, the character it made and its modifiers, and on nothing else, so the last answer is kept by those: the several routes that ask about one press, and
  // a key held down, cost one lookup, and no event (with its target and the tree under it) is kept alive.
  let lastCode: string | undefined;
  let lastKey: string | undefined;
  let lastModifiers = -1;
  let hits: readonly Entry[] = EMPTY;
  const lookup = (event: KeyEventLike): readonly Entry[] => {
    const modifiers =
      (event.ctrlKey ? 1 : 0) |
      (event.altKey ? 2 : 0) |
      (event.shiftKey ? 4 : 0) |
      (event.metaKey ? 8 : 0);
    if (event.code !== lastCode || event.key !== lastKey || modifiers !== lastModifiers) {
      lastCode = event.code;
      lastKey = event.key;
      lastModifiers = modifiers;
      const chord = physicalChord(event);
      const held = chord === undefined ? undefined : physical.get(chord);
      const letter = character.size === 0 ? undefined : physicalChord(event, true);
      const read = letter === undefined ? undefined : character.get(letter);
      hits = held === undefined ? (read ?? EMPTY) : read === undefined ? held : [...held, ...read];
    }

    return hits;
  };

  const find: Keymap['find'] = (event, contexts, accepts) => {
    const found = lookup(event);
    for (const context of contexts) {
      for (const hit of found) {
        if (hit.context === context && (accepts === undefined || accepts(hit.command))) {
          return hit;
        }
      }
    }

    return undefined;
  };

  const contextsOf = (command: string): readonly Context[] => {
    const chosen = input.commands?.get(command)?.contexts;
    if (chosen !== undefined) {
      return chosen;
    }

    const rows = defaults.get(command);
    return rows === undefined ? ['global'] : [...new Set(rows.map((row) => row.context))];
  };

  const conflict: Keymap['conflict'] = (command, contexts, chord) => {
    for (const other of entries) {
      if (other.command === command) {
        continue;
      }

      for (const system of PLATFORMS) {
        if ((other.platform ?? system) !== system) {
          continue;
        }

        const mine = resolveChord(chord, system);
        if (
          mine !== undefined &&
          mine === resolveChord(other.chord, system) &&
          contexts.some((context) => overlaps(context, other.context, chord))
        ) {
          return other;
        }
      }
    }

    return undefined;
  };

  return {
    platform,
    nativeWindow,
    find,
    route: (name, event, state = NO_STATE) => {
      const route = ROUTES[name];
      return find(event, route.contexts(state), route.accepts);
    },
    binds: (event) => lookup(event).length > 0,
    blocks: (event) =>
      find(event, TABS, ROUTES.tabs.accepts) !== undefined ||
      find(event, GLOBAL, blocking) !== undefined,
    chordOf: (command, options = {}) =>
      pick(
        byCommand.get(command) ?? EMPTY,
        options.platform ?? platform,
        options.native ?? nativeWindow,
        options.menu === true,
      ),
    defaultChordOf: (command, options = {}) =>
      pick(
        defaults.get(command) ?? EMPTY,
        options.platform ?? platform,
        options.native ?? nativeWindow,
        options.menu === true,
      ),
    contextsOf,
    conflict,
    editorChords: () => [...new Set([...inEditors].map(({ chord }) => chord))],
    takesFromEditor: (event) => lookup(event).some((hit) => inEditors.has(hit)),
    takesFromField: (event) => lookup(event).some((hit) => inFields.has(hit)),
    validate: (command, contexts, chord, kind) => {
      if (parseChord(chord) === undefined) {
        return 'invalid';
      }

      if (kind === 'action' ? isReservedChord(chord) : isOwnersChord(chord, platform)) {
        return 'reserved';
      }

      return conflict(command, contexts, chord) === undefined ? undefined : 'collision';
    },
    bindings: () => entries,
  };
}

let standard: { readonly key: string; readonly keymap: Keymap } | undefined;

/** The keymap with nothing chosen on top of the defaults, for a platform and a kind of window. */
export function defaultKeymap(platform: Platform, nativeWindow: boolean): Keymap {
  const key = `${platform}:${String(nativeWindow)}`;
  if (standard?.key !== key) {
    standard = { key, keymap: createKeymap({ platform, nativeWindow }) };
  }

  return standard.keymap;
}
