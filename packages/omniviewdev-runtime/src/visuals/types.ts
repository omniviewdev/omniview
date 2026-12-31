import type { GraphEdgeRole } from '@omniviewdev/kit';
import type { GraphLens } from '../graph/lenses';
import type { VisualKey } from './keys';

/** The colour of a glyph: the icon role, or one of the seven brand hues. */
export type VisualTone =
  | 'neutral'
  | 'orange'
  | 'green'
  | 'blue'
  | 'purple'
  | 'pink'
  | 'red'
  | 'teal';

/** How `src` is drawn: a monochrome glyph tinted by the tone (`mask`), or full-colour artwork (`image`). */
export type VisualMode = 'mask' | 'image';

/** A relationship declared by a plugin. Core relationships keep their built-in roles. */
export type GraphRelationHint = {
  readonly type: string;
  readonly role: GraphEdgeRole;
  readonly first: 'source' | 'target';
};

/** The visual pack's existing fact selector, retained until the scene has the recorded facts. */
export type GraphSelector = {
  readonly field: string;
  readonly key?: string;
  readonly op: 'eq' | 'in' | 'present';
  readonly value?: string | number | boolean;
  readonly values?: readonly (string | number | boolean)[];
};

/** The SDK units, plus duration, whose input is milliseconds. */
export type GraphChipFormat =
  | 'none'
  | 'cores'
  | 'bytes'
  | 'seconds'
  | 'count'
  | 'ratio'
  | 'percent'
  | 'bytes_per_second'
  | 'count_per_second'
  | 'duration';

export type GraphChipHint = {
  readonly fact: string;
  readonly format?: GraphChipFormat;
  readonly attentionAbove?: number;
};

/** The ink of the lines that begin at the resource, and what it means. Without `relations` it is for every line that begins there. */
export type GraphLineHint = {
  readonly tone: VisualTone;
  readonly label: string;
  readonly relations?: readonly string[];
};

/** What the resource leads to by a fact of its own, for the host to draw where it knows that it has nothing of that name: `types` are resource types of the target's provider, and `relations` what would reach them. */
export type GraphMissingHint = {
  readonly fact: string;
  readonly label: string;
  readonly relations: readonly string[];
  readonly types: readonly string[];
};

export type GraphTypeHint = {
  readonly target: { readonly provider: string; readonly type: string };
  readonly when?: readonly GraphSelector[];
  readonly tier?: number;
  readonly fold?: { readonly atLeast: number };
  readonly form?: 'card' | 'dot';
  readonly groupBy?: { readonly fact: string };
  readonly chips?: readonly GraphChipHint[];
  readonly line?: GraphLineHint;
  readonly missing?: GraphMissingHint;
};

/** The host has already matched the type. Conditional hints retain their precedence order. */
export type GraphHints = {
  readonly relations?: readonly GraphRelationHint[];
  readonly types?: readonly GraphTypeHint[];
  readonly lenses?: readonly GraphLens[];
};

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
  /** The one or two letters of a connection, for where it has no glyph and no picture. */
  readonly letters?: string | undefined;
  /** The host made it for a connection of which nobody chose anything: `useVisual` answers none for it, and the kit's `Avatar` alone draws it. */
  readonly auto?: boolean | undefined;
  /** Present only on a type default, never on a record or connection. */
  readonly graph?: GraphHints | undefined;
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
