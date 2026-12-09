/** `text` is plain text: no syntax and no schema, for a statement or a note that is no markup. */
export type EditorLanguage = 'yaml' | 'json' | 'text';
export type EditorSchema = Readonly<Record<string, unknown>>;
export type EditorScope = Readonly<Record<string, never>>;
export type EditorCommand = 'find' | 'symbols' | 'previous' | 'next' | 'line' | 'fold' | 'unfold' | 'wrap' | 'annotations' | 'commands';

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

/** Fold only an exact editor region. The first line stays visible. */
export type CodeEditorInitialFold = {
  readonly id: string;
  readonly startLineNumber: number;
  readonly endLineNumber: number;
};

export type CodeEditorPresentation = {
  /** Exact document text for these coordinates. Stale presentations are not drawn. */
  readonly value: string;
  /** Stable while visiting the same document, even if a clean refresh replaces its model. */
  readonly documentKey: string;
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

export type CodeEditorProps = {
  /** Document identity within the workspace. Change it to replace the draft and its undo history. */
  readonly uri: string;
  readonly language: EditorLanguage;
  readonly value: string;
  readonly onChange?: ((value: string) => void) | undefined;
  readonly accessibleLabel: string;
  readonly readOnly?: boolean | undefined;
  /** Optional local JSON Schema. External references are not loaded. Diagnostics are editing assistance, not submission validation. */
  readonly schema?: EditorSchema | undefined;
  /** Show validation decorations and a problem navigator. Defaults to on when a schema or markers are supplied. */
  readonly diagnostics?: boolean | undefined;
  /** Source-only gutter annotations and initial folds. Does not change document text. */
  readonly presentation?: CodeEditorPresentation | undefined;
  /** Focus on the first visible mount. Leave off for an editor embedded in a passive read view. */
  readonly autoFocus?: boolean | undefined;
  /** Escape outside the editor's tools and popups. */
  readonly onDismiss?: (() => void) | undefined;
  /** Problems the caller found, drawn in the text and listed in the problem navigator. They describe the text as it was when the caller found them: the first edit a person makes clears them, and the caller supplies new ones for the new text. Pass a new array to replace them. */
  readonly markers?: readonly CodeEditorMarker[] | undefined;
  /** Command or Control and Enter while the editor has the focus and no composition is in progress: the person asks to run what they wrote. `runChord()` writes the chord for a control that offers the same. */
  readonly onRun?: (() => void) | undefined;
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
