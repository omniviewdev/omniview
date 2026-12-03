export type EditorLanguage = 'yaml' | 'json';
export type EditorSchema = Readonly<Record<string, unknown>>;
export type EditorCommand = 'find' | 'symbols' | 'previous' | 'next' | 'line' | 'fold' | 'unfold' | 'wrap' | 'commands';

export type EditorControls = {
  readonly run: (command: EditorCommand) => void;
  readonly wrapping: boolean;
  readonly hasChanges: boolean;
  readonly composing: boolean;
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
  /** Show validation decorations and a problem navigator. Defaults to on when a schema is supplied. */
  readonly diagnostics?: boolean | undefined;
  /** Focus on the first visible mount. Leave off for an editor embedded in a passive read view. */
  readonly autoFocus?: boolean | undefined;
  /** Escape outside the editor's tools and popups. */
  readonly onDismiss?: (() => void) | undefined;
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
