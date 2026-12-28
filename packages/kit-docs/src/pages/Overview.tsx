import { useMemo } from 'react';
import { Count } from '@omniviewdev/kit';
import { appExample, installCommand, peerNote } from '../../content/setup';
import { useAnchor, useArrival } from '../arrival';
import { CopyButton } from '../CopyButton';
import { Glyph } from '../Glyph';
import { HighlightedCode } from '../HighlightedCode';
import { pageHref } from '../LibraryFinder';
import { anchors, componentPath } from '../links';
import { PageLink } from '../PageLink';
import { PageToc } from '../PageToc';
import { PartThumb } from '../PartThumb';
import { Section } from '../Section';
import { siteHref } from '../site';
import { PageHead } from './PageHead';
import type { PageProps } from './types';

const repository = 'https://github.com/omniviewdev/omniview';

/** The first page: how to start, where the foundations and the indexes are, and every component by category. */
export default function Overview({ nav, page, section }: PageProps) {
  useArrival();
  useAnchor(true);

  const pinned = `revisions/${nav.revision}`;
  const others = nav.sections.flatMap((entry) => entry.pages).filter(({ id }) => id !== 'overview');
  // The components section lists its categories first, the way the sidebar does; the one that sits under the foundations (the theme gallery) follows them.
  const categories = useMemo(() => {
    const ordered = [...nav.sections].sort(
      (a, b) => Number(b.id === 'components') - Number(a.id === 'components'),
    );
    return ordered
      .flatMap((entry) => entry.categories)
      .flatMap((category) => {
        const parts = category.parts.filter(({ hidden }) => !hidden);
        return parts.length ? [{ ...category, parts }] : [];
      });
  }, [nav]);
  const total = categories.reduce((sum, { parts }) => sum + parts.length, 0);
  const toc = [
    { id: 'get-started', label: 'Get started' },
    { id: 'browse', label: 'Foundations and reference' },
    {
      id: 'components',
      label: 'Components',
      children: categories.map(({ id, label }) => ({ id: anchors.category(id), label })),
    },
  ];

  return (
    <>
      <article className="doc site-page">
        <PageHead
          section={section}
          title="Omniview Kit"
          summary={page.description}
          links={
            <>
              <a
                href={`${repository}/tree/${nav.revision}/packages/kit`}
                target="_blank"
                rel="noreferrer noopener"
              >
                Source
              </a>
              <a href={siteHref('llms.txt')}>llms.txt</a>
              <a href={siteHref('storybook/')}>
                Storybook <span aria-hidden="true">↗</span>
              </a>
            </>
          }
        />

        <Section id="get-started" title="Get started">
          <ol className="steps">
            <li>
              <h3>Install the package</h3>
              <div className="command">
                <code>{installCommand}</code>
                <CopyButton text={installCommand} label="Copy the install command" />
              </div>
              <p>{peerNote}</p>
            </li>
            <li>
              <h3>Load the stylesheet and mount one provider</h3>
              <div className="code-block">
                <HighlightedCode code={appExample} fileName="App.tsx" />
                <span className="code-copy">
                  <CopyButton text={appExample} label="Copy App.tsx" />
                </span>
              </div>
              <p>
                The provider sets the theme, density and text size on the document, and the
                stylesheet is every token and every part. Then import any part from{' '}
                <code>@omniviewdev/kit</code>.
              </p>
            </li>
          </ol>
          <p className="guide-links">
            <a href={siteHref(`${pinned}/styling.md`)}>Styling guide</a>
            <a href={siteHref('llms.txt')}>For agents: llms.txt</a>
            <a href={siteHref(`${pinned}/api.md`)}>API report</a>
          </p>
        </Section>

        <Section id="browse" title="Foundations and reference">
          <ul className="page-cards" role="list">
            {others.map((entry) => (
              <li key={entry.id}>
                <PageLink to={pageHref(entry)}>
                  <span className="card-title">
                    <strong>{entry.label}</strong>
                    {entry.count !== undefined && <Count value={entry.count} />}
                  </span>
                  <span className="card-text">{entry.description}</span>
                </PageLink>
              </li>
            ))}
          </ul>
        </Section>

        <Section id="components" title="Components" count={total}>
          <ul className="category-cards" role="list">
            {categories.map((category) => (
              <li key={category.id}>
                <PageLink to={`#${anchors.category(category.id)}`}>
                  <span className="card-title">
                    <span className="card-name">
                      <Glyph name={category.icon} />
                      <strong>{category.label}</strong>
                    </span>
                    <Count value={category.parts.length} />
                  </span>
                  {category.description && (
                    <span className="card-text">{category.description}</span>
                  )}
                </PageLink>
              </li>
            ))}
          </ul>
          {categories.map((category) => (
            <section
              key={category.id}
              id={anchors.category(category.id)}
              className="category"
              aria-labelledby={`${anchors.category(category.id)}-title`}
            >
              <h3 id={`${anchors.category(category.id)}-title`}>
                <Glyph name={category.icon} size={20} />
                {category.label}
                <Count value={category.parts.length} />
              </h3>
              {category.description && <p className="section-intro">{category.description}</p>}
              <ul className="part-cards" role="list">
                {category.parts.map((entry) => (
                  <li key={entry.part}>
                    <PageLink to={componentPath(entry.slug)}>
                      <PartThumb slug={entry.slug} label={entry.label} icon={entry.icon} />
                      <span className="card-name">
                        <Glyph name={entry.icon} />
                        <strong>{entry.label}</strong>
                      </span>
                      <span className="card-text">{entry.summary}</span>
                      <small>
                        {entry.examples} {entry.examples === 1 ? 'example' : 'examples'}
                      </small>
                    </PageLink>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </Section>
      </article>
      <PageToc items={toc} />
    </>
  );
}
