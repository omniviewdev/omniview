import type { TerminalModes } from './feed';

// What the Terminal tool needs of a terminal emulator, in the host's own words. The emulator itself (xterm.js, with its GPU renderer) is the one thing the tool loads lazily, when the first terminal is shown
// (`xtermEngine.ts`, the only file that imports it); everything else (`screen.ts`, the body) is written against this and tested against a fake. The emulator holds the SCREEN and the scrollback; the bytes
// come from a feed, and the user's input goes back to it.

/** The colours of the screen, as CSS colour strings, resolved from the theme's tokens (the body reads them; the emulator never names a token). */
export type EngineTheme = {
  readonly background: string;
  readonly foreground: string;
  readonly cursor: string;
  readonly cursorAccent: string;
  readonly selectionBackground: string;
  readonly selectionInactiveBackground: string;
  /** The sixteen colours of the palette: black, red, green, yellow, blue, magenta, cyan, white, then the same bright. */
  readonly palette: readonly string[];
};

/** What a paste is asked of: the text, and the mode of the emulator when it came (whether the program asked for bracketed paste). True: send it now. */
export type PasteGuard = (text: string, state: { readonly bracketed: boolean }) => boolean;

export type EngineAppearance = {
  readonly theme: EngineTheme;
  readonly fontFamily: string;
  /** In pixels. */
  readonly fontSize: number;
  /** A multiple of the font's own line height. */
  readonly lineHeight: number;
  readonly cursorStyle: 'block' | 'underline' | 'bar';
};

/** What the person's settings give the emulator besides its look (`setBehaviour`): the lines it keeps, whether its cursor blinks, and whether Option is the Meta key. */
export type EngineBehaviour = {
  /** Lines kept above the screen: a smaller number trims the oldest lines, a larger one keeps every line it has. */
  readonly scrollback: number;
  /** Whether the cursor blinks WHILE THE EMULATOR HAS THE FOCUS: a blink is a timer, and an emulator that has not the focus holds none. */
  readonly cursorBlink: boolean;
  /** Option is the Meta key (Option B sends ESC b) and types no character, on a Mac. */
  readonly optionIsMeta: boolean;
  /** The characters a double click stops at. Absent: the emulator's own. */
  readonly wordSeparators?: string | undefined;
};

export type EngineOptions = {
  readonly cols: number;
  readonly rows: number;
  /** Lines kept above the screen. */
  readonly scrollback: number;
  readonly appearance: EngineAppearance;
  /**
   * Whether the printed output is in the accessibility tree, for a person whose screen reader reads it: the emulator's `screenReaderMode`. It is off unless the person chose it: it costs work for each line the emulator
   * parses, and it puts a second copy of the visible rows in the document.
   */
  readonly screenReaderMode: boolean;
  /** The renderer the person chose. Default: `auto`. */
  readonly gpu?: GpuPolicy | undefined;
  /** Whether the cursor blinks while the emulator has the focus. Default: it does not (idle is zero timers). */
  readonly cursorBlink?: boolean | undefined;
  /** Option is the Meta key. Default: it is not. */
  readonly optionIsMeta?: boolean | undefined;
  /** The characters a double click stops at. Absent: the emulator's own. */
  readonly wordSeparators?: string | undefined;
  /**
   * The most matches a find highlights and counts: `FIND_LIMIT` when it is absent. The emulator's search counts from the oldest line down and stops at the limit, so a find that has more matches than this is `capped`, and
   * the matches nearest the bottom are the ones that are not counted. A test gives a small one.
   */
  readonly findLimit?: number | undefined;
};

/** The renderer: the DOM's own (`dom`) or the GPU's (`gpu`), which falls back to the first by itself when its context is lost. */
export type EngineRenderer = 'dom' | 'gpu';

/**
 * The renderer the person chose (`gpuAcceleration`, #697 step 4). `auto`: the GPU's while the terminal is shown, the DOM's for good after two failures (a lost context, an addon that could not be made). `on`: the GPU's without
 * that fall back: a failure is tried again at the next showing. `off`: the kill switch: the DOM's renderer for the life of the terminal, and no GPU addon made.
 */
export type GpuPolicy = 'auto' | 'on' | 'off';

/** The three switches of a find bar: how the query is read. */
export type FindOptions = {
  readonly caseSensitive: boolean;
  readonly regex: boolean;
  readonly wholeWord: boolean;
};

