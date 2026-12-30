import {
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type PointerEvent,
  type ReactNode,
} from 'react';
import { Icon, IconButton, KeyHint, isIconName, type IconName } from '@omniviewdev/kit';
import { Glyph } from '../Glyph';
import type { PartPlacement } from '../LibraryFinder';
import { ThemeSwatch } from '../ThemeSwatch';
import { siteURL } from '../site';
import {
  SCOPES,
  highlight,
  matchTerms,
  search,
  suggest,
  type GroupId,
  type ScopeId,
  type Stored,
} from './engine';
import { KIND_ICON, KIND_LABEL, hrefOf, payloadOf } from './targets';
import { isApple, loadSearch, readRecents, rememberRecent, useShards } from './useSearch';
import './search.css';

/** How many rows a group shows beside the others; a scope shows everything it has, up to this many. */
const GROUP_ROWS = 5;
const SCOPE_ROWS = 200;

const scopeOfGroup: Readonly<Record<GroupId, ScopeId>> = {
  components: 'components',
  examples: 'examples',
  api: 'api',
  tokens: 'tokens',
  icons: 'icons',
  themes: 'themes',
  guides: 'guides',
  usage: 'guides',
};

/** What a row is: a record to open, a scope to switch to, or a spelling to try. */
type Entry =
  | { type: 'hit'; hit: Stored }
  | { type: 'scope'; scope: ScopeId; label: string; icon: IconName; detail?: string }
  | { type: 'suggest'; text: string };

type Section = { id: string; label: string; entries: Entry[]; note?: string };

const jumps: readonly { scope: ScopeId; label: string; icon: IconName }[] = [
  { scope: 'components', label: 'All components', icon: 'layout-grid' },
  { scope: 'tokens', label: 'Tokens', icon: 'paintbrush' },
  { scope: 'icons', label: 'Icons', icon: 'star' },
  { scope: 'themes', label: 'Themes', icon: 'circle-half' },
];

function Marked({ text, terms }: { text: string; terms: readonly string[] }) {
  return (
    <>
      {highlight(text, terms).map((segment, index) =>
        segment.hit ? <mark key={index}>{segment.text}</mark> : segment.text,
      )}
    </>
  );
}

/** The value of a token in the theme the page has now, and whether it is a colour, to draw a swatch. */
function tokenReading(name: string) {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return { value, color: value !== '' && CSS.supports('color', value) };
}

type RowProps = {
  entry: Entry;
  /** The address of a hit, which makes its row a link: a ⌘ or Ctrl click and a middle click open it in a tab, as on any link. */
  href: string | undefined;
  id: string;
  active: boolean;
  terms: readonly string[];
  placements: ReadonlyMap<string, PartPlacement>;
  onPointerMove: (event: PointerEvent) => void;
  onClick: (event: MouseEvent) => void;
  onAuxClick: (event: MouseEvent) => void;
};

