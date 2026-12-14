import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type MouseEvent } from 'react';
import { createRoot } from 'react-dom/client';
import { Button, Field, MenuHost, Select, TextInput, ThemeProvider, TooltipHost, type TokenName } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import { guidance } from '../content/catalog';
import { storyPrefix, storyTitle, type NavFile } from '../scripts/nav';
import type { PropGroup } from '../scripts/props';
import type { TokenUse } from '../scripts/tokenUsage';
import { useAppearance } from './appearance';
import { displayName, exampleSlug } from './exampleName';
import { Header, PrimaryNav, ResourceLinks, type SiteLink, type SiteLinks } from './Header';
import { HighlightedCode } from './HighlightedCode';
import { ComponentRail, NavDrawer, indexNav, noNav, openNavDrawer, type PartPlacement } from './LibraryFinder';
import { anchors, componentHref, readAnchor, type Target } from './links';
import { Preview, type TokenValues } from './Preview';
import { PropsReference } from './PropsReference';
import { SearchDialog } from './search/SearchDialog';
import { loadSearch, useSearchShortcut, useWarmSearch } from './search/useSearch';
import './docs.css';
import './component-surface.css';
import './library-finder.css';

type Example = { group: string; name: string; source: string; caption?: string };
type CatalogPart = { examples: Example[]; propGroups: PropGroup[]; tokenUsage: TokenUse[] };
type Catalog = { revision: string; parts: Record<string, CatalogPart> };
type SourceFile = { name: string; code: string };

async function fetchJSON<T>(path: string, signal: AbortSignal): Promise<T> {
  const response = await fetch(path, { signal });
  if (!response.ok) throw new Error(`HTTP ${response.status}`);
  return response.json();
}

function useJSON<T>(path: string) {
  const [result, setResult] = useState<{ data: T } | { error: true }>();
  useEffect(() => {
    const controller = new AbortController();
    fetchJSON<T>(path, controller.signal).then(
      (data) => { if (!controller.signal.aborted) setResult({ data }); },
      () => { if (!controller.signal.aborted) setResult({ error: true }); },
    );
    return () => controller.abort();
  }, [path]);
  return result;
}

function readComponent() {
  return new URLSearchParams(window.location.search).get('component');
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const [status, setStatus] = useState('');
  return (
    <div className="copy-control">
      <Button onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setStatus('Copied');
        } catch {
          setStatus('Clipboard unavailable. Select and copy the code.');
        }
      }}>{label}</Button>
      <span aria-live="polite" className="copy-status">{status}</span>
    </div>
  );
}

// Stylesheets can use a token as one component of a shorthand. Validate the
// token itself, not the full declaration that happens to consume it.
function tokenValueProperty(name: TokenName) {
  if (name === '--ov-font-features') return 'font-feature-settings';
  if (name.startsWith('--ov-font-')) return 'font-family';
  if (name === '--ov-text-scale') return 'scale';
  if (name.startsWith('--ov-fs-')) return 'font-size';
  if (name.startsWith('--ov-lh-')) return 'line-height';
  if (name.startsWith('--ov-radius-')) return 'border-top-left-radius';
  if (name.startsWith('--ov-shadow-')) return 'box-shadow';
  if (name.startsWith('--ov-spacing-') || name === '--ov-row-pad') return 'padding-top';
  if (name.endsWith('-height') || name === '--ov-row-target') return 'height';
  return 'color';
}

const tokenUseLabels: Record<TokenUse['kind'], string> = {
  direct: 'Direct',
  shared: 'Shared',
  composed: 'Composed',
};

