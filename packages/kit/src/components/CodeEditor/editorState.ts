import type { VisualRef } from '../../shared/visualRef';

/** `text` is plain text: no syntax and no schema, for a statement or a note that is no markup. */
export type EditorLanguage = 'yaml' | 'json' | 'text';

/** The colours a language may ask for, by role: the syntax tokens of the theme (`--ov-syntax-*`). A language names a role and never a colour, so it follows every theme. */
export type EditorSyntaxRole =
  | 'keyword'
  | 'string'
  | 'number'
  | 'comment'
  | 'type'
  | 'variable'
  | 'key'
  | 'operator'
  | 'annotation'
  | 'function';

/** A token of one line: the units it covers (UTF-16, from `start` up to `end`, counted in the line) and its name, which the language lists in `tokens`. The units no token covers are plain text. */
export type EditorToken = { readonly start: number; readonly end: number; readonly token: string };

/** What a tokenizer says of one line: its tokens, and the state the next line starts in. */
export type EditorLineTokens<State> = {
  readonly tokens: readonly EditorToken[];
  readonly end: State;
};

/**
 * Reads a language one line at a time, as the editor does. A state is a value that the tokenizer never changes: it is what a line leaves to the next (an open comment, a clause). The editor stops reading the lines after an edit as soon as one
 * ends in the state it ended in before, so `same` should say that two states that mean the same are the same.
 */
export type EditorTokenizer<State = unknown> = {
  /** The state the text starts in. */
  readonly start: State;
  /** The tokens of `line` (it holds no line break), which starts in `state`. */
  tokenize(line: string, state: State): EditorLineTokens<State>;
  /** Whether two states mean the same. Default: they are the same value. */
  same?(a: State, b: State): boolean;
};

/** What a completion item stands for. The editor draws the icon of its kind, unless the item has a `glyph`. */
export type EditorCompletionKind =
  | 'keyword'
  | 'function'
  | 'method'
  | 'class'
  | 'type'
  | 'property'
  | 'field'
  | 'variable'
  | 'constant'
  | 'snippet';

/** One thing the caller offers at the caret: what is shown, and what it puts in the text. */
export type EditorCompletionItem = {
  /** The word the list shows and the person's typing is matched against (unless `filter` says another). */
  readonly label: string;
  /** Muted, beside the label. */
  readonly detail?: string | undefined;
  /** Muted, at the end of the row: a number, a name. */
  readonly description?: string | undefined;
  readonly kind: EditorCompletionKind;
  /** The text that takes the place of `start` to `end`. With `snippet`, `$1`, `${1:name}` and `$0` are the places the caret visits. */
  readonly insert: string;
  readonly snippet?: boolean | undefined;
  /** Open the list again once the item is taken, for what is offered after it (a word that is followed by a name). */
  readonly retrigger?: boolean | undefined;
  /** What the typing is matched against, when it is not the label. */
  readonly filter?: string | undefined;
  /** The units of the text that the item takes the place of, as offsets of UTF-16 units. They hold the caret, lie in one line, and `start` is where the word being typed begins. */
  readonly start: number;
  readonly end: number;
  /** The glyph of the row in place of the icon of its kind: the resolved visual of `visual` or `type` in the window's visual source, else `fallback`. */
  readonly glyph?: VisualRef | undefined;
};

/** Where the person is: the whole text and the caret. */
export type EditorCompletionRequest = {
  readonly text: string;
  /** The caret, as an offset of UTF-16 units into `text`. */
  readonly offset: number;
  /** The character whose typing opened the list. None when the person asked for it (Control and Space) or typed a word. */
  readonly trigger?: string | undefined;
};

/** What the caller offers at the caret, in the order it should be listed. It is called for each request: answer from what is in memory. */
export type EditorCompletion = (
  request: EditorCompletionRequest,
) => readonly EditorCompletionItem[] | PromiseLike<readonly EditorCompletionItem[]>;

/**
 * A language the caller defines: how it is read (the tokenizer), how each token is coloured (a role of the theme, in every theme), and the few facts the editor needs to edit it (comments, brackets, the characters that open the list). The kit
 * knows no language: it registers this one, once for the window, the first time an editor is given it, and the editor never reads it again. Completion is the caller's too (`completion`), since what it offers is a view of what is in memory now.
 */
