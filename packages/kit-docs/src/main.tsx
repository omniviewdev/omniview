import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import type { NavFile } from '../scripts/nav';
import { useAppearance } from './appearance';
import { ComponentPage, PageSkeleton } from './ComponentPage';
import { useJSON, usePartFile } from './data';
import { Header, PrimaryNav, ResourceLinks, type SiteLink, type SiteLinks } from './Header';
import { ComponentRail, NavDrawer, indexNav, noNav, openNavDrawer, revealCategory, type PartPlacement } from './LibraryFinder';
import { componentPath } from './links';
import { NotFound } from './NotFound';
import type { PartDirectory } from './Prose';
import { isPagePath, navigate, resolveLocation, useLocation } from './router';
import { SearchDialog } from './search/SearchDialog';
import { loadSearch, useSearchShortcut, useWarmSearch } from './search/useSearch';
import { siteHref, siteURL } from './site';
import { storyPath } from './story';
import './docs.css';
import './component-surface.css';
import './library-finder.css';

const repository = 'https://github.com/omniviewdev/omniview';

/** Every address the header and the drawer point at, for the part on screen (if any). */
function siteLinks(nav: NavFile, part: string | undefined, placement: PartPlacement | undefined, example: string | undefined): SiteLinks {
  const { revision } = nav;
  const pinned = `revisions/${revision}`;
  const sections: SiteLink[] = [
    ['components', 'Components'],
    ['foundations', 'Foundations'],
  ].flatMap(([id, label]) => {
    const first = nav.sections.find((section) => section.id === id)?.categories.flatMap((category) => category.parts).find(({ hidden }) => !hidden);
    return first ? [{ id, label, to: componentPath(first.slug), current: placement?.sectionId === id }] : [];
  });
  return {
    primary: revision ? [...sections, { id: 'guides', label: 'Guides', to: `${pinned}/styling.md`, current: false }] : [],
    storybook: siteHref(part && placement && example ? storyPath(placement, example) : 'storybook/'),
    github: `${repository}/tree/${revision || 'main'}/packages/kit${part ? `/src/components/${part}` : ''}`,
    source: `${repository}/tree/${revision || 'main'}/packages/kit`,
    api: siteHref(`${pinned}/api.md`),
    llms: siteHref('llms.txt'),
    ...(part ? { markdown: siteHref(`${pinned}/components/${part.toLowerCase()}.md`) } : {}),
  };
}