function Inspector({ part, revision, tokenUses, tokenNames, resolved, overrides, setOverrides, focus }: {
  part: string;
  revision: string;
  tokenUses: TokenUse[];
  tokenNames: readonly TokenName[];
  resolved: TokenValues;
  overrides: TokenValues;
  setOverrides: (values: TokenValues) => void;
  /** A token the address points at: the inspector opens on it. */
  focus: string | undefined;
}) {
  const [tokenName, setTokenName] = useState<TokenName>(() => tokenNames.find((name) => name === focus) ?? tokenNames[0]);
  const [draft, setDraft] = useState('');
  const [error, setError] = useState('');

  useEffect(() => {
    const linked = tokenNames.find((name) => name === focus);
    if (!linked) return;
    setTokenName(linked);
    setDraft(overrides[linked] ?? '');
    setError('');
  }, [focus]);
  const formRef = useRef<HTMLFormElement>(null);
  const valueProperty = tokenValueProperty(tokenName);
  const sourceRoot = `https://github.com/omniviewdev/omniview/blob/${revision}/packages/kit`;
  const evidence = tokenUses.filter(({ name }) => name === tokenName);
  const active = overrides[tokenName];
  const value = resolved[tokenName];
  const edits = tokenNames.flatMap((name) => overrides[name] === undefined ? [] : [`  ${name}: ${overrides[name]};`]);
  const css = `[data-kit-preview] {\n${edits.join('\n')}\n}\n`;

  function apply(event: FormEvent) {
    event.preventDefault();
    const next = draft.trim();
    if (!next || /[;{}]/.test(next) || !CSS.supports(valueProperty, next)) {
      setError(`Enter a valid CSS ${valueProperty} value.`);
      return;
    }
    setOverrides({ ...overrides, [tokenName]: next });
    setError('');
  }

  return (
    <div className="inspector panel">
      <form ref={formRef} className="token-form" onSubmit={apply}>
        <Field label={`${part} token`} layout="stacked">
          <Select value={tokenName} options={tokenNames.map((name) => ({ value: name, label: name }))} onValueChange={(value) => {
            const name = value as TokenName;
            setTokenName(name);
            setDraft(overrides[name] ?? '');
            setError('');
          }} />
        </Field>
        <p className="token-role">Override input accepts a CSS <code>{valueProperty}</code> value.</p>
        <div className="token-reading">
          <span>{active === undefined ? 'Current value' : 'Overridden value'}</span>
          <output className="token-value" aria-live="polite">
            {valueProperty === 'color' && value && <span className="swatch" style={{ backgroundColor: value }} aria-hidden="true" />}
            <code>{value || '—'}</code>
          </output>
        </div>
        <Field label="Override value" layout="stacked" message={error ? { kind: 'error', text: error } : undefined}>
          <TextInput value={draft} placeholder={value || undefined} onCommit={() => formRef.current?.requestSubmit()} onValueChange={(value) => {
            setDraft(value);
            setError('');
          }} />
        </Field>
        <span className="sr-only" role="alert">{error}</span>
        <div className="actions">
          <Button variant="primary" onClick={(event) => event.currentTarget.form?.requestSubmit()}>Apply override</Button>
          <Button disabledReason={active === undefined ? 'This token has no override.' : undefined} onClick={() => {
            const next = { ...overrides };
            delete next[tokenName];
            setOverrides(next);
            setDraft('');
            setError('');
          }}>Remove override</Button>
        </div>
      </form>
      <div className="overrides">
        <div className="overrides-heading">
          <h3>Preview overrides <span className="count">{edits.length}</span></h3>
          <Button disabledReason={edits.length ? undefined : 'There are no overrides to reset.'} onClick={() => {
            setOverrides({});
            setDraft('');
            setError('');
          }}>Reset overrides</Button>
        </div>
        {edits.length > 0 ? (
          <>
            <p>Copy these declarations to a scoped stylesheet. Replace the selector with your own preview scope.</p>
            <HighlightedCode code={css} fileName="overrides.css" label="CSS overrides" className="export-code" />
            <div className="actions">
              <CopyButton key={css} text={css} label="Copy CSS overrides" />
              <a className="text-link" href={`data:text/css;charset=utf-8,${encodeURIComponent(css)}`} download={`${part.toLowerCase()}-preview.css`}>Download CSS</a>
            </div>
          </>
        ) : <p className="empty-state">No overrides. Add a CSS value to see a scoped export here.</p>}
      </div>
      <div className="token-evidence">
        <h3>Source uses <span className="count">{evidence.length}</span></h3>
        <p className="token-role">Direct uses are in this component’s styles, shared uses come from shared rules, and composed uses come from other Kit components it renders.</p>
        <ul className="token-use-list" role="list">
          {evidence.map(({ kind, path, selector, property }) => (
            <li key={`${kind}:${path}:${selector}:${property}`}>
              <span className="token-kind">{tokenUseLabels[kind]}</span>
              <code>{property}</code>
              <code>{selector}</code>
              <a href={`${sourceRoot}/${path.split('/').map(encodeURIComponent).join('/')}`}><code>{path}</code></a>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}

function ExampleSource({ path }: { path: string }) {
  const result = useJSON<{ files: SourceFile[] }>(`./${path}`);
  const [fileIndex, setFileIndex] = useState(0);
  const file = result && 'data' in result ? result.data.files[fileIndex] : undefined;
  return (
    <div className="source panel">
      <div className="source-heading">
        <p className="eyebrow">{file?.name ?? 'Example source'}</p>
        {file && <CopyButton key={file.name} text={file.code} label={`Copy ${file.name}`} />}
      </div>
      {!result ? <p className="inline-status" role="status">Loading example source…</p>
        : file && 'data' in result ? (
          <>
            {result.data.files.length > 1 && (
              <div className="source-file">
                <Field label="Source file" layout="stacked">
                  <Select
                    value={String(fileIndex)}
                    options={result.data.files.map(({ name }, index) => ({ value: String(index), label: name }))}
                    onValueChange={(value) => setFileIndex(Number(value))}
                  />
                </Field>
              </div>
            )}
            <HighlightedCode code={file.code} fileName={file.name} />
          </>
        ) : <p className="inline-status" role="alert">Example source unavailable.</p>}
    </div>
  );
}

const componentSections = [
  ['playground', 'Playground'],
  ['source', 'Source'],
  ['tokens', 'Tokens'],
  ['props', 'Props'],
  ['usage', 'Usage'],
] as const;

type ComponentSection = (typeof componentSections)[number][0];

// An anchor of a prop or a token is in its own section; an anchor of an example is in the playground, which is also where an unknown hash lands.
function sectionForHash(hash: string): ComponentSection {
  const target = readAnchor(hash);
  if (target?.kind === 'prop') return 'props';
  if (target?.kind === 'token') return 'tokens';
  return componentSections.find(([id]) => `#${id}` === hash)?.[0] ?? 'playground';
}

function useComponentSection() {
  const [hash, setHash] = useState(() => window.location.hash);
  const section = sectionForHash(hash);
  const previousHash = useRef(hash);

  useLayoutEffect(() => {
    const previousRestoration = history.scrollRestoration;
    history.scrollRestoration = 'manual';
    function syncSection() {
      setHash(window.location.hash);
    }
    window.addEventListener('popstate', syncSection);
    window.addEventListener('hashchange', syncSection);
    return () => {
      history.scrollRestoration = previousRestoration;
      window.removeEventListener('popstate', syncSection);
      window.removeEventListener('hashchange', syncSection);
    };
  }, []);

  useLayoutEffect(() => {
    const changed = previousHash.current !== hash;
    previousHash.current = hash;
    if (hash === '#main') return;
    if (hash === '#live-preview') {
      document.getElementById('live-preview')?.scrollIntoView({ behavior: 'instant', block: 'start' });
      return;
    }
    window.scrollTo({ top: 0, behavior: 'instant' });
    if (changed) document.getElementById(`${section}-title`)?.focus({ preventScroll: true });
  }, [hash, section]);

  function navigateSection(event: MouseEvent<HTMLAnchorElement>, next: ComponentSection) {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
    event.preventDefault();
    const nextHash = `#${next}`;
    if (window.location.hash === nextHash) {
      window.scrollTo({ top: 0, behavior: 'instant' });
      document.getElementById(`${next}-title`)?.focus({ preventScroll: true });
      return;
    }
    history.pushState(null, '', nextHash);
    setHash(nextHash);
  }

  return { section, hash, navigateSection };
}

/** The example an address names, else the one the page opens on: `Default`, else `Primary`, else the first. */
function exampleFor(examples: readonly Example[], part: string, target: Target | undefined) {
  const named = target?.kind === 'example' ? examples.findIndex(({ group, name }) => group === part && exampleSlug(name) === target.name) : -1;
  if (named >= 0) return named;
  const standard = examples.findIndex(({ group, name }) => group === part && name === 'Default');
  if (standard >= 0) return standard;
  const primary = examples.findIndex(({ group, name }) => group === part && name === 'Primary');
  return primary >= 0 ? primary : 0;
}

function ComponentDoc({ part, placement, revision, catalogPart }: {
  part: string;
  placement: PartPlacement;
  revision: string;
  catalogPart: CatalogPart;
}) {
  const guide = guidance[part];
  const appearance = useAppearance();
  const { examples, propGroups, tokenUsage } = catalogPart;
  const { section, hash, navigateSection } = useComponentSection();
  const target = readAnchor(hash);
  const tokenNames = useMemo(() => [...new Set(tokenUsage.map(({ name }) => name))], [tokenUsage]);
  const [exampleIndex, setExampleIndex] = useState(() => exampleFor(examples, part, target));
  const [overrides, setOverrides] = useState<TokenValues>({});
  const [resolved, setResolved] = useState<TokenValues>({});

  // A link to another example of this component changes the address, not the component: follow it.
  useEffect(() => {
    if (target?.kind === 'example') setExampleIndex(exampleFor(examples, part, target));
  }, [hash]);

  // A link to a prop brings its row into view once the props are on the page.
  useLayoutEffect(() => {
    if (target?.kind !== 'prop') return;
    document.getElementById(anchors.prop(target.name))?.scrollIntoView({ block: 'center' });
  }, [hash, section]);
  const example = examples[exampleIndex];
  const story = `${storyPrefix(storyTitle(placement.category, placement.label, example.group !== part))}--${exampleSlug(example.name)}`;
  const revisionPath = `./revisions/${revision}`;
  const exampleOptions = examples
    .map(({ group, name }, index) => ({
      parity: group !== part,
      value: String(index),
      label: group === part ? displayName(name) : `Parity: ${displayName(name)}`,
    }))
    .sort((left, right) => Number(left.parity) - Number(right.parity));

  return (
    <article className="doc component-doc">
      <header className="component-heading">
        <p className="eyebrow"><span>{placement.section}</span> <span className="divider" aria-hidden="true">/</span> {placement.category}</p>
        <h1 id="component-title" tabIndex={-1}>{placement.label}</h1>
        <p className="summary">{guide.summary}</p>
        <details className="references-disclosure">
          <summary>References</summary>
          <nav className="doc-links" aria-label={`${part} references`}>
            <a className="text-link" href={`${revisionPath}/components/${part.toLowerCase()}.md`}>Component Markdown</a>
            <a className="text-link" href={`${revisionPath}/styling.md`}>Styling guide</a>
            <a className="text-link" href={`${revisionPath}/api.md`}>API report</a>
          </nav>
        </details>
      </header>
      <nav className="component-sections" aria-label={`${part} sections`}>
        {componentSections.map(([id, label]) => (
          <a key={id} href={`#${id}`} aria-current={section === id ? 'location' : undefined} onClick={(event) => navigateSection(event, id)}>{label}</a>
        ))}
      </nav>
      <div className="component-surface">
        <section
          id={section === 'tokens' ? 'tokens' : 'playground'}
          className={`preview-workspace${section === 'tokens' ? ' preview-workspace--tokens' : ''}`}
          aria-labelledby={`${section === 'tokens' ? 'tokens' : 'playground'}-title`}
          hidden={section !== 'playground' && section !== 'tokens'}
        >
          <h2 id="playground-title" tabIndex={-1} className="sr-only" hidden={section !== 'playground'}>Playground</h2>
          <h2 id="tokens-title" tabIndex={-1} className="sr-only" hidden={section !== 'tokens'}>Token inspector</h2>
          <div className="playground panel">
            <div className="preview-toolbar">
              <Field label="Example" layout="stacked">
                <Select value={String(exampleIndex)} options={exampleOptions} onValueChange={(value) => setExampleIndex(Number(value))} />
              </Field>
            </div>
            <div id="live-preview" className="canvas">
              <Preview part={part} group={example.group} name={example.name} appearance={appearance} overrides={overrides} tokenNames={tokenNames} onReadTokens={setResolved} />
            </div>
            <div className="example-notes" hidden={section !== 'playground'}>
              {example.caption && <p>{example.caption}</p>}
              <a className="text-link" href={`./storybook/?path=/story/${story}`}>Open {displayName(example.name)} in Storybook <span aria-hidden="true">↗</span></a>
            </div>
          </div>
          <div className="token-workspace" hidden={section !== 'tokens'}>
            <p className="section-intro">Try scoped overrides and see the effect in the live preview. Not every token affects the selected example.</p>
            {tokenNames.length > 0
              ? <Inspector part={part} revision={revision} tokenUses={tokenUsage} tokenNames={tokenNames} resolved={resolved} overrides={overrides} setOverrides={setOverrides} focus={target?.kind === 'token' ? target.name : undefined} />
              : <p className="inline-status">No token uses are recorded for this component.</p>}
          </div>
        </section>
        {section === 'source' && (
          <section id="source" aria-labelledby="source-title">
            <h2 id="source-title" tabIndex={-1} className="sr-only">Example source</h2>
            <p className="section-intro">{exampleOptions.find(({ value }) => value === String(exampleIndex))?.label}</p>
            <ExampleSource key={example.source} path={example.source} />
          </section>
        )}
        {section === 'props' && (
          <section id="props" aria-labelledby="props-title">
            <h2 id="props-title" tabIndex={-1} className="sr-only">Props reference</h2>
            {propGroups.length > 0 ? (
              <>
                <p className="section-intro props-scroll-note">Swipe or scroll across wide tables to see all columns.</p>
                <PropsReference groups={propGroups} target={target?.kind === 'prop' ? target.name : undefined} />
              </>
            ) : <p className="inline-status">No props are documented for this component.</p>}
          </section>
        )}
        {section === 'usage' && (
          <section id="usage" aria-labelledby="usage-title">
            <h2 id="usage-title" tabIndex={-1} className="sr-only">Usage guidance</h2>
            <ul className="guidance">
              {guide.guidance.map((tip) => <li key={tip}>{tip}</li>)}
            </ul>
          </section>
        )}
      </div>
    </article>
  );
}

function NotFound({ name, parts, onSelect }: { name: string; parts: string[]; onSelect: (part: string) => void }) {
  const key = name.toLowerCase().replace(/[^a-z0-9]/g, '');
  const similar = key ? parts.filter((part) => {
    const candidate = part.toLowerCase();
    return candidate.includes(key) || key.includes(candidate);
  }).slice(0, 6) : [];

  return (
    <article className="doc not-found" role="alert">
      <h1 id="component-title" tabIndex={-1}>Component not found</h1>
      <p className="summary">The Kit has no component named <code>{name}</code>.</p>
      {similar.length > 0 ? (
        <>
          <p className="section-intro">Did you mean:</p>
          <ul className="not-found-links">
            {similar.map((part) => (
              <li key={part}>
                <a className="text-link" href={componentHref(part)} onClick={(event) => {
                  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
                  event.preventDefault();
                  onSelect(part);
                }}>{part}</a>
              </li>
            ))}
          </ul>
        </>
      ) : <p className="section-intro">Pick a component from the list.</p>}
    </article>
  );
}

const repository = 'https://github.com/omniviewdev/omniview';

/** Every address the header and the drawer point at, for the part on screen (if any). */
function siteLinks(nav: NavFile, part: string | undefined, placement: PartPlacement | undefined, catalogPart: CatalogPart | undefined): SiteLinks {
  const { revision } = nav;
  const pinned = `revisions/${revision}`;
  const sections: SiteLink[] = [
    ['components', 'Components'],
    ['foundations', 'Foundations'],
  ].flatMap(([id, label]) => {
    const first = nav.sections.find((section) => section.id === id)?.categories.flatMap((category) => category.parts).find(({ hidden }) => !hidden);
    return first ? [{ id, label, href: componentHref(first.part), current: placement?.sectionId === id }] : [];
  });
  const story = part && placement ? catalogPart?.examples.find(({ group }) => group === part) : undefined;
  return {
    primary: revision ? [...sections, { id: 'guides', label: 'Guides', href: `${pinned}/styling.md`, current: false }] : [],
    storybook: part && placement && story
      ? `./storybook/?path=/story/${storyPrefix(storyTitle(placement.category, placement.label, false))}--${exampleSlug(story.name)}`
      : './storybook/',
    github: `${repository}/tree/${revision || 'main'}/packages/kit${part ? `/src/components/${part}` : ''}`,
    source: `${repository}/tree/${revision || 'main'}/packages/kit`,
    api: `${pinned}/api.md`,
    llms: './llms.txt',
    ...(part ? { markdown: `${pinned}/components/${part.toLowerCase()}.md` } : {}),
  };
}

function App() {
  const catalogResult = useJSON<Catalog>('./catalog.json');
  const navResult = useJSON<NavFile>('./nav.json');
  const loaded = catalogResult && navResult;
  const catalog = catalogResult && 'data' in catalogResult ? catalogResult.data : undefined;
  const nav = navResult && 'data' in navResult ? navResult.data : undefined;
  const placements = useMemo(() => indexNav(nav ?? noNav), [nav]);
  const [requested, setRequested] = useState(readComponent);
  const [searching, setSearching] = useState(false);
  const moveFocus = useRef(false);
  const drawer = useRef<HTMLDialogElement>(null);
  const parts = catalog ? Object.keys(catalog.parts) : [];
  // A name matches whatever its case: `?component=datatable` is DataTable. No name at all is the first component; a name that matches none is "not found".
  const part = requested ? parts.find((name) => name.toLowerCase() === requested.toLowerCase()) : parts[0];
  const missing = catalog && requested && !part ? requested : undefined;
  const selectedPart = part ? catalog?.parts[part] : undefined;
  const links = useMemo(() => siteLinks(nav ?? noNav, part, part ? placements.get(part) : undefined, selectedPart), [nav, part, placements, selectedPart]);

  const openSearch = useCallback(() => setSearching(true), []);
  const toggleSearch = useCallback(() => setSearching((open) => !open), []);
  useSearchShortcut(toggleSearch, openSearch);
  useWarmSearch(nav?.revision);

  useEffect(() => {
    function syncLocation() {
      setRequested(readComponent());
    }
    window.addEventListener('popstate', syncLocation);
    return () => window.removeEventListener('popstate', syncLocation);
  }, []);

  useEffect(() => {
    document.title = part ? `${placements.get(part)?.label ?? part} · Omniview Kit` : missing ? 'Component not found · Omniview Kit' : 'Omniview Kit';
  }, [part, missing, placements]);

  useEffect(() => {
    // Show the name the page uses, not the case the link had.
    if (part && requested && part !== requested) history.replaceState(null, '', `${componentHref(part)}${window.location.hash}`);
  }, [part, requested]);

  useLayoutEffect(() => {
    if (moveFocus.current) {
      moveFocus.current = false;
      focusComponent();
    }
  }, [requested]);

  function focusComponent() {
    // An address that points at a prop has the page scroll to its row.
    if (readAnchor(window.location.hash)?.kind !== 'prop') window.scrollTo({ top: 0, behavior: 'instant' });
    document.getElementById('component-title')?.focus({ preventScroll: true });
  }

  function navigate(name: string) {
    if (part === name) {
      focusComponent();
      return;
    }
    history.pushState(null, '', componentHref(name));
    moveFocus.current = true;
    setRequested(name);
  }

  // A page of this app is reached without a reload: the address changes, and the page and the component read it again, as they do for Back.
  function go(href: string) {
    if (!href.startsWith('?')) {
      window.location.assign(href);
      return;
    }
    const [query, anchor] = href.slice(1).split('#');
    const component = new URLSearchParams(query).get('component');
    const same = component?.toLowerCase() === readComponent()?.toLowerCase();
    if (!same) moveFocus.current = true;
    history.pushState(null, '', href);
    window.dispatchEvent(new PopStateEvent('popstate'));
    // The component that is already open, with no anchor to go to, starts over at its title.
    if (same && !anchor) focusComponent();
  }

  const sections = <PrimaryNav className="site-sections" links={links.primary} onGo={go} />;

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
        onGo={go}
        onSearch={openSearch}
        onWarmSearch={() => nav && loadSearch(nav.revision, 'core')}
        onOpenNav={() => openNavDrawer(drawer.current)}
      />
      <main id="main" className="shell main-shell" tabIndex={-1}>
        <ComponentRail nav={nav ?? noNav} part={part} onSelect={navigate} heading={sections} />
        {!loaded ? <p className="load-status" role="status">Loading the component catalog…</p>
          : catalog && nav && missing !== undefined ? <NotFound name={missing} parts={parts} onSelect={navigate} />
          : catalog && nav && part && selectedPart ? <ComponentDoc key={part} part={part} placement={placements.get(part)!} revision={catalog.revision} catalogPart={selectedPart} />
          : <p className="load-status" role="alert">Component catalog unavailable.</p>}
      </main>
      <NavDrawer drawer={drawer} nav={nav ?? noNav} part={part} onSelect={navigate} heading={sections} footer={<ResourceLinks links={links} />} />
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

createRoot(document.getElementById('root')!).render(<Root />);
