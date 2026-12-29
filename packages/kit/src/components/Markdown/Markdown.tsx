import { lazy, Suspense } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Markdown.module.css';

export type MarkdownProps = {
  /** Markdown text. Raw HTML is ignored and images render only their alt text. */
  readonly source: string;
  /** Accessible name of the document. */
  readonly label?: string | undefined;
  /** Handles absolute HTTP(S) links. When supplied, only the callback can open a destination. Otherwise a link is an [ExternalLink] where the host opens addresses, and opens in a new tab elsewhere. */
  readonly onOpenLink?: ((url: string) => void) | undefined;
} & DataAttributes;

const Content = /* @__PURE__ */ lazy(async () => import('./MarkdownContent'));

/**
 * Renders CommonMark and GitHub-flavored Markdown with code copying. Supports absolute HTTP(S) links and document footnotes.
 * @category Text
 * @icon file-text
 */
export function Markdown({ source, label, onOpenLink, ...rest }: MarkdownProps) {
  return (
    <section
      {...dataAttributes(rest)}
      aria-label={label}
      className={styles.root}
      data-ov-selectable=""
    >
      <Suspense fallback={<p role="status">Loading document…</p>}>
        <Content source={source} onOpenLink={onOpenLink} />
      </Suspense>
    </section>
  );
}