function App() {
  // `nav.json` is what every other file is read from, so the browser checks that its copy is the latest.
  const navResult = useJSON<NavFile>(siteURL('nav.json').href, { fresh: true });
  const nav = navResult && 'data' in navResult ? navResult.data : undefined;
  const placements = useMemo(() => indexNav(nav ?? noNav), [nav]);
  const entries = useMemo(() => (nav ?? noNav).sections.flatMap((section) => section.categories.flatMap((category) => category.parts)), [nav]);
  const directory = useMemo((): PartDirectory => ({
    names: new Set(entries.filter(({ hidden }) => hidden !== 'all').map(({ part }) => part)),
    slugs: new Map(entries.map(({ part, slug }) => [part, slug])),
  }), [entries]);
  // The parts a reader pages through, in the order of the sidebar.
  const order = useMemo(() => entries.filter(({ hidden }) => !hidden).map(({ part }) => part), [entries]);
  // The site opens on the first component, until it has a page of its own.
  const home = useMemo(() => nav?.sections.find((section) => section.id === 'components')?.categories.flatMap((category) => category.parts).find(({ hidden }) => !hidden)?.part, [nav]);

  const location = useLocation();
  const resolved = useMemo(() => nav ? resolveLocation(location, entries, home) : undefined, [nav, location, entries, home]);
  const part = resolved?.kind === 'component' ? resolved.part : undefined;
  const missing = resolved?.kind === 'missing' ? resolved.name : undefined;
  const loaded = usePartFile(part, nav?.revision ?? '');
  const hero = loaded && 'data' in loaded ? loaded.data.primary : undefined;
  const links = useMemo(() => siteLinks(nav ?? noNav, part, part ? placements.get(part) : undefined, hero), [nav, part, placements, hero]);

  const [searching, setSearching] = useState(false);
  const drawer = useRef<HTMLDialogElement>(null);
  const openSearch = useCallback(() => setSearching(true), []);
  const toggleSearch = useCallback(() => setSearching((open) => !open), []);
  useSearchShortcut(toggleSearch, openSearch);
  useWarmSearch(nav?.revision);

  // An address that is another way to write a page's (an older `?component=` link, a slug in another case) goes to the page's own.
  useEffect(() => {
    if (resolved?.kind === 'redirect') navigate(resolved.to, { replace: true });
  }, [resolved]);

  useEffect(() => {
    document.title = part ? `${placements.get(part)?.label ?? part} · Omniview Kit` : missing !== undefined ? 'Component not found · Omniview Kit' : 'Omniview Kit';
  }, [part, missing, placements]);

  // A page of this app opens without a reload; a file (Markdown, Storybook) is a navigation of the browser's.
  const go = useCallback((path: string) => {
    if (isPagePath(path)) navigate(path);
    else window.location.assign(siteURL(path).href);
  }, []);

  const sections = <PrimaryNav className="site-sections" links={links.primary} />;

  return (
    <>
      <a className="skip-link" href="#main" onClick={(event) => {
        event.preventDefault();
        const target = document.getElementById('component-title') ?? document.getElementById('main');
        target?.focus();
      }}>Skip to content</a>
      <Header
        revision={nav?.revision ?? ''}
        version={nav?.version ?? ''}
        links={links}
        onSearch={openSearch}
        onWarmSearch={() => nav && loadSearch(nav.revision, 'core')}
        onOpenNav={() => openNavDrawer(drawer.current)}
      />
      <main id="main" className="shell main-shell" tabIndex={-1}>
        <ComponentRail nav={nav ?? noNav} part={part} onSelect={(name) => go(componentPath(directory.slugs.get(name) ?? name))} heading={sections} />
        {navResult && 'error' in navResult ? <p className="load-status" role="alert">The component list is unavailable.</p>
          : missing !== undefined ? <NotFound name={missing} parts={entries.filter(({ hidden }) => hidden !== 'all')} />
          : nav && part ? (
            <ComponentPage
              key={part}
              part={part}
              revision={nav.revision}
              loaded={loaded}
              placements={placements}
              directory={directory}
              order={order}
              onRevealCategory={(id) => revealCategory(id, drawer.current)}
            />
          ) : <article className="doc"><PageSkeleton /></article>}
      </main>
      <NavDrawer drawer={drawer} nav={nav ?? noNav} part={part} onSelect={(name) => go(componentPath(directory.slugs.get(name) ?? name))} heading={sections} footer={<ResourceLinks links={links} />} />
      {nav && <SearchDialog open={searching} onClose={() => setSearching(false)} revision={nav.revision} placements={placements} onGo={go} />}
    </>
  );
}

/** The theme, density and text size come from the header's menu and reach the whole page: Kit's provider sets them on the document. */
function Root() {
  const { theme, density, textSize } = useAppearance();
  useEffect(() => {
    // The browser's own chrome takes the window's colour.
    const color = getComputedStyle(document.documentElement).getPropertyValue('--ov-bg-window').trim();
    if (color) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', color);
  }, [theme]);
  return (
    <ThemeProvider themeId={theme} density={density} textSize={textSize}>
      <MenuHost>
        <TooltipHost />
        <App />
      </MenuHost>
    </ThemeProvider>
  );
}

// A page that is opened by a link, or by Back, starts at its top or at its anchor, once it is there: the browser does not know when that is.
history.scrollRestoration = 'manual';

createRoot(document.getElementById('root')!).render(<Root />);