function SearchRow({
  entry,
  href,
  id,
  active,
  terms,
  placements,
  onPointerMove,
  onClick,
  onAuxClick,
}: RowProps) {
  let lead: ReactNode;
  let name: ReactNode;
  let sub: ReactNode;
  let detail: ReactNode;
  let kind: ReactNode;
  if (entry.type === 'hit') {
    const { hit } = entry;
    const part = hit.p === undefined ? undefined : placements.get(hit.p);
    const owner = part?.label ?? hit.p;
    lead = <Icon name={KIND_ICON[hit.k]} />;
    name = <Marked text={hit.n} terms={terms} />;
    kind = KIND_LABEL[hit.k];
    switch (hit.k) {
      case 'component':
        // The part's own glyph leads the row; its category, with the category's glyph, says where it is listed.
        if (part) lead = <Glyph name={part.icon} />;
        sub = part && (
          <span className="search-row-category">
            <Glyph name={part.categoryIcon} size={12} />
            <span>{part.category}</span>
          </span>
        );
        detail = part && <Marked text={part.summary} terms={terms} />;
        break;
      case 'example':
        sub = `${owner} › Examples`;
        break;
      case 'prop':
        sub = `${owner} › Props`;
        detail = <code>{hit.d}</code>;
        break;
      case 'export':
        sub = `${hit.a} · ${hit.s}`;
        break;
      case 'token': {
        const { value, color } = tokenReading(hit.n);
        lead = color ? (
          <span className="search-swatch" style={{ backgroundColor: `var(${hit.n})` }} />
        ) : (
          <Icon name="ruler" />
        );
        sub = <code>{value}</code>;
        detail = hit.u ? `used by ${hit.u}` : undefined;
        break;
      }
      case 'icon':
        lead = isIconName(hit.n) ? <Icon name={hit.n} /> : undefined;
        break;
      case 'theme':
        lead = hit.a ? <ThemeSwatch id={hit.a} /> : undefined;
        sub = hit.s;
        break;
      case 'guide':
        sub = hit.p;
        detail = hit.d && <Marked text={hit.d} terms={terms} />;
        break;
      case 'usage':
        sub = `${owner} › Usage`;
        break;
    }
  } else if (entry.type === 'scope') {
    lead = <Icon name={entry.icon} />;
    name = entry.label;
    detail = entry.detail;
  } else {
    lead = <Icon name="search" />;
    name = (
      <>
        Did you mean <strong>{entry.text}</strong>?
      </>
    );
  }
  const content = (
    <>
      <span className="search-row-lead" aria-hidden="true">
        {lead}
      </span>
      <span className="search-row-name">
        {kind && <span className="sr-only">{kind} </span>}
        {name}
      </span>
      {sub !== undefined && sub !== '' && <span className="search-row-sub">{sub}</span>}
      {detail !== undefined && detail !== '' && <span className="search-row-detail">{detail}</span>}
      <kbd className="search-row-enter" aria-hidden="true">
        ↵
      </kbd>
    </>
  );
  const shared = {
    id,
    role: 'option',
    'aria-selected': active,
    className: 'search-row',
    'data-active': active ? '' : undefined,
    'data-kind': entry.type === 'hit' ? entry.hit.k : entry.type,
    onPointerMove,
    onClick,
    onAuxClick,
  };
  return href === undefined ? (
    <div {...shared}>{content}</div>
  ) : (
    <a {...shared} href={href} target="_blank" rel="noopener" tabIndex={-1} draggable={false}>
      {content}
    </a>
  );
}

type Props = {
  open: boolean;
  onClose: () => void;
  revision: string;
  placements: ReadonlyMap<string, PartPlacement>;
  /** Go to a page or a file of the site, by its path under the site root. */
  onGo: (path: string) => void;
};

export function SearchDialog({ open, onClose, ...props }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);

  useLayoutEffect(() => {
    const element = dialog.current;
    if (!element) return;
    if (open && !element.open) {
      element.showModal();
      element.querySelector('input')?.focus();
    } else if (!open && element.open) {
      element.close();
    }
  }, [open]);

  return (
    <dialog
      ref={dialog}
      className="search-dialog"
      aria-label="Search"
      onClose={onClose}
      onClick={(event) => {
        // A press on the backdrop is a press on the dialog itself: the panel fills it.
        if (event.target === event.currentTarget) onClose();
      }}
    >
      {open && <SearchBody {...props} onClose={onClose} />}
    </dialog>
  );
}

