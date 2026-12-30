import { useEffect, useState } from 'react';
import {
  DENSITIES,
  Icon,
  IconButton,
  KeyHint,
  Popover,
  RovingGroup,
  SegmentedControl,
  TEXT_SIZES,
  THEMES,
  type Density,
  type TextSize,
} from '@omniviewdev/kit';
import { setAppearance, useAppearance } from './appearance';
import { PageLink } from './PageLink';
import { isPagePath } from './router';
import { siteHref } from './site';
import { ThemeSwatch } from './ThemeSwatch';
import './header.css';

/** A section of the site: `to` is under the site root, a page of the app or a file. */
export type SiteLink = { id: string; label: string; to: string; current: boolean };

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

// The addresses in `SiteLinks` are absolute (a path from the host's root, or a URL), so they mean the same on every page.
/** The sections of the site as links. A link to a page of this app changes the page without a reload. */
export function PrimaryNav({
  links,
  className,
}: {
  links: readonly SiteLink[];
  className: string;
}) {
  return (
    <nav className={className} aria-label="Sections">
      {links.map(({ id, label, to, current }) =>
        isPagePath(to) ? (
          <PageLink key={id} to={to} aria-current={current ? 'page' : undefined}>
            {label}
          </PageLink>
        ) : (
          <a key={id} href={siteHref(to)} aria-current={current ? 'page' : undefined}>
            {label}
          </a>
        ),
      )}
    </nav>
  );
}

function VersionChip({
  revision,
  version,
  links,
}: {
  revision: string;
  version: string;
  links: SiteLinks;
}) {
  const [copied, setCopied] = useState(false);
  const short = revision.slice(0, 7);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1600);
    return () => window.clearTimeout(timer);
  }, [copied]);

  // The files are links, so that a middle click or a ⌘ click opens one in a tab of its own, as it does on any link.
  return (
    <span className="version-chip">
      <Popover
        label="Version"
        description={`${version}, revision ${short}`}
        face={
          <>
            <span className="version-compact">
              <Icon name={copied ? 'check' : 'tag'} />
            </span>
            <span className="version-label">
              {copied ? (
                <>
                  <Icon name="check" size={12} /> Copied revision
                </>
              ) : (
                <>
                  v{version} · {short}
                </>
              )}
              <Icon name="chevron-down" size={12} />
            </span>
          </>
        }
        width="narrow"
      >
        <div className="version-panel">
          <span className="version-compact version-panel-note">
            v{version} · {short}
          </span>
          <button
            type="button"
            onClick={() =>
              navigator.clipboard.writeText(revision).then(
                () => setCopied(true),
                () => undefined,
              )
            }
          >
            <Icon name="copy" />
            <span>Copy revision</span>
            <code>{short}</code>
          </button>
          <a href={links.source} target="_blank" rel="noopener">
            <Icon name="external-link" />
            <span>Browse source at revision</span>
          </a>
          <a href={links.api} target="_blank" rel="noopener">
            <Icon name="file-code" />
            <span>API report</span>
          </a>
          <a href={links.llms} target="_blank" rel="noopener">
            <Icon name="file-text" />
            <span>llms.txt</span>
          </a>
          {links.markdown ? (
            <a href={links.markdown} target="_blank" rel="noopener">
              <Icon name="file-text" />
              <span>Markdown of this page</span>
            </a>
          ) : (
            <span className="version-panel-note">Open a component to read its Markdown.</span>
          )}
        </div>
      </Popover>
    </span>
  );
}

const densityOptions = DENSITIES.map((density) => ({
  value: density,
  label: density[0].toUpperCase() + density.slice(1),
}));
const textSizeOptions = TEXT_SIZES.map((size) => ({ value: size, label: `${size}%` }));

function AppearanceMenu() {
  const appearance = useAppearance();
  const active = THEMES.find(({ id }) => id === appearance.theme) ?? THEMES[0];
  return (
    <Popover
      label="Appearance"
      description={`${active.name}, ${appearance.density}, text ${appearance.textSize}%`}
      face={
        <>
          <Icon name="circle-half" />
          <span className="appearance-name">{active.name}</span>
          <Icon name="chevron-down" size={12} />
        </>
      }
      align="end"
      width="narrow"
    >
      <div className="appearance-panel">
        <h3>Theme</h3>
        <RovingGroup label="Theme" kind="column">
          {THEMES.map(({ id, name, scheme }) => (
            <button
              key={id}
              type="button"
              className="theme-option"
              aria-pressed={id === appearance.theme}
              onClick={() => setAppearance({ theme: id })}
            >
              <ThemeSwatch id={id} />
              <span className="theme-option-name">{name}</span>
              <span className="theme-option-scheme">{scheme}</span>
            </button>
          ))}
        </RovingGroup>
        <h3>Density</h3>
        <SegmentedControl
          label="Density"
          options={densityOptions}
          value={appearance.density}
          onValueChange={(density: Density) => setAppearance({ density })}
        />
        <h3>Text size</h3>
        <SegmentedControl
          label="Text size"
          options={textSizeOptions}
          value={appearance.textSize}
          onValueChange={(textSize: TextSize) => setAppearance({ textSize })}
        />
      </div>
    </Popover>
  );
}

type HeaderProps = {
  revision: string;
  version: string;
  links: SiteLinks;
  onSearch: () => void;
  /** The pointer or the focus reached for search: load what it needs. */
  onWarmSearch: () => void;
  onOpenNav: () => void;
};

export function Header({
  revision,
  version,
  links,
  onSearch,
  onWarmSearch,
  onOpenNav,
}: HeaderProps) {
  return (
    <header className="site-header">
      <div className="shell header-bar">
        <span className="header-nav-toggle">
          <IconButton icon="list" label="Open navigation" variant="ghost" onClick={onOpenNav} />
        </span>
        <PageLink className="brand" to="" aria-label="Omniview Kit home">
          <svg width="26" height="26" viewBox="0 0 28 28" fill="none" aria-hidden="true">
            <path
              d="M4 7.5h20v13H4zM13.9 7.5v13M4 13.8h9.9"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinejoin="round"
            />
          </svg>
          <span>
            Omniview <strong>Kit</strong>
          </span>
        </PageLink>
        {revision && <VersionChip revision={revision} version={version} links={links} />}
        <PrimaryNav className="primary-nav" links={links.primary} />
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
          <KeyHint keys="Mod+K" />
        </button>
        <AppearanceMenu />
        <a className="header-link header-storybook" href={links.storybook}>
          Storybook <span aria-hidden="true">↗</span>
        </a>
        <a
          className="header-link header-github"
          href={links.github}
          target="_blank"
          rel="noreferrer noopener"
        >
          GitHub
        </a>
      </div>
    </header>
  );
}

/** Where the header's own links go, for the drawer that stands in for the rail on a narrow screen. */
export function ResourceLinks({ links }: { links: SiteLinks }) {
  return (
    <nav className="resource-links" aria-label="Resources">
      <a href={links.storybook}>
        Storybook <span aria-hidden="true">↗</span>
      </a>
      <a href={links.github} target="_blank" rel="noreferrer noopener">
        GitHub <span aria-hidden="true">↗</span>
      </a>
      <a href={links.llms}>
        llms.txt <span aria-hidden="true">↗</span>
      </a>
    </nav>
  );
}
