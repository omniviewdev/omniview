import { useId, useRef, useState } from 'react';
import { Button, Icon, TabPanel, Tabs, type TokenName } from '@omniviewdev/kit';
import type { SourceFile } from '../scripts/exampleSources';
import type { PartExample } from '../scripts/partFile';
import type { Appearance } from './appearance';
import { Clamp } from './Clamp';
import { CopyButton } from './CopyButton';
import { useJSON } from './data';
import { displayName } from './exampleName';
import { HighlightedCode } from './HighlightedCode';
import { Inline } from './Inline';
import { anchors } from './links';
import { LivePreview } from './LivePreview';
import { PreviewMenus, type PreviewView } from './PreviewMenus';
import type { TokenValues } from './Preview';
import { siteURL } from './site';
import { useFullPreview } from './useFullPreview';
import { useNearViewport } from './useNearViewport';

/** Code is shown this many lines tall until it is expanded; a file that is only a line or two longer is shown whole. */
const COLLAPSED_LINES = 6;

/** A caption is JSDoc: a line that wraps in the source is one line here, and a blank line starts a paragraph. */
function Caption({ text }: { text: string }) {
  return (
    <Clamp>
      {text.split(/\n{2,}/).map((paragraph, index) => (
        <p key={index}>
          <Inline text={paragraph.replace(/\s*\n\s*/g, ' ')} />
        </p>
      ))}
    </Clamp>
  );
}

type Props = {
  part: string;
  example: PartExample;
  /** The example the page opens with: it is always running, and the page's own title names it. */
  hero?: boolean;
  appearance: Appearance;
  overrides: TokenValues;
  /** The tokens the page reads the values of from this card's frame. */
  tokenNames?: readonly TokenName[] | undefined;
  onReadTokens?: ((values: TokenValues) => void) | undefined;
  /** The address of the example's story, in Storybook. */
  storyHref: string;
};

/**
 * An example: its frame, which runs only while the card is near the viewport, and under it the file it is made of, folded to a few
 * lines until the reader unfolds it. The files are fetched the first time the card is near, and kept.
 */
export function ExampleCard({
  part,
  example,
  hero = false,
  appearance,
  overrides,
  tokenNames,
  onReadTokens,
  storyHref,
}: Props) {
  const id = anchors.example(example.name);
  const display = displayName(example.name);
  const root = useRef<HTMLElement>(null);
  const near = useNearViewport(root, !hero);
  const { stage, full, inlineHeight, toggle } = useFullPreview();
  const built = hero || near || full;
  const [seen, setSeen] = useState(hero);
  const [fileIndex, setFileIndex] = useState(0);
  const [expanded, setExpanded] = useState(false);
  const [view, setView] = useState<PreviewView>({});
  const headingId = useId();
  const tabsId = useId();
  const codeId = useId();

  // The files are fetched the first time the card is near, and kept.
  if (built && !seen) setSeen(true);

  const source = useJSON<{ files: SourceFile[] }>(seen ? siteURL(example.source).href : undefined);
  const files = source && 'data' in source ? source.data.files : undefined;
  const file = files?.[Math.min(fileIndex, files.length - 1)];
  const foldable = file !== undefined && file.code.split('\n').length > COLLAPSED_LINES + 1;
  const collapsed = foldable && !expanded;
  const shown: Appearance = {
    ...appearance,
    ...(view.theme ? { theme: view.theme } : {}),
    ...(view.density ? { density: view.density } : {}),
  };

  const code = (
    <div id={codeId} className="code-body" data-collapsed={collapsed ? '' : undefined}>
      {file ? (
        <HighlightedCode code={file.code} fileName={file.name} />
      ) : source ? (
        <p className="inline-status" role="alert">
          The source is unavailable.
        </p>
      ) : (
        <div className="code-skeleton" aria-hidden="true" />
      )}
    </div>
  );

  return (
    <section
      ref={root}
      id={id}
      className="example"
      data-hero={hero ? '' : undefined}
      aria-label={hero ? `${display} example` : undefined}
      aria-labelledby={hero ? undefined : headingId}
    >
      {!hero && (
        <header className="example-head">
          <h3 id={headingId}>{display}</h3>
          <a className="anchor-link" href={`#${id}`} aria-label={`Link to ${display}`}>
            #
          </a>
        </header>
      )}
      {!hero && example.caption && <Caption text={example.caption} />}
      <div className="example-card">
        <div style={{ height: inlineHeight }}>
          <div
            ref={stage}
            className="preview-stage"
            role={full ? 'dialog' : undefined}
            aria-modal={full || undefined}
            aria-label={full ? `${part}: ${display}` : undefined}
          >
            <div className="preview-bar">
              <span className="preview-name">
                {full ? `${part} / ${display}` : hero ? display : 'Preview'}
              </span>
              <PreviewMenus view={view} onChange={setView} />
              <Button
                size="compact"
                data-full-preview=""
                icon={full ? 'close' : 'scaling'}
                onClick={toggle}
              >
                {full ? 'Exit full screen' : 'Full screen'}
              </Button>
            </div>
            <LivePreview
              part={part}
              example={example}
              built={built}
              appearance={shown}
              overrides={overrides}
              tokenNames={tokenNames}
              onReadTokens={onReadTokens}
              width={view.width}
            />
          </div>
        </div>
        <div className="example-bar">
          {files && files.length > 1 ? (
            <Tabs
              id={tabsId}
              label={`${display} files`}
              tabs={files.map(({ name }, index) => ({ id: String(index), label: name }))}
              selected={String(fileIndex)}
              onSelect={(next) => setFileIndex(Number(next))}
            />
          ) : (
            <span className="file-name">{file?.name ?? '\u00a0'}</span>
          )}
          <div className="example-tools">
            <a
              className="tool-link"
              href={storyHref}
              aria-label={`Open ${display} in Storybook`}
              title="Open in Storybook"
            >
              <Icon name="external-link" />
            </a>
            {file && <CopyButton text={file.code} label={`Copy ${file.name}`} />}
            {foldable && (
              <Button
                variant="ghost"
                size="compact"
                icon={expanded ? 'chevron-up' : 'chevron-down'}
                aria-expanded={expanded}
                aria-controls={codeId}
                onClick={() => setExpanded(!expanded)}
              >
                {expanded ? 'Collapse code' : 'Expand code'}
              </Button>
            )}
          </div>
        </div>
        {files && files.length > 1 ? (
          <TabPanel id={tabsId} selected={String(fileIndex)}>
            {code}
          </TabPanel>
        ) : (
          code
        )}
      </div>
      {hero && example.caption && <Caption text={example.caption} />}
    </section>
  );
}