/**
 * Where a find stands, told to whoever listens (`Finder.onChange`) after each step and when the output changes under it. `index` is the 0-based position of the match the screen is on among the matches counted (-1 for none:
 * no match, no query, or the match is not among those counted); `count` is how many matches are counted; `capped` is true when there are more matches than the find highlights (`FIND_LIMIT`), so that the count is a floor.
 */
export type FindState = {
  readonly index: number;
  readonly count: number;
  readonly capped: boolean;
};

/**
 * A find over what the emulator holds: the screen and the scrollback, a replayed one included. Matches are highlighted, the current one is selected and scrolled to, and `onChange` tells where the find stands. A query that is
 * not a pattern (a regular expression that does not parse) throws nothing: it finds nothing.
 */
export type Finder = {
  /** The next match after the current one. A query that is not the one of the last call starts at the current match, so that the match stays while the query is typed (an incremental find). */
  readonly next: (query: string, options: FindOptions) => void;
  /** The match before the current one. */
  readonly previous: (query: string, options: FindOptions) => void;
  /** The highlights and the selected match are gone. */
  readonly clear: () => void;
  /** Returns what stops it. */
  readonly onChange: (listener: (state: FindState) => void) => () => void;
};

/** A link the pointer is on: its address, and where its first cell is, in the pixels of the viewport (the top left corner of the cell), for a tooltip. */
export type LinkHover = { readonly uri: string; readonly x: number; readonly y: number };

/** How long the pointer rests on a line before the host is asked about it (ms): a pointer that crosses lines asks about none of them. */
export const FILE_LINK_SETTLE_MS = 100;

/** What the host says a file link names: the real absolute path, whether it is a file or a directory, and the 1-based line and column the text gave (absent when it gave none). */
export type ResolvedFile = {
  readonly path: string;
  readonly kind: 'file' | 'dir';
  readonly line?: number | undefined;
  readonly col?: number | undefined;
  /** The directory the host was asked with (`''`: where the shell is now), kept so that an action on the link can say it to the host again. */
  readonly rowDirectory?: string | undefined;
};

/** A file link the pointer is on: what the host resolved, and where its first cell is in the pixels of the viewport, for a tooltip. */
export type FileLinkHover = ResolvedFile & { readonly x: number; readonly y: number };

/**
 * What the host does with the file links in the output (#696 step 4). The emulator finds the CANDIDATES (the matcher, over the logical line of the hovered row) and asks the host about them, and makes a link only for one the
 * host resolved: a file that is not there is no link, and nothing is underlined for it. It asks only while the modifier is held and only for the line the pointer is on, after a short settle, and never on the alternate screen.
 */
export type FileLinkHandler = {
  /** Whether the pointer event holds the platform's modifier (Command on a Mac, Control elsewhere). Candidates are looked at only while it does. */
  readonly held: (event: Pick<MouseEvent, 'metaKey' | 'ctrlKey'>) => boolean;
  /** What the candidates of one line name: `row` is the buffer row the logical line starts on (0 is the oldest row of the scrollback), `texts` the candidates as printed (at most 10). One answer for each, in order; `undefined` for a candidate that is no link. */
  readonly resolve: (
    row: number,
    texts: readonly string[],
  ) => Promise<ReadonlyArray<ResolvedFile | undefined>>;
  readonly hover: (hover: FileLinkHover | undefined) => void;
  readonly activate: (link: ResolvedFile, event: MouseEvent) => void;
};

/** The candidates of one line in view, for a person with no pointer: the buffer row the logical line starts on and its candidates as printed. */
export type FileCandidates = { readonly row: number; readonly texts: readonly string[] };

/**
 * What the host does with the links in the output: the web addresses the emulator finds in the text, and the hyperlinks a program writes (OSC 8, which the emulator offers for the schemes http and https only). The emulator
 * opens nothing itself and asks nothing: a click is given to `activate` as it came (the host tests the modifier, as VS Code and JetBrains ask for Command or Control, and the scheme), whichever kind of link it is on, and `hover`
 * tells where the pointer is on a link, and is told `undefined` when it leaves. The handler that is set when the pointer acts is the one that hears it, so a handler that was replaced hears nothing more, though the pointer was
 * on a link when it went.
 */
export type LinkHandler = {
  readonly activate: (uri: string, event: MouseEvent) => void;
  readonly hover: (hover: LinkHover | undefined) => void;
};

/**
 * A line of the buffer that the emulator keeps in step with the text: it moves up as the buffer scrolls, and is gone (`line` answers -1, `onDispose` is told) when its line is, which happens when the scrollback drops it,
 * when the buffer is cleared, and when the screen is reset. It costs the emulator a few bytes and no DOM.
 */
