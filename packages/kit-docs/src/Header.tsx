import { useEffect, useMemo, useState, type MouseEvent } from 'react';
import {
  DENSITIES, Icon, IconButton, KeyHint, Popover, RovingGroup, SegmentedControl, TEXT_SIZES, THEMES, menuTrigger, useMenu,
  type Density, type MenuItem, type TextSize,
} from '@omniviewdev/kit';
import { setAppearance, useAppearance } from './appearance';
import { isApple } from './search/useSearch';
import { ThemeSwatch } from './ThemeSwatch';
import './header.css';

export type SiteLink = { id: string; label: string; href: string; current: boolean };

/** Every address the header and the narrow-screen drawer point at. A part's page has its own; the rest are the site's. */
export type SiteLinks = {
  primary: readonly SiteLink[];
  /** Storybook, at the first story of the part on screen when there is one. */
  storybook: string;
  /** The repository at the pinned revision; on a part's page, the folder of that part. */
  github: string;
  /** Kit at the pinned revision, for the version menu. */
  source: string;
  api: string;
  llms: string;
  /** The pinned Markdown of the part on screen. */
  markdown?: string;
};

const openInTab = (href: string) => window.open(new URL(href, document.baseURI), '_blank', 'noopener');

/** The sections of the site as links. A link to a page of this app changes the page without a reload. */
export function PrimaryNav({ links, onGo, className }: { links: readonly SiteLink[]; onGo: (href: string) => void; className: string }) {
  return (
    <nav className={className} aria-label="Sections">
      {links.map(({ id, label, href, current }) => (
        <a
          key={id}
          href={href}
          aria-current={current ? 'page' : undefined}
          onClick={(event: MouseEvent<HTMLAnchorElement>) => {
            if (!href.startsWith('?') || event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
            event.preventDefault();
            onGo(href);
          }}
        >{label}</a>
      ))}
    </nav>
  );
}

function VersionChip({ revision, version, links }: { revision: string; version: string; links: SiteLinks }) {
  const [copied, setCopied] = useState(false);
  const short = revision.slice(0, 7);
  const items = useMemo((): readonly MenuItem[] => [
    {
      kind: 'action', id: 'copy', label: 'Copy revision', icon: 'copy', metadata: short,
      onSelect: () => navigator.clipboard.writeText(revision).then(() => setCopied(true), () => undefined),
    },
    { kind: 'action', id: 'source', label: 'Browse source at revision', icon: 'external-link', onSelect: () => openInTab(links.source) },
    { kind: 'separator', id: 'files' },
    { kind: 'action', id: 'api', label: 'API report', icon: 'file-code', onSelect: () => openInTab(links.api) },
    { kind: 'action', id: 'llms', label: 'llms.txt', icon: 'file-text', onSelect: () => openInTab(links.llms) },
    {
      kind: 'action', id: 'markdown', label: 'Markdown of this page', icon: 'file-text',
      disabled: links.markdown ? undefined : 'Open a component to read its Markdown.',
      onSelect: () => links.markdown && openInTab(links.markdown),
    },
  ], [links, revision, short]);
  const menu = useMenu(items);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1600);
    return () => window.clearTimeout(timer);
  }, [copied]);

  return (
    <button type="button" className="version-chip" aria-label={`Version ${version}, revision ${short}`} {...menuTrigger(menu)}>
      {copied ? <><Icon name="check" size={12} /> Copied revision</> : <>v{version} · {short}</>}
      <Icon name="chevron-down" size={12} />
    </button>
  );
}

const densityOptions = DENSITIES.map((density) => ({ value: density, label: density[0].toUpperCase() + density.slice(1) }));
const textSizeOptions = TEXT_SIZES.map((size) => ({ value: size, label: `${size}%` }));

function AppearanceMenu() {
  const appearance = useAppearance();
  const active = THEMES.find(({ id }) => id === appearance.theme) ?? THEMES[0];
  return (
    <Popover
      label="Appearance"
      description={`${active.name}, ${appearance.density}, text ${appearance.textSize}%`}
      face={<><Icon name="circle-half" /><span className="appearance-name">{active.name}</span><Icon name="chevron-down" size={12} /></>}
      align="end"
      width="narrow"
    >
      <div className="appearance-panel">
        <h3>Theme</h3>
        <RovingGroup label="Theme" kind="column">
          {THEMES.map(({ id, name, scheme }) => (
            <button key={id} type="button" className="theme-option" aria-pressed={id === appearance.theme} onClick={() => setAppearance({ theme: id })}>
              <ThemeSwatch id={id} />
              <span className="theme-option-name">{name}</span>
              <span className="theme-option-scheme">{scheme}</span>
            </button>
          ))}
        </RovingGroup>
        <h3>Density</h3>
        <SegmentedControl label="Density" options={densityOptions} value={appearance.density} onValueChange={(density: Density) => setAppearance({ density })} />
        <h3>Text size</h3>
        <SegmentedControl label="Text size" options={textSizeOptions} value={appearance.textSize} onValueChange={(textSize: TextSize) => setAppearance({ textSize })} />
      </div>
    </Popover>
  );
}

type HeaderProps = {
  revision: string;
  version: string;
  links: SiteLinks;
  onGo: (href: string) => void;
  onSearch: () => void;
  /** The pointer or the focus reached for search: load what it needs. */
  onWarmSearch: () => void;
  onOpenNav: () => void;
};

export function Header({ revision, version, links, onGo, onSearch, onWarmSearch, onOpenNav }: HeaderProps) {
  return (
    <header className="site-header">
      <div className="shell header-bar">
        <span className="header-nav-toggle"><IconButton icon="list" label="Open navigation" variant="ghost" onClick={onOpenNav} /></span>
        <a className="brand" href="./" aria-label="Omniview Kit home">
          <svg width="26" height="26" viewBox="0 0 28 28" fill="none" aria-hidden="true">
            <path d="M4 7.5h20v13H4zM13.9 7.5v13M4 13.8h9.9" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
          </svg>
          <span>Omniview <strong>Kit</strong></span>
        </a>
        {revision && <VersionChip revision={revision} version={version} links={links} />}
        <PrimaryNav className="primary-nav" links={links.primary} onGo={onGo} />
        <button
          type="button"
          className="search-button"
          aria-label="Search components, props, tokens and more"
          aria-keyshortcuts="Control+K Meta+K /"
          onClick={onSearch}
          onPointerEnter={onWarmSearch}
          onFocus={onWarmSearch}
        >
          <Icon name="search" />
          <span className="search-button-label">Search components, props, tokens…</span>
          <KeyHint keys={isApple ? '⌘K' : 'Ctrl K'} spokenKeys={isApple ? 'Command K' : 'Control K'} />
        </button>
        <AppearanceMenu />
        <a className="header-link header-storybook" href={links.storybook}>Storybook <span aria-hidden="true">↗</span></a>
        <a className="header-link header-github" href={links.github} target="_blank" rel="noreferrer noopener">GitHub</a>
      </div>
    </header>
  );
}

/** Where the header's own links go, for the drawer that stands in for the rail on a narrow screen. */
export function ResourceLinks({ links }: { links: SiteLinks }) {
  return (
    <nav className="resource-links" aria-label="Resources">
      <a href={links.storybook}>Storybook <span aria-hidden="true">↗</span></a>
      <a href={links.github} target="_blank" rel="noreferrer noopener">GitHub <span aria-hidden="true">↗</span></a>
      <a href={links.llms}>llms.txt <span aria-hidden="true">↗</span></a>
    </nav>
  );
}