export type EditorLanguageDefinition = {
  /** Window-wide ID, matching `[a-z][a-z0-9-]*`. Prefix it with your plugin name. Reserved: `yaml`, `json`, `text`, `plaintext`. The first definition wins. */
  readonly id: string;
  readonly tokenizer: EditorTokenizer;
  /** What each token the tokenizer names is drawn as. A token that is not listed is plain text. */
  readonly tokens: Readonly<Record<string, EditorSyntaxRole>>;
  readonly comments?:
    | {
        readonly line?: string | undefined;
        readonly block?: readonly [open: string, close: string] | undefined;
      }
    | undefined;
  readonly brackets?: ReadonlyArray<readonly [open: string, close: string]> | undefined;
  /** Pairs the editor closes as they are typed; `notIn` leaves a pair alone inside a string or a comment. */
  readonly autoClosing?:
    | ReadonlyArray<{
        readonly open: string;
        readonly close: string;
        readonly notIn?: ReadonlyArray<'string' | 'comment'> | undefined;
      }>
    | undefined;
  /** A word of the language, for the editor's own commands (select a word, double-click). Default: a run of letters, digits and underscores. */
  readonly word?: RegExp | undefined;
  /** The characters whose typing opens the list of completions. */
  readonly triggers?: readonly string[] | undefined;
  /** The characters whose typing opens parameter help for a caller with `signature`. */
  readonly signatureTriggers?: readonly string[] | undefined;
};

export type EditorSchema = Readonly<Record<string, unknown>>;
export type EditorScope = Readonly<Record<string, never>>;
export type EditorCommand =
  | 'find'
  | 'symbols'
  | 'previous'
  | 'next'
  | 'line'
  | 'fold'
  | 'unfold'
  | 'wrap'
  | 'annotations'
  | 'commands';

export type EditorControls = {
  readonly run: (command: EditorCommand) => void;
  readonly wrapping: boolean;
  readonly hasChanges: boolean;
  readonly composing: boolean;
  readonly hasAnnotations?: boolean | undefined;
  readonly inline?: boolean | undefined;
  readonly toggleLayout?: (() => void) | undefined;
  readonly problems?: EditorProblems | undefined;
};

export type EditorProblems = {
  readonly errors: number;
  readonly warnings: number;
  readonly schemaUnavailable: boolean;
  readonly goToFirst: () => void;
};

/** One unambiguous, one-based inclusive range in the source gutter. */
export type CodeEditorPresentationMark = {
  readonly startLineNumber: number;
  readonly endLineNumber?: number | undefined;
  readonly variant: 'exclusive' | 'shared';
  /** Plain text, available from the gutter and the current line's annotation command. */
  readonly label: string;
  readonly localChange?: boolean | undefined;
};

/** The first line stays visible. By default the editor must confirm both boundaries. */
export type CodeEditorInitialFold = {
  /**
   * Opt in only for a complete region your parser verified against `presentation.value`.
   * On a fresh view the editor can fold it before paint without checking the language provider.
   * Never include a sibling, a closing delimiter shared with a parent, or an ambiguous key.
   * Omit for inferred ranges. A fold is not redaction: the entire text stays readable.
   */
  readonly verified?: boolean | undefined;
  /** Unique logical region within `documentKey`. Keep this stable when the region moves. */
  readonly id: string;
  /** One-based header line, still visible when collapsed. */
  readonly startLineNumber: number;
  readonly endLineNumber: number;
};

/** Source view only. Publish immutable snapshots; replace arrays when their contents change. */
export type CodeEditorPresentation = {
  /** Exact document text for these coordinates. Stale presentations are not drawn. */
  readonly value: string;
  /** Stable while visiting the same document, even if a clean refresh replaces its model. */
  readonly documentKey: string;
  /** One-based inclusive gutter ranges. Hidden lines do not project their annotations onto fold headers. */
  readonly marks?: readonly CodeEditorPresentationMark[] | undefined;
  /** One-time view defaults, not controlled folding state. Keep IDs stable across updates. */
  readonly initialFolds?: readonly CodeEditorInitialFold[] | undefined;
};

/** A problem the caller found in the text, drawn at a place in it. Lines and columns are one-based, and the columns count UTF-16 code units as a JavaScript string and the editor count them: a character outside the basic plane takes two. */
export type CodeEditorMarker = {
  readonly startLineNumber: number;
  readonly startColumn: number;
  /** Default: the start line. */
  readonly endLineNumber?: number | undefined;
  /** The column after the last unit the marker covers. Default: one unit after the start. */
  readonly endColumn?: number | undefined;
  readonly severity: 'error' | 'warning' | 'info';
  /** Plain text, shown on hover and read from the problem navigator. */
  readonly message: string;
};

/** A place in the text the editor holds, as offsets of UTF-16 units: from `start` up to `end`. An offset past the end of the text is the end of it. */
export type CodeEditorSelection = { readonly start: number; readonly end: number };

