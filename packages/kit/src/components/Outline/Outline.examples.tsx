import { Markdown, Outline, useMarkdownOutline } from '@omniviewdev/kit';
import styles from './Outline.examples.module.css';

const SECTIONS = ['Requirements', 'Installation', 'Configuration', 'Upgrading', 'Removal'];
const MANUAL = `# Manual\n\n${SECTIONS.map(
  (title) =>
    `## ${title}\n\nWhat to know first.\n\n### ${title} step by step\n\nOne thing after the other.\n\n### ${title} in a network without internet access\n\nFrom a file.`,
).join('\n\n')}`;

/** The outline of a document that scrolls beside it: the section in view is marked. */
export function BesideTheText() {
  const outline = useMarkdownOutline();
  return (
    <div className={styles.frame} data-example-wide="">
      <div
        className={styles.text}
        role="region"
        aria-label="Manual"
        tabIndex={0}
        data-ov-scroll-region=""
      >
        <Markdown label="Text" outline={outline} source={MANUAL} />
      </div>
      <Outline outline={outline} />
    </div>
  );
}
