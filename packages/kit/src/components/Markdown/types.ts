import type { ComponentType, ReactNode } from 'react';

export type MarkdownHeading = {
  /** The id a link in the document names the heading by. It is the one GitHub gives it: `usage`, then `usage-1`. */
  readonly id: string;
  readonly level: 1 | 2 | 3 | 4 | 5 | 6;
  readonly text: string;
};

/** Code in a document. It is the text of whoever wrote the document: never run it, and never hand it on as HTML. */
export type MarkdownCode = {
  /** The first word after the marks that open the fence, as it is written. Empty when there is none. */
  readonly language: string;
  /** What follows the language on that line. */
  readonly meta: string;
  readonly text: string;
  /** The marks that close the fence are there. They are not while the text is still being written. */
  readonly complete: boolean;
};

export type MarkdownAlertKind = 'note' | 'tip' | 'important' | 'warning' | 'caution';

/** What a renderer is given for each kind of block. `content` is the inside of the block as the part draws it. Every string is the text of whoever wrote the document: draw it as text, never as HTML. */
export type MarkdownBlocks = {
  readonly heading: MarkdownHeading & {
    /** The `id` for the element that is drawn, unless it holds the standard. Links and the outline find the heading by it. `id` is only its name in the document. Both are missing, and `id` empty, for a heading that the outline does not list. */
    readonly elementId: string | undefined;
    readonly content: ReactNode;
  };
  readonly paragraph: { readonly content: ReactNode };
  readonly code: MarkdownCode;
  readonly quote: { readonly content: ReactNode };
  readonly alert: { readonly kind: MarkdownAlertKind; readonly content: ReactNode };
  readonly list: { readonly ordered: boolean; readonly content: ReactNode };
  readonly table: {
    /** The words of each cell of the heading. */
    readonly head: readonly string[];
    readonly rows: ReadonlyArray<readonly string[]>;
  };
};

/** A component that draws a block. `standard` is what the part draws itself, to be wrapped or returned. When it fails, the standard is drawn in its place.
 * Define it outside of the component that uses it, or keep it with `useMemo`: a function that is made anew with each render is another component to
 * React, which then draws every block of its kind from the start and loses the state in it. */
export type MarkdownRenderer<Data> = ComponentType<Data & { readonly standard: ReactNode }>;
export type MarkdownRenderers = {
  readonly [Kind in keyof MarkdownBlocks]?: MarkdownRenderer<MarkdownBlocks[Kind]> | undefined;
};
/** Components for fenced code, by the language written on the fence, in lower case. The text they are given is untrusted, as `MarkdownCode` says. */
export type MarkdownFences = Readonly<Record<string, MarkdownRenderer<MarkdownCode>>>;

export type MarkdownImage = {
  /** The address as the author wrote it. A picture whose address has more than 8 KB, as one with its own data can, is always its alternative text. */
  readonly src: string;
  /** The absolute web address it leads to, when it is one or `baseUrl` makes it one. */
  readonly url: string | undefined;
  readonly alt: string;
};
