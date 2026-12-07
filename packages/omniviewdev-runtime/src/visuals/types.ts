import type { VisualKey } from './keys';

/** The colour of a glyph: the icon role, or one of the seven brand hues. */
export type VisualTone = 'neutral' | 'orange' | 'green' | 'blue' | 'purple' | 'pink' | 'red' | 'teal';

/** How `src` is drawn: a monochrome glyph tinted by the tone (`mask`), or full-colour artwork (`image`). */
export type VisualMode = 'mask' | 'image';

/**
 * A visual the host resolved. Each property is resolved on its own, so any may be absent: the caller's fallback fills the rest.
 * The host interns them: one `id` per distinct style for the life of its process, and this runtime keeps one object per `id`.
 */
export type VisualStyle = {
  readonly id: number;
  /** A glyph of the kit's registry. */
  readonly icon?: string | undefined;
  /** A PNG the host serves (same origin, immutable, content-addressed). */
  readonly src?: string | undefined;
  readonly mode?: VisualMode | undefined;
  readonly tone?: VisualTone | undefined;
  /** What the visual says the object is ("Grafana"), when a rule names it. */
  readonly identity?: string | undefined;
};

/** The non-default visuals of one record: its own, and its parts' by `<category>/<name>`. Absent: every one is the default. */
export type HostRecordVisuals = {
  readonly self?: VisualStyle | undefined;
  readonly parts?: Readonly<Record<string, VisualStyle>> | undefined;
};

/** The window's visuals, read-only: the kit's `VisualSource` as it is. `get` answers one object per style until the key's visual changes. */
export type VisualReader = {
  get(key: VisualKey): VisualStyle | undefined;
  /** Calls the listener, at most once per frame, after the key's visual changed. Answers how to stop. */
  subscribe(key: VisualKey, listener: () => void): () => void;
};

/** The host's defaults of types, connections and folders, at the epoch the window's topic speaks of, as the wire carries them: a value that is not a style is skipped. */
export type VisualSnapshot = {
  readonly epoch: string;
  readonly types: Readonly<Record<VisualKey, unknown>>;
};

/** A change the host tells the window. A new `epoch` means the host started over: everything held is dropped and read again. The store reads it from the wire as `unknown`; this is its shape. */
export type VisualDelta = {
  readonly epoch: string;
  readonly set?: ReadonlyArray<readonly [VisualKey, VisualStyle]> | undefined;
  readonly clear?: readonly VisualKey[] | undefined;
};