function SearchBody({ revision, placements, onGo, onClose }: Omit<Props, 'open'>) {
  const { shards, failed } = useShards();
  const [query, setQuery] = useState('');
  const [chip, setChip] = useState<ScopeId>('all');
  const [active, setActive] = useState(0);
  const [notice, setNotice] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const activeScope = useRef<HTMLButtonElement>(null);
  const pointer = useRef({ x: -1, y: -1 });
  const listId = useId();
  const [recents] = useState(readRecents);

  useEffect(() => loadSearch(revision, 'core'), [revision]);
  const wantsApi = query.trim() !== '' || chip === 'api' || chip === 'guides';
  useEffect(() => {
    if (wantsApi) loadSearch(revision, 'api');
  }, [revision, wantsApi]);
  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(''), 2200);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const browsing = query.trim() === '' && chip === 'all';
  const outcome = useMemo(
    () => (browsing ? undefined : search(shards, query, chip)),
    [browsing, shards, query, chip],
  );
  const shownChip = outcome?.parsed.prefix?.scope ?? chip;
  useLayoutEffect(() => {
    activeScope.current?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }, [shownChip]);
  const scoped = shownChip !== 'all';
  const terms = useMemo(() => matchTerms(outcome?.parsed.text ?? ''), [outcome]);

  const sections = useMemo((): Section[] => {
    if (!outcome) {
      return [
        ...(recents.length
          ? [
              {
                id: 'recent',
                label: 'Recent',
                entries: recents.map((hit): Entry => ({ type: 'hit', hit })),
              },
            ]
          : []),
        {
          id: 'jump',
          label: 'Jump to',
          entries: jumps.map((jump): Entry => ({ type: 'scope', ...jump })),
        },
      ];
    }
    const found: Section[] = [];
    if (outcome.top)
      found.push({ id: 'top', label: 'Top hit', entries: [{ type: 'hit', hit: outcome.top }] });
    for (const group of outcome.groups) {
      const entries = group.hits
        .slice(0, scoped ? SCOPE_ROWS : GROUP_ROWS)
        .map((hit): Entry => ({ type: 'hit', hit }));
      const hidden = group.hits.length - entries.length;
      // The top hit may be the whole of its group.
      if (entries.length === 0) continue;
      if (hidden > 0 && !scoped)
        entries.push({
          type: 'scope',
          scope: scopeOfGroup[group.id],
          label: `Show all ${group.count}`,
          icon: 'list',
          detail: group.label,
        });
      found.push({
        id: group.id,
        label: group.label,
        entries,
        ...(hidden > 0 && scoped
          ? { note: `Showing ${entries.length} of ${group.count}. Type to narrow.` }
          : {}),
      });
    }
    if (found.length === 0 && !outcome.pending) {
      const entries = suggest(shards, query).map((text): Entry => ({ type: 'suggest', text }));
      if (scoped)
        entries.push({ type: 'scope', scope: 'all', label: 'Search everything', icon: 'search' });
      if (entries.length) found.push({ id: 'help', label: 'Try', entries });
    }
    return found;
  }, [outcome, recents, scoped, shards, query]);

  const entries = sections.flatMap((section) => section.entries);
  const starts = sections.map((_, index) =>
    sections.slice(0, index).reduce((sum, { entries: before }) => sum + before.length, 0),
  );
  const current = Math.min(active, Math.max(entries.length - 1, 0));
  const rowId = (index: number) => `${listId}-${index}`;
  const message = failed.includes('core')
    ? 'Search is unavailable: the index did not load.'
    : outcome?.total === 0
      ? outcome.pending || !shards.core
        ? 'Loading the index…'
        : `No results for “${query.trim()}”.`
      : undefined;
  const status =
    message ?? (outcome ? `${outcome.total} ${outcome.total === 1 ? 'result' : 'results'}` : '');

  const reveal = useEffectEvent(() => {
    const row = document.getElementById(rowId(current));
    if (!row) return;
    // The first row of a group brings its heading along.
    (starts.includes(current) ? (row.parentElement?.firstElementChild ?? row) : row).scrollIntoView(
      { block: 'nearest' },
    );
  });
  useLayoutEffect(() => reveal(), [current, entries.length]);

  function choose(scope: ScopeId) {
    setChip(scope);
    if (outcome?.parsed.prefix) setQuery(outcome.parsed.text);
    setActive(0);
    input.current?.focus();
  }

  function open(hit: Stored, mode: 'same' | 'copy') {
    const href = hrefOf(hit);
    const absolute = siteURL(href).href;
    if (mode === 'copy') {
      const payload = payloadOf(hit, absolute);
      navigator.clipboard.writeText(payload).then(
        () => setNotice(`Copied ${payload}`),
        () => setNotice('The clipboard is unavailable'),
      );
      return;
    }
    rememberRecent(hit);
    onClose();
    onGo(href);
  }

  function activate(index: number, mode: 'same' | 'tab' | 'copy') {
    const entry = entries[index];
    if (!entry) return;
    if (entry.type === 'hit') {
      // The row is a link: a click with the new-tab key lets the browser open it, as for a pointer.
      if (mode === 'tab') {
        document
          .getElementById(rowId(index))
          ?.dispatchEvent(
            new MouseEvent('click', {
              bubbles: true,
              cancelable: true,
              metaKey: isApple,
              ctrlKey: !isApple,
            }),
          );
      } else open(entry.hit, mode);
    } else if (entry.type === 'scope') choose(entry.scope);
    else {
      setQuery(entry.text);
      setActive(0);
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    const last = Math.max(entries.length - 1, 0);
    const go = (index: number) => {
      event.preventDefault();
      setActive(index);
    };
    switch (event.key) {
      case 'ArrowDown':
        return go(current >= last ? 0 : current + 1);
      case 'ArrowUp':
        return go(current <= 0 ? last : current - 1);
      case 'PageDown':
        return go(starts.find((start) => start > current) ?? last);
      case 'PageUp':
        return go([...starts].reverse().find((start) => start < current) ?? 0);
      case 'Home':
        return event.shiftKey ? undefined : go(0);
      case 'End':
        return event.shiftKey ? undefined : go(last);
      case 'Enter':
        event.preventDefault();
        return activate(
          current,
          event.metaKey || event.ctrlKey ? 'tab' : event.altKey ? 'copy' : 'same',
        );
      case 'Tab': {
        event.preventDefault();
        const ids = SCOPES.map(({ id }) => id);
        return choose(
          ids[(ids.indexOf(shownChip) + (event.shiftKey ? -1 : 1) + ids.length) % ids.length],
        );
      }
      case 'Backspace':
        if (query === '' && chip !== 'all') {
          event.preventDefault();
          choose('all');
        }
        return;
    }
  }

  let index = -1;
  return (
    <div
      className="search-panel"
      onKeyDown={(event) => {
        // Escape clears what was typed, wherever the focus is, and only then closes.
        if (event.key === 'Escape' && query !== '') {
          event.preventDefault();
          event.stopPropagation();
          setQuery('');
          setActive(0);
          input.current?.focus();
        }
      }}
    >
      <div className="search-input-row">
        <Icon name="search" />
        <input
          ref={input}
          className="search-input"
          type="text"
          role="combobox"
          aria-label="Search components, props, tokens and more"
          aria-expanded={entries.length > 0}
          aria-controls={listId}
          aria-activedescendant={entries.length > 0 ? rowId(current) : undefined}
          aria-autocomplete="list"
          placeholder="Search components, props, tokens…"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setActive(0);
          }}
          onKeyDown={onKeyDown}
        />
        <KeyHint keys="Escape" />
        <IconButton
          data-search-close=""
          icon="close"
          label="Close search"
          variant="ghost"
          onClick={onClose}
        />
      </div>
      <div className="search-scopes" role="group" aria-label="Scope">
        {SCOPES.map(({ id, label }) => (
          <button
            key={id}
            ref={shownChip === id ? activeScope : undefined}
            type="button"
            tabIndex={-1}
            className="search-scope"
            aria-pressed={shownChip === id}
            onClick={() => choose(id)}
          >
            {label}
          </button>
        ))}
      </div>
      {message && (
        <p className="search-empty" role={failed.includes('core') ? 'alert' : undefined}>
          {message}
        </p>
      )}
      <div
        className="search-results"
        id={listId}
        role="listbox"
        aria-label="Results"
        onMouseLeave={() => {
          pointer.current = { x: -1, y: -1 };
        }}
      >
        {sections.map((section) => (
          <div
            className="search-group"
            role="group"
            aria-labelledby={`${listId}-${section.id}`}
            key={section.id}
          >
            <div className="search-group-label" id={`${listId}-${section.id}`}>
              {section.label}
            </div>
            {section.entries.map((entry) => {
              const at = ++index;
              const key =
                entry.type === 'hit'
                  ? `${entry.hit.k}:${entry.hit.p ?? ''}:${entry.hit.n}`
                  : entry.type === 'scope'
                    ? `scope:${entry.scope}`
                    : `suggest:${entry.text}`;
              return (
                <SearchRow
                  key={key}
                  entry={entry}
                  href={entry.type === 'hit' ? siteURL(hrefOf(entry.hit)).href : undefined}
                  id={rowId(at)}
                  active={at === current}
                  terms={terms}
                  placements={placements}
                  onPointerMove={(event) => {
                    // A list that scrolls under a still pointer must not take the selection from the keys.
                    if (event.clientX === pointer.current.x && event.clientY === pointer.current.y)
                      return;
                    pointer.current = { x: event.clientX, y: event.clientY };
                    setActive(at);
                  }}
                  onClick={(event) => {
                    // The new-tab click is the browser's, as is the middle one: the link opens, and the row only remembers it.
                    if (entry.type === 'hit' && (event.metaKey || event.ctrlKey))
                      rememberRecent(entry.hit);
                    else {
                      event.preventDefault();
                      activate(at, event.altKey ? 'copy' : 'same');
                    }
                  }}
                  onAuxClick={(event) => {
                    if (event.button === 1 && entry.type === 'hit') rememberRecent(entry.hit);
                  }}
                />
              );
            })}
            {section.note && <div className="search-note">{section.note}</div>}
          </div>
        ))}
      </div>
      {outcome?.pending && entries.length > 0 && !failed.includes('api') && (
        <p className="search-pending">Loading props and API…</p>
      )}
      <div className="sr-only" role="status" aria-live="polite">
        {notice || status}
      </div>
      <footer className="search-footer">
        {notice ? (
          <span className="search-notice">
            <Icon name="check" /> {notice}
          </span>
        ) : (
          <>
            <KeyHint keys="↑↓" label="move" />
            <KeyHint keys="Tab" label="scope" />
            <KeyHint keys="Enter" label="open" />
            <KeyHint keys="Mod+Enter" label="new tab" />
            <KeyHint keys="Alt+Enter" label="copy" />
            <KeyHint keys="Escape" label="close" />
          </>
        )}
      </footer>
    </div>
  );
}