export type EngineMarker = {
  /** The line of the buffer the marker is on (0 is the oldest line the emulator holds), or -1 once it is gone. */
  readonly line: () => number;
  /** Tells `listener` once, when the marker is gone (at once, if it already is). Returns what stops it. */
  readonly onDispose: (listener: () => void) => () => void;
  readonly dispose: () => void;
};

/** Where the parse stands: a marker on the cursor's line, and the column the cursor is in. */
export type EngineMark = { readonly marker: EngineMarker; readonly column: number };

/** What `Engine.decorate` returns: a decoration is drawn beside its marker's line while the marker lives; `refresh` paints it again (its state changed). */
export type EngineDecoration = { readonly refresh: () => void; readonly dispose: () => void };

/** Where the screen's view is, in lines of the buffer: the top line it shows, how many it shows, and whether it is at the bottom (following the output). */
export type EngineViewport = {
  readonly top: number;
  readonly rows: number;
  readonly atBottom: boolean;
};

export type Engine = {
  /** Draws the screen inside `host`, which is laid out and visible when this is called. */
  readonly open: (host: HTMLElement) => void;
  /** The cells that fit in the host now, or `undefined` when it has no size (a host that is hidden or 0 px). */
  readonly measure: () => { readonly cols: number; readonly rows: number } | undefined;
  readonly resize: (cols: number, rows: number) => void;
  readonly size: () => { readonly cols: number; readonly rows: number };
  /** Parses bytes (or text) into the screen. `done` is called once they are parsed: what the screen's flow control counts. */
  readonly write: (data: Uint8Array | string, done?: () => void) => void;
  /**
   * What the emulator sends toward the shell: what the person typed, pasted or composed (`user` is true), and what the emulator says by itself (`user` is false): the answer to a query it parsed, a report of its focus. The
   * two must be told apart because the second is the answer of a program that may be long past (while a replay is applied it is dropped), and the first is the person's, which is never lost. Returns what stops it.
   */
  readonly onData: (listener: (data: string, user: boolean) => void) => () => void;
  /**
   * What the emulator sends toward the shell as raw bytes and not text: EVERY mouse report in the default encoding (mouse modes 9, 1000, 1002 and 1003 without SGR 1006 or urxvt 1015), because xterm sends those through its binary
   * event and not through `onData`; a coordinate above 95 is a byte above 127. Before this was heard every legacy mouse report was lost. The bytes are what the shell must read, one for each byte; `onData`'s string is UTF-8 text and
   * would turn each of them into two. Always the person's (a click), never an answer. Returns what stops it.
   */
  readonly onBinary: (listener: (bytes: Uint8Array) => void) => () => void;
  /** The selection changed. Returns what stops it. */
  readonly onSelection: (listener: () => void) => () => void;
  /**
   * Called for every key before the emulator processes it: `false` and the emulator ignores it (and neither handles nor stops it, so the window may), `true` and the emulator takes it. The handler may call
   * `preventDefault` for a key it handles itself.
   */
  readonly setKeys: (handler: (event: KeyboardEvent) => boolean) => void;
  /** New colours and font on the live emulator: nothing is created again. A find that is up is drawn again in the new colours, keeping its current match and where the screen is scrolled to. */
  readonly setAppearance: (appearance: EngineAppearance) => void;
  /** Whether typing reaches the feed. An ended terminal takes none. */
  readonly setInput: (on: boolean) => void;
  /** Turns the screen reader mode on or off on the live emulator (the window's choice changed): nothing is created again. */
  readonly setScreenReaderMode: (on: boolean) => void;
  /** Applies the person's scrollback, cursor blink and Option as Meta to the emulator that is there: no new emulator, and a larger scrollback keeps the lines it has. */
  readonly setBehaviour: (behaviour: EngineBehaviour) => void;
  /**
   * Switches the renderer. It answers once the new one is in place and never rejects: the GPU's code is a chunk of its own, and its cells are not the DOM's (it rounds the cell to whole device pixels), so
   * whoever asked measures the host again then.
   */
  readonly setRenderer: (renderer: EngineRenderer) => Promise<void>;
  /** Applies the renderer the person chose to the emulator that is there: `off` lets go of the GPU's addon at once and makes none again; `auto` or `on` makes it when the terminal is shown (now, if it is). No new emulator. */
  readonly setGpuPolicy: (policy: GpuPolicy) => void;
  /** What the emulator draws with now, and the failures it counted (lost contexts and addons that could not be made): `sticky` is the DOM's renderer for good after two of them with `auto`. */
  readonly rendererState: () => {
    readonly renderer: EngineRenderer;
    readonly failures: number;
    readonly sticky: boolean;
  };
  /** The name of the input and what it says to a person who cannot see the screen. */
  readonly describe: (label: string, descriptionId: string) => void;
  readonly focus: () => void;
  readonly hasFocus: () => boolean;
  readonly hasSelection: () => boolean;
  readonly selection: () => string;
  /** Clears the scrollback and the screen but for the line the cursor is on, as the shell's own `clear` leaves its prompt. */
  readonly clear: () => void;
  /** Selects the whole buffer (the screen and the scrollback). */
  readonly selectAll: () => void;
  /** The program rang the bell (BEL). Returns what stops listening. The host draws it: the emulator makes no sound. */
  readonly onBell: (listener: () => void) => () => void;
  /**
   * The find over what the emulator holds. The code that finds is loaded the first time this is asked for (a terminal nobody searches costs none of it), and every later call gives the same finder. It never rejects: a
   * code that cannot be loaded is a finder that finds nothing.
   */
  readonly find: () => Promise<Finder>;
  /** Whether the program in the terminal has the mouse (mouse reporting is on): a click then goes to the program and not to a selection. */
  readonly mouseReporting: () => boolean;
  /**
   * Pastes `text` as the person's own input, as a paste into the screen is: line breaks become carriage returns, and a program that asked for bracketed paste gets the text between its markers. This is the ONE paste path: the
   * browser's paste event and the menu's Paste end here, and so does a text the person confirmed. Unless `ask` is false the paste is first asked of the guard (`setPasteGuard`), which may hold it: a text the page itself
   * pastes (a command run again from the gutter) and a text the person confirmed are `ask: false`.
   */
  readonly paste: (text: string, options?: { readonly ask?: boolean | undefined }) => void;
  /** Sets what a paste is asked of before it is sent, or takes it away. The guard answers true to send now, and false when it holds the text (it sends it later, through `paste` with `ask: false`). */
  readonly setPasteGuard: (guard: PasteGuard | undefined) => void;
  /**
   * A selection was MADE by a drag that ended in this emulator: the mouse was pressed here with the main button, moved 2 px or more (a click is not a drag: zed#58970), and let go anywhere with text selected. Told with the selected
   * text. Never for a click, a double click, a selection made by the keyboard or one made by a program with the mouse.
   */
  readonly onSelectionEnd: (listener: (text: string) => void) => () => void;
  /**
   * Sets these attributes on the element that takes the keys (and removes those an earlier call set that are not in these): the context menu's host reads its trigger's attributes, and its keyboard path works only when the
   * trigger is that element, because the emulator's input is an editor to it.
   */
  readonly decorateInput: (attributes: Readonly<Record<string, string>>) => void;
  /**
   * The links in the output are given to `handler` (an address becomes a link the pointer can hover and click, and so does a hyperlink a program writes); `undefined` makes the printed addresses no links, and a click on a hyperlink
   * then does nothing. The emulator's own way of opening a link (a question, then a window) is never used, with a handler or without.
   */
  readonly setLinks: (handler: LinkHandler | undefined) => void;
  /** The file links of the output are asked of `handler` (see `FileLinkHandler`); `undefined` makes none. */
  readonly setFileLinks: (handler: FileLinkHandler | undefined) => void;
  /** The candidates of the logical lines in view, newest line first, at most 20 lines and 40 candidates in all: what a person with no pointer asks the host about (nothing on the alternate screen). */
  readonly fileCandidatesInView: () => readonly FileCandidates[];
  /**
   * The targets of the links in view, for a person with no pointer (#696 step 1): the web addresses printed in the rows on screen and the targets of the hyperlinks a program wrote there (OSC 8), in reading order, each once, at most
   * 50, and for a hyperlink its target and never its text. Only what a click on the link would open: another scheme is not listed. Nothing on the alternate screen for what the main screen holds, and the other way round.
   */
  readonly viewLinks: () => readonly string[];
  /**
   * A marker on the cursor's line, for the place the parse stands. It is right only INSIDE the callback of a write (`write`'s `done`), which runs when the bytes before it are parsed: a marker made while a write is still
   * waiting reads the line the cursor was on before it (xterm.js #5214). Nothing on the alternate screen (`undefined`: a program that has the whole screen has no command lines, and a marker made there is the other buffer's),
   * and nothing once the emulator is disposed.
   */
  readonly mark: () => EngineMark | undefined;
  /**
   * Draws a decoration in the gutter beside the line of `marker` (the column left of the first cell): `paint` gets its element, when the emulator draws it and again whenever it is drawn anew, and fills it. A decoration is a
   * DOM node of the emulator's for as long as its marker lives, so the caller caps them. The screen hides them while a program has the alternate screen up. `undefined` for a marker that is gone.
   */
  readonly decorate: (
    marker: EngineMarker,
    paint: (element: HTMLElement) => void,
  ) => EngineDecoration | undefined;
  /** The line of the buffer the cursor is on and its column, now (which, while a write waits, is not where the parse of the bytes after it will leave it). */
  readonly cursor: () => { readonly line: number; readonly column: number };
  readonly viewport: () => EngineViewport;
  /** The text of the lines `[from, to)` of the buffer: a wrapped line is joined to its continuation, the end of a line is trimmed, lines are joined with a line feed. Empty for a range with no line. `columns` cuts, in terminal cells (a wide character is two), the first row from a column and the last row at a column. */
  readonly lines: (
    from: number,
    to: number,
    columns?: { readonly from?: number; readonly to?: number },
  ) => string;
  /** Selects the lines `[from, to)` whole. */
  readonly selectLines: (from: number, to: number) => void;
  /** Scrolls so that `line` is the top of the view (as far as the buffer allows). */
  readonly scrollTo: (line: number) => void;
  readonly scrollToBottom: () => void;
  /** Whether a program has the alternate screen up. */
  readonly alternate: () => boolean;
  readonly dispose: () => void;
};

