import { DocumentLayout, Markdown, SectionCard, Text, useMarkdownOutline } from '@omniviewdev/kit';
import styles from './DocumentLayout.examples.module.css';

const SECTIONS = ['Requirements', 'Installation', 'Configuration', 'Upgrading', 'Removal'];
const MANUAL = `# Manual\n\n${SECTIONS.map(
  (title) =>
    `## ${title}\n\nWhat to know first.\n\n### ${title} step by step\n\nOne thing after the other.\n\n### ${title} from a file\n\nWithout internet access.`,
).join('\n\n')}`;

function Manual({ height }: { readonly height: 'low' | 'high' }) {
  const outline = useMarkdownOutline();
  return (
    <div className={styles.pane} data-height={height}>
      <DocumentLayout
        label="Manual"
        outline={outline}
        facts={(isRoomy) => (
          <>
            <SectionCard title="In use" count={1} pad>
              <Text>Version 2.4</Text>
            </SectionCard>
            <SectionCard title="About" collapse={{ defaultOpen: isRoomy }} pad>
              <Text>Published on 26 December, for macOS and Linux.</Text>
            </SectionCard>
          </>
        )}
      >
        <Markdown label="Text" outline={outline} source={MANUAL} />
      </DocumentLayout>
    </div>
  );
}

/** Facts and the outline beside a text. In a narrow pane the facts stand above it. */
export function FactsAndOutline() {
  return <Manual height="high" />;
}

/** In a low pane the outline has no room for 14 rows, so the second card starts closed. */
export function LowPane() {
  return <Manual height="low" />;
}
