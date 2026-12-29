import { lazy, Suspense } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Markdown.module.css';
import type { MarkdownOutline } from './outline';
import type { MarkdownFences, MarkdownImage, MarkdownRenderers } from './types';

export type MarkdownProps = {
  /** Markdown text, which may be a stranger's. Of its raw HTML only the tags that give a document its structure are drawn, without styles, scripts or handlers. A text that grows at its end keeps the blocks that are whole as they are. */
  readonly source: string;
  /** Accessible name of the document. */
  readonly label?: string | undefined;
  /** The text is still being written: a mark that is not closed yet at its end is drawn as if it were, or not until it is. */
  readonly streaming?: boolean | undefined;
  /** Handles absolute HTTP(S) links. When supplied, only the callback can open a destination. Otherwise a link is an [ExternalLink] where the host opens addresses, and opens in a new tab elsewhere. */
  readonly onOpenLink?: ((url: string) => void) | undefined;
  /** The web address that relative links are read against. Without it they are text. */
  readonly baseUrl?: string | undefined;
  /** Gives the web address of a link that is not one itself, in place of `baseUrl`. A link is text when there is no answer, when the function fails, and when the answer is no web address or has a login in it. Keep it the same function between renders. */
  readonly resolveLink?: ((href: string) => string | undefined) | undefined;
  /** Chooses the address that a picture is loaded from: a web address without a login, a `blob:` or a `data:` picture. Without it, or without such an answer, a picture is its alternative text and nothing is loaded. So is one with an address of more than 8 KB, such as its own data, which it is not asked about. Keep it the same function between renders. */
  readonly resolveImage?: ((image: MarkdownImage) => string | undefined) | undefined;
  /** Components that draw kinds of blocks in another way. What they are given is the text of a stranger, of any length: a browser can take minutes to lay some of it out, so draw it through `standard`, or cut it. Keep it the same object between renders. */
  readonly renderers?: MarkdownRenderers | undefined;
  /** Components that draw fenced code of some languages in another way. As with `renderers`, the text has no limit and can take minutes to lay out. Keep it the same object between renders. */
  readonly fences?: MarkdownFences | undefined;
  /** From `useMarkdownOutline`: receives the headings, and scrolls to one. */
  readonly outline?: MarkdownOutline | undefined;
} & DataAttributes;

const Content = /* @__PURE__ */ lazy(async () => import('./MarkdownContent'));

/**
 * Renders CommonMark and GitHub-flavored Markdown: highlighted code with copying, alerts, footnotes, and links to headings. It fills its parent and never scrolls itself. A document of up to 200 KB of text is mounted whole. Of a longer one, or where it and the other documents of the page have more than about 60,000 elements, only the blocks near the view are mounted: selecting, copying, printing and the browser's own search then reach those alone, while the Tab key, links to headings and the outline reach all of it. A document that is mounted whole stays so while text is added to it, up to that number of elements.
 * @category Text
 * @icon file-text
 */
export function Markdown({
  source,
  label,
  streaming = false,
  onOpenLink,
  baseUrl,
  resolveLink,
  resolveImage,
  renderers,
  fences,
  outline,
  ...rest
}: MarkdownProps) {
  return (
    <section
      {...dataAttributes(rest)}
      aria-label={label}
      className={styles.root}
      data-ov-selectable=""
    >
      <Suspense fallback={<p role="status">Loading document…</p>}>
        <Content
          source={source}
          streaming={streaming}
          onOpenLink={onOpenLink}
          baseUrl={baseUrl}
          resolveLink={resolveLink}
          resolveImage={resolveImage}
          renderers={renderers}
          fences={fences}
          outline={outline}
        />
      </Suspense>
    </section>
  );
}
