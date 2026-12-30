import { useLayoutEffect, useMemo, useState } from 'react';
import { Button, Icon } from '@omniviewdev/kit';
import type { PartFile } from '../scripts/partFile';
import { useAppearance } from './appearance';
import { useArrival } from './arrival';
import { bringIntoView } from './bringIntoView';
import { Clamp } from './Clamp';
import { CopyButton } from './CopyButton';
import type { Loaded } from './data';
import { displayName } from './exampleName';
import { ExampleCard } from './ExampleCard';
import { Glyph } from './Glyph';
import type { PartPlacement } from './LibraryFinder';
import { anchors, componentPath, pagePath, readAnchor } from './links';
import { PageLink } from './PageLink';
import { PageSkeleton } from './PageSkeleton';
import { PageToc, type TocItem } from './PageToc';
import type { TokenValues } from './Preview';
import { PropsReference } from './PropsReference';
import { Prose, type PartDirectory } from './Prose';
import { Section } from './Section';
import { useLocation } from './router';
import { siteHref, siteURL } from './site';
import { storyPath } from './story';
import { TokensTable } from './TokensTable';
import { readUsage, SHOWN_BULLETS } from './usage';

const repository = 'https://github.com/omniviewdev/omniview';

type Props = {
  part: string;
  /** The revision of Kit that the page shows, which its links are pinned to. */
  revision: string;
  /** The part's file, or `undefined` while it is on its way. */
  loaded: Loaded<PartFile> | undefined;
  placements: ReadonlyMap<string, PartPlacement>;
  directory: PartDirectory;
  /** The parts a reader pages through, in the order of the sidebar. */
  order: readonly string[];
};

/** The advice about the part: five bullets, and the rest behind a button. */
function UsageSection({
  part,
  bullets,
  directory,
}: {
  part: string;
  bullets: readonly string[];
  directory: PartDirectory;
}) {
  const [all, setAll] = useState(false);
  const shown = all ? bullets : bullets.slice(0, SHOWN_BULLETS);
  return (
    <Section id="usage" title="Usage">
      <ul className="usage-list" role="list">
        {shown.map((bullet) => (
          <li key={bullet}>
            <span>
              <Prose text={bullet} self={part} directory={directory} />
            </span>
          </li>
        ))}
      </ul>
      {bullets.length > SHOWN_BULLETS && (
        <Button
          variant="ghost"
          size="compact"
          icon={all ? 'chevron-up' : 'chevron-down'}
          aria-expanded={all}
          onClick={() => setAll(!all)}
        >
          {all ? 'Show fewer' : `Show ${bullets.length - SHOWN_BULLETS} more`}
        </Button>
      )}
    </Section>
  );
}