/** Makes an emulator. Loading the emulator's code is the one asynchronous step: the factory it answers with is synchronous. */
export type EngineLoader = () => Promise<(options: EngineOptions) => Engine>;

/** A full reset (RIS), in band: the first thing a replay writes, so that the emulator parses it in order with the bytes after it. */
export const FULL_RESET = '\u001bc';

/** The most matches a find highlights and counts: VS Code's value (the search addon's own is 1,000). */
export const FIND_LIMIT = 20_000;

/**
 * The two sequences that make a fresh emulator draw its cursor: a switch to the alternate screen and straight back. xterm 6.0.0 draws no cursor (not the hollow one of a terminal without the focus either) until its first
 * focus, its first key or a switch of screen, and an emulator that is only written to, as a replay writes it, is none of them: a restored terminal would show no cursor until the person typed. The bounce clears nothing of the
 * normal screen or its scrollback. It is written right after the reset, on the empty screen and at the start of the replay's bytes, where nothing is cut: written between the replay and the live output it would break an escape
 * sequence that the host's cut falls inside (a cut is the end of a read, not the end of a sequence). It is for bytes that start on the normal screen: the switch to the alternate screen draws the cursor itself, and a bounce
 * there would take the emulator off the screen it is on.
 */
export const CURSOR_INIT = '\u001b[?47h\u001b[?47l';

