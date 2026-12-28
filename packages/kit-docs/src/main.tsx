import { Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import type { NavFile } from '../scripts/nav';
import { pageTitle, SITE_NAME } from '../scripts/pages';
import { useAppearance } from './appearance';
import { ComponentPage } from './ComponentPage';
import { useJSON, usePartFile } from './data';
import { Header, PrimaryNav, ResourceLinks, type SiteLink, type SiteLinks } from './Header';
import {
  ComponentRail,
  NavDrawer,
  indexNav,
  noNav,
  openNavDrawer,
  pageHref,
  type PartPlacement,
} from './LibraryFinder';
import { pagePath } from './links';
import { NotFound } from './NotFound';
import { PageSkeleton } from './PageSkeleton';
import { SitePageView } from './pages/SitePageView';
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

type Current = {
  /** The component on screen. */
  part?: string | undefined;
  placement?: PartPlacement | undefined;
  /** Its first example, which Storybook opens at. */
  example?: string | undefined;
  /** The section the page on screen is listed in: the header marks it. */
  sectionId?: string | undefined;
};

/** Every address the header and the drawer point at, for the page on screen. */
function siteLinks(nav: NavFile, { part, placement, example, sectionId }: Current): SiteLinks {
  const { revision } = nav;
  const pinned = `revisions/${revision}`;
  const foundations = nav.sections.find((section) => section.id === 'foundations')?.pages[0];
  const primary: SiteLink[] = [
    {
      id: 'components',
      label: 'Components',
      to: pagePath('overview', 'components'),
      current: sectionId === 'components',
    },
    {
      id: 'foundations',
      label: 'Foundations',
      to: foundations ? pageHref(foundations) : '',
      current: sectionId === 'foundations',
    },
    { id: 'guides', label: 'Guides', to: pagePath('overview'), current: sectionId === 'start' },
  ];
  return {
    primary: revision ? primary : [],
    storybook: siteHref(
      part && placement && example ? storyPath(placement, example) : 'storybook/',
    ),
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
  const entries = useMemo(
    () =>
      (nav ?? noNav).sections.flatMap((section) =>
        section.categories.flatMap((category) => category.parts),
      ),
    [nav],
  );
  const sitePages = useMemo(
    () =>
      (nav ?? noNav).sections.flatMap((section) =>
        section.pages.map((page) => ({ ...page, sectionId: section.id, section: section.label })),
      ),
    [nav],
  );
  const directory = useMemo(
    (): PartDirectory => ({
      names: new Set(entries.filter(({ hidden }) => hidden !== 'all').map(({ part }) => part)),
      slugs: new Map(entries.map(({ part, slug }) => [part, slug])),
    }),
    [entries],
  );
  // The parts a reader pages through, in the order of the sidebar.
  const order = useMemo(
    () => entries.filter(({ hidden }) => !hidden).map(({ part }) => part),
    [entries],
  );

  const location = useLocation();
  const resolved = useMemo(
    () => (nav ? resolveLocation(location, entries, sitePages) : undefined),
    [nav, location, entries, sitePages],
  );
  const part = resolved?.kind === 'component' ? resolved.part : undefined;
  const sitePage =
    resolved?.kind === 'page' ? sitePages.find(({ id }) => id === resolved.id) : undefined;
  const missing = resolved?.kind === 'missing' ? resolved.name : undefined;
  const loaded = usePartFile(part, nav?.revision ?? '');
  const hero = loaded && 'data' in loaded ? loaded.data.primary : undefined;
  const placement = part ? placements.get(part) : undefined;
  // The components of the overview, which the header's Components and a breadcrumb point at, are of the components' section; the rest of it is the guide.
  const sectionId =
    placement?.sectionId ??
    (sitePage?.id === 'overview' && /^#(?:components$|category-)/.test(location.hash)
      ? 'components'
      : sitePage?.sectionId);
  const links = useMemo(
    () => siteLinks(nav ?? noNav, { part, placement, example: hero, sectionId }),
    [nav, part, placement, hero, sectionId],
  );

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
    document.title = part
      ? pageTitle(placement?.label ?? part)
      : sitePage
        ? sitePage.title
        : missing !== undefined
          ? pageTitle(missing.includes('/') ? 'Page not found' : 'Component not found')
          : SITE_NAME;
  }, [part, placement, sitePage, missing]);

  // A page of this app opens without a reload; a file (Markdown, Storybook) is a navigation of the browser's.
  const go = useCallback((path: string) => {
    if (isPagePath(path)) navigate(path);
    else window.location.assign(siteURL(path).href);
  }, []);

  const sections = <PrimaryNav className="site-sections" links={links.primary} />;
  const rail = {
    nav: nav ?? noNav,
    part,
    pageId: sitePage?.id,
    onSelect: go,
    heading: sections,
  } as const;

  return (
    <>
      <a
        className="skip-link"
        href="#main"
        onClick={(event) => {
          event.preventDefault();
          const target = document.getElementById('page-title') ?? document.getElementById('main');
          target?.focus();
        }}
      >
        Skip to content
      </a>
      <Header
        revision={nav?.revision ?? ''}
        version={nav?.version ?? ''}
        links={links}
        onSearch={openSearch}
        onWarmSearch={() => nav && loadSearch(nav.revision, 'core')}
        onOpenNav={() => openNavDrawer(drawer.current)}
      />
      <main id="main" className="shell main-shell" tabIndex={-1}>
        <ComponentRail {...rail} />
        {navResult && 'error' in navResult ? (
          <p className="load-status" role="alert">
            The component list is unavailable.
          </p>
        ) : missing !== undefined ? (
          <NotFound name={missing} parts={entries.filter(({ hidden }) => hidden !== 'all')} />
        ) : nav && part ? (
          <ComponentPage
            key={part}
            part={part}
            revision={nav.revision}
            loaded={loaded}
            placements={placements}
            directory={directory}
            order={order}
          />
        ) : nav && sitePage ? (
          <Suspense
            fallback={
              <article className="doc">
                <PageSkeleton />
              </article>
            }
          >
            <SitePageView
              key={sitePage.id}
              nav={nav}
              page={sitePage}
              section={sitePage.section}
              placements={placements}
              directory={directory}
            />
          </Suspense>
        ) : (
          <article className="doc">
            <PageSkeleton />
          </article>
        )}
      </main>
      <NavDrawer {...rail} drawer={drawer} footer={<ResourceLinks links={links} />} />
      {nav && (
        <SearchDialog
          open={searching}
          onClose={() => setSearching(false)}
          revision={nav.revision}
          placements={placements}
          onGo={go}
        />
      )}
    </>
  );
}

/** The theme, density and text size come from the header's menu and reach the whole page: Kit's provider sets them on the document. */
function Root() {
  const { theme, density, textSize } = useAppearance();
  useEffect(() => {
    // The browser's own chrome takes the window's colour.
    const color = getComputedStyle(document.documentElement)
      .getPropertyValue('--ov-bg-window')
      .trim();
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
