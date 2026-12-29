// A release as packages/omniviewdev-vite-plugin/changes/document.mjs compiles it from the change files. A plugin's and a served one have the same shape.

export type Kind =
  | 'new'
  | 'improved'
  | 'changed'
  | 'fixed'
  | 'removed'
  | 'deprecated'
  | 'security'
  | 'known';

/** A picture by its bytes: where they are is `pictureOf`. */
export type Media = {
  readonly file: string;
  readonly width: number;
  readonly height: number;
  readonly bytes: number;
  readonly sha256: string;
};

export type Change = {
  /** Its name, for good: a change is one and the same in every release that holds it. */
  readonly id: string;
  readonly kind: Kind;
  readonly area: string;
  readonly title: string;
  /** Paragraphs, with **names** and `code`. */
  readonly text: string;
  readonly audience?: 'user' | 'plugin-author';
  readonly platforms?: readonly Platform[];
  readonly breaking?: boolean;
  readonly action?: string;
  readonly when?: 'before' | 'after';
  readonly instead?: string;
  readonly severity?: 'low' | 'medium' | 'high' | 'critical';
  /** A page of the window, by its name in .changes/pages.json. */
  readonly open?: string;
  readonly keys?: { readonly mac: string; readonly other: string };
  /** Its place among what is shown first. */
  readonly highlight?: number;
  readonly media?: Media;
  readonly alt?: string;
  /** In percent of the picture. */
  readonly callouts?: ReadonlyArray<{
    readonly x: number;
    readonly y: number;
    readonly text: string;
  }>;
  readonly metric?: {
    readonly label: string;
    readonly before: number;
    readonly after: number;
    readonly unit: string;
  };
  /** The first release that had the fault. */
  readonly since?: string;
  readonly fixes?: string;
  readonly replaces?: string;
  readonly removes?: string;
};

export type Platform = 'macos' | 'windows' | 'linux';

export type Maintenance = {
  readonly changes: number;
  readonly dependencies?: ReadonlyArray<{
    readonly name: string;
    readonly from: string;
    readonly to: string;
  }>;
};

export type Release = {
  readonly version: string;
  readonly date?: string;
  readonly headline?: string;
  /** The first paragraph of its notes. */
  readonly summary?: string;
  /** What a release is for that changes nothing people notice. */
  readonly why?: string;
  /** The release it was made from, where that is not the one before it by number. */
  readonly base?: string;
  readonly maintenance?: Maintenance;
  readonly areas: Readonly<Record<string, { readonly label: string; readonly icon: string }>>;
  readonly changes: readonly Change[];
  /** Some of what was written of it could not be read here. */
  readonly partial?: true;
};