export function ComponentPage({ part, revision, loaded, placements, directory, order }: Props) {
  const placement = placements.get(part)!;
  const appearance = useAppearance();
  const { hash } = useLocation();
  const target = readAnchor(hash);
  const opensProp = target?.kind === 'prop';
  const [wide, setWide] = useState(false);
  const [overrides, setOverrides] = useState<TokenValues>({});
  const [resolved, setResolved] = useState<TokenValues>({});

  const file = loaded && 'data' in loaded ? loaded.data : undefined;

  const hero = file?.examples.find(({ name }) => name === file.primary) ?? file?.examples[0];
  const others = useMemo(
    () => file?.examples.filter((example) => example !== hero) ?? [],
    [file, hero],
  );
  const tokenNames = useMemo(
    () => [...new Set(file?.tokenUsage.map(({ name }) => name) ?? [])],
    [file],
  );
  const reading = useMemo(
    () => (file ? readUsage(file.usage, directory.names, part) : undefined),
    [file, directory, part],
  );

  const pinned = `revisions/${revision}`;
  const markdown = `${pinned}/components/${part.toLowerCase()}.md`;
  const story = (name: string) => siteHref(storyPath(placement, name));
  const importLine = file ? `import { ${file.exportName} } from '${file.from}';` : '';

  useArrival();

  // What an address names is brought into view once the page has it. A prop has its own table to open first: `PropsReference` brings it.
  useLayoutEffect(() => {
    if (!file || opensProp) return;
    const element = document.getElementById(decodeURIComponent(hash.slice(1)));
    return element ? bringIntoView(element, 'start') : undefined;
  }, [file, hash, opensProp]);

  const toc = useMemo(
    (): TocItem[] =>
      !file
        ? []
        : [
            ...(others.length > 0
              ? [
                  {
                    id: 'examples',
                    label: 'Examples',
                    children: others.map(({ name }) => ({
                      id: anchors.example(name),
                      label: displayName(name),
                    })),
                  },
                ]
              : []),
            { id: 'props', label: 'Props' },
            ...(tokenNames.length > 0 ? [{ id: 'tokens', label: 'Tokens' }] : []),
            ...(reading && reading.bullets.length > 0 ? [{ id: 'usage', label: 'Usage' }] : []),
            ...(reading && reading.related.length > 0 ? [{ id: 'related', label: 'Related' }] : []),
          ],
    [file, others, tokenNames, reading],
  );

  // The parts either side of this one in the sidebar's order; a part the sidebar does not list has none.
  const index = order.indexOf(part);
  const neighbour = (offset: number) => {
    const name = index < 0 ? undefined : order[index + offset];
    const found = name === undefined ? undefined : placements.get(name);
    return name === undefined || !found
      ? undefined
      : { part: name, label: found.label, category: found.category };
  };
  const [before, after] = [neighbour(-1), neighbour(1)];

  return (
    <>
      <article className="doc component-page" data-wide={wide ? '' : undefined}>
        <header className="page-head">
          <div className="page-crumbs">
            <nav aria-label="Breadcrumb" className="crumbs">
              <span>{placement.section}</span>
              <Icon name="chevron-right" size={12} />
              <PageLink
                className="crumb"
                to={pagePath('overview', anchors.category(placement.categoryId))}
                title="All the components of this category"
              >
                <Glyph name={placement.categoryIcon} size={12} />
                {placement.category}
              </PageLink>
            </nav>
            <nav aria-label={`${part} resources`} className="page-links">
              <Button
                size="compact"
                icon="columns"
                pressed={wide}
                data-wide-view=""
                onClick={() => setWide(!wide)}
              >
                Wide view
              </Button>
              <a
                href={`${repository}/tree/${revision}/packages/kit/src/components/${part}`}
                target="_blank"
                rel="noreferrer noopener"
              >
                Source
              </a>
              <span className="page-link-pair">
                <a href={siteHref(markdown)}>Markdown</a>
                <CopyButton
                  label="Copy the page as Markdown"
                  text={() =>
                    fetch(siteURL(markdown)).then((response) => {
                      if (!response.ok) throw new Error(`HTTP ${response.status}`);
                      return response.text();
                    })
                  }
                />
              </span>
              {hero && (
                <a href={story(hero.name)}>
                  Storybook <span aria-hidden="true">↗</span>
                </a>
              )}
            </nav>
          </div>
          <h1 id="page-title" tabIndex={-1}>
            <span className="title-glyph">
              <Glyph name={placement.icon} size={24} />
            </span>
            {placement.label}
          </h1>
          <div className="summary">
            <Clamp inline>{placement.summary}</Clamp>
          </div>
          <div className="import-line">
            <code>{importLine || '\u00a0'}</code>
            {file && <CopyButton label="Copy the import" text={importLine} />}
          </div>
        </header>
        {loaded && !file ? (
          <p className="load-status" role="alert">
            This page could not be loaded.
          </p>
        ) : !file || !hero || !reading ? (
          <PageSkeleton />
        ) : (
          <>
            <ExampleCard
              key={hero.name}
              part={part}
              example={hero}
              hero
              appearance={appearance}
              overrides={overrides}
              tokenNames={tokenNames}
              onReadTokens={setResolved}
              storyHref={story(hero.name)}
            />
            {others.length > 0 && (
              <Section id="examples" title="Examples" count={others.length}>
                <div className="example-list">
                  {others.map((example) => (
                    <ExampleCard
                      key={example.name}
                      part={part}
                      example={example}
                      appearance={appearance}
                      overrides={overrides}
                      storyHref={story(example.name)}
                    />
                  ))}
                </div>
              </Section>
            )}
            <PropsReference
              groups={file.propGroups}
              target={target?.kind === 'prop' ? target.name : undefined}
              hash={hash}
            />
            {tokenNames.length > 0 && (
              <TokensTable
                tokenUsage={file.tokenUsage}
                revision={revision}
                resolved={resolved}
                overrides={overrides}
                onOverrides={setOverrides}
                target={target?.kind === 'token' ? target.name : undefined}
                preview={{ part, example: hero, appearance }}
              />
            )}
            {reading.bullets.length > 0 && (
              <UsageSection part={part} bullets={reading.bullets} directory={directory} />
            )}
            {reading.related.length > 0 && (
              <Section id="related" title="Related">
                <ul className="related-list" role="list">
                  {reading.related.map(({ part: name, note }) => (
                    <li key={name}>
                      <PageLink to={componentPath(directory.slugs.get(name) ?? name)}>
                        <strong>{placements.get(name)?.label ?? name}</strong>
                        {note && <span>{note}</span>}
                      </PageLink>
                    </li>
                  ))}
                </ul>
              </Section>
            )}
          </>
        )}
        <nav className="prev-next" aria-label="Other components">
          {before ? (
            <PageLink
              to={componentPath(directory.slugs.get(before.part) ?? before.part)}
              rel="prev"
            >
              <span className="direction">
                <Icon name="arrow-left" size={12} /> Previous
              </span>
              <strong>{before.label}</strong>
              <small>{before.category}</small>
            </PageLink>
          ) : (
            <span />
          )}
          {after ? (
            <PageLink
              to={componentPath(directory.slugs.get(after.part) ?? after.part)}
              rel="next"
              className="next"
            >
              <span className="direction">
                Next <Icon name="arrow-right" size={12} />
              </span>
              <strong>{after.label}</strong>
              <small>{after.category}</small>
            </PageLink>
          ) : (
            <span />
          )}
        </nav>
      </article>
      <PageToc items={toc} />
    </>
  );
}
