import type { ReactNode } from 'react';

export type MarkdownHeading = {
  /** The id a link in the document names the heading by. It is the one GitHub gives it: `usage`, then `usage-1`. */
  readonly id: string;
  readonly level: 1 | 2 | 3 | 4 | 5 | 6;
  readonly text: string;
};

export type MarkdownCode = {
  /** The first word after the marks that open the fence, as it is written. Empty when there is none. */
  readonly language: string;
  /** What follows the language on that line. */
  readonly meta: string;
  readonly text: string;
  /** False while the text ends inside the fence, as it does when it is still being written. */
  readonly complete: boolean;
};

export type MarkdownAlertKind = 'note' | 'tip' | 'important' | 'warning' | 'caution';

/** What a renderer is given for each kind of block. `content` is the drawn inside of the block. */
export type MarkdownBlocks = {
  readonly heading: MarkdownHeading & { readonly content: ReactNode };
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

/** Draws a block. `standard` gives what the part draws itself, to be wrapped or returned. */
export type MarkdownRenderer<Data> = (block: Data, standard: () => ReactNode) => ReactNode;
export type MarkdownRenderers = {
  readonly [Kind in keyof MarkdownBlocks]?: MarkdownRenderer<MarkdownBlocks[Kind]> | undefined;
};
/** Renderers of fenced code, by the language written on the fence, in lower case. */
export type MarkdownFences = Readonly<Record<string, MarkdownRenderer<MarkdownCode>>>;

export type MarkdownImage = {
  /** The address as the author wrote it. */
  readonly src: string;
  /** The absolute web address it leads to, when it is one or `baseUrl` makes it one. */
  readonly url: string | undefined;
  readonly alt: string;
};