/** The sequences that switch on the mouse encodings the host reports by number: the default one (0, X10) needs none; 1 is UTF-8, 2 SGR and 3 urxvt. */
const MOUSE_ENCODINGS = ['', '\u001b[?1005h', '\u001b[?1006h', '\u001b[?1015h'];

/**
 * The escape sequences that put a fresh emulator in the modes a terminal's bytes were written under (T2-go 2.4 rule 4): the alternate screen first (the keyboard protocol's flags are a stack of each screen), the mouse (the
 * tracking bits, the smallest first, and then the encoding), bracketed paste, application cursor keys, focus events, a hidden cursor, and one push of the keyboard protocol for each flag, the bottom of the stack first. The
 * emulator sends a focus report when focus events are switched on, as it does for a query: whoever writes this mutes what the emulator says.
 */
export function modesPrologue(modes: TerminalModes): string {
  let text = modes.altScreen ? '\u001b[?1049h' : '';
  text += (modes.mouseTracking & 1) === 0 ? '' : '\u001b[?1000h';
  text += (modes.mouseTracking & 2) === 0 ? '' : '\u001b[?1002h';
  text += (modes.mouseTracking & 4) === 0 ? '' : '\u001b[?1003h';
  text += MOUSE_ENCODINGS[modes.mouseEncoding] ?? '';
  text += modes.bracketedPaste ? '\u001b[?2004h' : '';
  text += modes.applicationCursor ? '\u001b[?1h' : '';
  text += modes.focusEvents ? '\u001b[?1004h' : '';
  text += modes.cursorHidden ? '\u001b[?25l' : '';
  for (const flag of modes.kittyKeyboard) {
    text += `\u001b[>${String(flag)}u`;
  }

  return text;
}