export type CodeEditorProps = {
  /** Document identity within the workspace. Change it to replace the draft and its undo history. */
  readonly uri: string;
  /** One of the kit's languages, or one the caller defines (`EditorLanguageDefinition`): how the text is read, coloured and completed. Give the same definition each time: it is registered by its name. */
  readonly language: EditorLanguage | EditorLanguageDefinition;
  readonly value: string;
  /** A new `value` from outside is where undo begins: what could be undone before it is forgotten, and the caret, the selection, the folds and the scroll stay. For a stored text that is shown while the caller holds no edit of it. */
  readonly undoRestarts?: boolean | undefined;
  /** Told of each change the person makes, never of a new `value`. `history` is true when the change is the editor's Undo or Redo, not something typed or pasted. */
  readonly onChange?: ((value: string, change: { readonly history: boolean }) => void) | undefined;
  readonly accessibleLabel: string;
  readonly readOnly?: boolean | undefined;
  /** Optional local JSON Schema. External references are not loaded. Diagnostics are editing assistance, not submission validation. */
  readonly schema?: EditorSchema | undefined;
  /** Show validation decorations and a problem navigator. Defaults to on when a schema or markers are supplied. */
  readonly diagnostics?: boolean | undefined;
  /** Source-only gutter annotations and initial folds. Does not change document text. */
  readonly presentation?: CodeEditorPresentation | undefined;
  /** Request focus on first visible mount if the keyboard is unclaimed. Inside a tab panel the owner decides when to enter: use kit Tabs or call `focusEntry` on the panel on activation. Leave off for passive views. */
  readonly autoFocus?: boolean | undefined;
  /** Escape outside the editor's tools and popups. */
  readonly onDismiss?: (() => void) | undefined;
  /** Problems the caller found, drawn in the text and listed in the problem navigator. They describe the text as it was when the caller found them: the first edit a person makes clears them, and the caller supplies new ones for the new text. Pass a new array to replace them. */
  readonly markers?: readonly CodeEditorMarker[] | undefined;
  /** Command or Control and Enter while the editor has the focus and no composition is in progress: the person asks to run what they wrote. `runChord()` writes the chord for a control that offers the same. */
  readonly onRun?: (() => void) | undefined;
  /** Where the caret or the selection is, as offsets of the text the editor holds (`start` is the earlier end), told each time it moves and for each document that is opened. A caller that runs part of the text (the statement at the caret, a selection) keeps the latest. Only while the editor is the one that is shown. */
  readonly onSelectionChange?: ((selection: CodeEditorSelection) => void) | undefined;
  /** Where the caret is when a document is opened (a new `uri`): it is put there, and the focus is not taken. Ignored for the document that is open. A caller whose documents keep a place of their own gives it here. */
  readonly openAt?: CodeEditorSelection | undefined;
  /** Selects a place in the text and gives the editor the focus, so that the caller can point at a clause it names (a control that stands for it). A new object asks again, even for the same place; the same object never does. A range past the end of the text ends at the end of it. */
  readonly select?: CodeEditorSelection | undefined;
  /** Completions for a custom `EditorLanguageDefinition` only. Built-in YAML and JSON use their own schema services. */
  readonly completion?: EditorCompletion | undefined;
  /**
   * What Enter and Tab take from the list of completions, those of a schema included. `first` (the default): the first row is marked when the list opens. `chosen`: no row is marked until the person moves to one with an arrow
   * key, so a line break stays a line break, and the list opens as a word is typed or when it is asked for. In YAML a name brings
   * no default of the schema with it. For a text where a value that nobody chose does harm.
   */
  readonly suggestions?: 'first' | 'chosen' | undefined;
  /** Plain text about the range under the pointer, in UTF-16 offsets. Custom languages only. */
  readonly hover?:
    | ((
        request: EditorCompletionRequest,
      ) => (CodeEditorSelection & { readonly lines: readonly string[] }) | undefined)
    | undefined;
  /** The enclosing call and its zero-based active parameter. Custom languages only. */
  readonly signature?:
    | ((
        request: EditorCompletionRequest,
      ) =>
        | {
            readonly label: string;
            readonly parameters: readonly string[];
            readonly activeParameter: number;
            readonly detail?: string | undefined;
          }
        | undefined)
    | undefined;
  /** Wrap long lines to the width of the editor instead of scrolling sideways. It is where the editor starts, and what it goes back to when the caller changes it: the Wrap command of the toolbar still switches it, and what the person chose stands until the caller asks for the other. The text is not changed, and a line and a column stay those of the text, so a marker is under the same character wrapped or not. Default: off. */
  readonly wrap?: boolean | undefined;
};

export type DiffEditorProps = {
  readonly uri: string;
  readonly language: EditorLanguage;
  readonly original: string;
  readonly modified: string;
  readonly accessibleLabel: string;
  /** With a callback, the current side edits the source model in the same workspace and URI. */
  readonly onChange?: ((value: string) => void) | undefined;
  readonly schema?: EditorSchema | undefined;
  /** Defaults to split when there is room. Without a fixed layout the toolbar can switch to inline. */
  readonly layout?: 'inline' | 'split' | undefined;
};

export type EditorSurface<T> = {
  readonly update: (input: T, active: boolean, canFocus?: boolean) => void;
  readonly dispose: () => void;
};
