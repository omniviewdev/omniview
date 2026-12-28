import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
  type RefObject,
} from 'react';
import { Count, Icon, IconButton, SearchField } from '@omniviewdev/kit';
import type { NavFile, NavFilePage } from '../scripts/nav';
import { Glyph } from './Glyph';
import { componentPath } from './links';
import { isPlainClick, PageLink } from './PageLink';

export const noNav: NavFile = { revision: '', version: '', sections: [] };

/** A page that is not a component's, as a link: its path is empty for the overview, and ends with a slash for the rest. */
export const pageHref = (page: Pick<NavFilePage, 'path'>) => (page.path ? `${page.path}/` : '');

export type PartPlacement = {
  section: string;
  sectionId: string;
  category: string;
  categoryId: string;
  /** The glyph of the category. */
  categoryIcon: string;
  label: string;
  /** The glyph of the part: its own, else its category's. */
  icon: string;
  summary: string;
  slug: string;
};

/** Where each part sits in the sidebar: its section, category and display name, with the glyphs of both. */
export function indexNav(nav: NavFile): Map<string, PartPlacement> {
  return new Map(
    nav.sections.flatMap((section) =>
      section.categories.flatMap((category) =>
        category.parts.map(
          (entry) =>
            [
              entry.part,
              {
                section: section.label,
                sectionId: section.id,
                category: category.label,
                categoryId: category.id,
                categoryIcon: category.icon,
                label: entry.label,
                icon: entry.icon,
                summary: entry.summary,
                slug: entry.slug,
              },
            ] as const,
        ),
      ),
    ),
  );
}

// Which categories are open is remembered across visits. The rail and the drawer show the same state.
const openKey = 'kit-docs:open-categories';
let openCategories: ReadonlySet<string> = readOpen();
const openListeners = new Set<() => void>();

function readOpen(): Set<string> {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(openKey) ?? '[]');
    return new Set(
      Array.isArray(stored) ? stored.filter((id): id is string => typeof id === 'string') : [],
    );
  } catch {
    return new Set();
  }
}

function setCategoryOpen(id: string, open: boolean) {
  if (openCategories.has(id) === open) return;
  const next = new Set(openCategories);
  if (open) next.add(id);
  else next.delete(id);
  openCategories = next;
  try {
    localStorage.setItem(openKey, JSON.stringify([...next]));
  } catch {
    // The state stays for this visit when storage is unavailable.
  }
  for (const listener of openListeners) listener();
}

const subscribeOpen = (listener: () => void) => {
  openListeners.add(listener);
  return () => void openListeners.delete(listener);
};

// Scroll the list, and only the list, so the current component is in view. A link already in view stays where it is.
function revealCurrent(results: Element | null) {
  const link = results?.querySelector('[aria-current="page"]');
  if (!results || !link) return;
  const box = results.getBoundingClientRect();
  const row = link.getBoundingClientRect();
  if (row.height === 0 || (row.top >= box.top && row.bottom <= box.bottom)) return;
  results.scrollTop += row.top - box.top - (box.height - row.height) / 2;
}

type FinderProps = {
  nav: NavFile;
  /** The component on screen, if it is a component's page. */
  part: string | undefined;
  /** The page on screen, if it is a page that is not a component's. */
  pageId?: string | undefined;
  /** Go to a page, by its path under the site root. */
  onSelect: (path: string) => void;
  /** What sits above the list: the sections of the site, where the header has no room for them. */
  heading?: ReactNode;
};

const searchKey = (text: string) => text.toLowerCase().replace(/[^a-z0-9]/g, '');

/** The sidebar: the pages of each section, a field that narrows them and the categories where they stand, and the categories, which open and close. Global search is the dialog (`⌘K`); this finds a page or a part by its name or its category. */
export function LibraryFinder({ nav, part, pageId, onSelect, heading }: FinderProps) {
  const [query, setQuery] = useState('');
  const idPrefix = useId();
  const results = useRef<HTMLDivElement>(null);
  const open = useSyncExternalStore(subscribeOpen, () => openCategories);
  const terms = query.toLowerCase().match(/[a-z0-9]+/g) ?? [];
  const searching = terms.length > 0;
  const placements = useMemo(() => indexNav(nav), [nav]);
  const activeCategory = part ? placements.get(part)?.categoryId : undefined;
  const sections = nav.sections
    .map((section) => {
      const pages = section.pages.filter(
        (page) => !searching || terms.every((term) => searchKey(page.label).includes(term)),
      );
      return {
        ...section,
        pages,
        categories: section.categories
          .map((category) => {
            const visible = category.parts.filter(({ hidden }) => !hidden);
            const categoryKey = searchKey(category.label);
            const matches = visible.filter((entry) => {
              const nameKey = searchKey(entry.label) + searchKey(entry.part);
              return terms.every((term) => nameKey.includes(term) || categoryKey.includes(term));
            });
            return { ...category, visible, matches };
          })
          .filter(({ visible, matches }) => (searching ? matches.length > 0 : visible.length > 0)),
      };
    })
    .filter(({ pages, categories }) => pages.length > 0 || categories.length > 0);
  const total = nav.sections.reduce(
    (sum, { pages, categories }) =>
      sum +
      pages.length +
      categories.reduce(
        (inner, { parts }) => inner + parts.filter(({ hidden }) => !hidden).length,
        0,
      ),
    0,
  );
  const matchCount = sections.reduce(
    (sum, { pages, categories }) =>
      sum + pages.length + categories.reduce((inner, { matches }) => inner + matches.length, 0),
    0,
  );
  const expanded = (id: string) => searching || open.has(id);

  // The current component's category opens when the component changes; every other category keeps its state.
  useEffect(() => {
    if (activeCategory) setCategoryOpen(activeCategory, true);
  }, [activeCategory, part]);
  const activeOpen = activeCategory === undefined || expanded(activeCategory);
  useEffect(() => revealCurrent(results.current), [part, pageId, activeOpen]);

  return (
    <nav className="library-finder" aria-label="Pages and components">
      {heading}
      <SearchField
        label="Filter pages and components"
        value={query}
        placeholder="Filter pages and components"
        onValueChange={setQuery}
        onSubmit={() => {
          if (!searching) return;
          // The first thing the list shows: a section's pages come before its categories.
          for (const section of sections) {
            const page = section.pages[0];
            const entry = section.categories.find(({ matches }) => matches.length > 0)?.matches[0];
            if (page) return onSelect(pageHref(page));
            if (entry) return onSelect(componentPath(entry.slug));
          }
        }}
      />
      <p className="inline-status library-finder-status" role="status">
        {total > 0 &&
          (matchCount === 0 ? 'Nothing matches.' : searching ? `${matchCount} found` : '')}
      </p>
      <div className="library-finder-results" ref={results}>
        {sections.map((section) => (
          <div className="library-finder-section" key={section.id}>
            <h2 className="eyebrow">{section.label}</h2>
            {section.pages.length > 0 && (
              <ul
                className="library-finder-pages"
                role="list"
                aria-label={`${section.label} pages`}
              >
                {section.pages.map((page) => (
                  <li key={page.id}>
                    <PageLink
                      to={pageHref(page)}
                      aria-current={pageId === page.id ? 'page' : undefined}
                    >
                      <span>{page.label}</span>
                      {page.count !== undefined && <Count value={page.count} />}
                    </PageLink>
                  </li>
                ))}
              </ul>
            )}
            {section.categories.map((category) => {
              const shown = searching ? category.matches : category.visible;
              const isOpen = expanded(category.id);
              const listId = `${idPrefix}-${category.id}`;
              return (
                <div className="library-finder-group" key={category.id}>
                  <h3>
                    <button
                      type="button"
                      className="library-finder-toggle"
                      data-category={category.id}
                      aria-expanded={isOpen}
                      aria-controls={listId}
                      onClick={() => setCategoryOpen(category.id, !isOpen)}
                    >
                      <Icon name={isOpen ? 'chevron-down' : 'chevron-right'} size={12} />
                      <span className="library-finder-glyph">
                        <Glyph name={category.icon} />
                      </span>
                      <span className="library-finder-category">{category.label}</span>
                      <Count value={shown.length} />
                    </button>
                  </h3>
                  <ul
                    className="library-finder-links"
                    id={listId}
                    hidden={!isOpen}
                    role="list"
                    aria-label={category.label}
                  >
                    {shown.map((entry) => (
                      <li key={entry.part}>
                        <PageLink
                          to={componentPath(entry.slug)}
                          aria-current={part === entry.part ? 'page' : undefined}
                        >
                          {entry.label}
                        </PageLink>
                      </li>
                    ))}
                  </ul>
                </div>
              );
            })}
          </div>
        ))}
      </div>
    </nav>
  );
}

export function ComponentRail(props: FinderProps) {
  return (
    <aside className="library-rail">
      <LibraryFinder {...props} />
    </aside>
  );
}

/** Open the drawer on the current component. */
export function openNavDrawer(drawer: HTMLDialogElement | null) {
  if (!drawer || drawer.open) return;
  drawer.showModal();
  revealCurrent(drawer.querySelector('.library-finder-results'));
  // Opening navigation to browse should not bring up a phone keyboard over the list.
  if (!window.matchMedia('(pointer: coarse)').matches) drawer.querySelector('input')?.focus();
}

/** The same list opens from the header's navigation button when the rail is hidden. */
export function NavDrawer({
  drawer,
  footer,
  onSelect,
  ...props
}: FinderProps & { drawer: RefObject<HTMLDialogElement | null>; footer?: ReactNode }) {
  const dialogId = useId();

  useEffect(() => {
    function close() {
      drawer.current?.close();
    }
    window.addEventListener('popstate', close);
    return () => window.removeEventListener('popstate', close);
  }, [drawer]);

  return (
    <dialog
      className="library-finder-dialog"
      ref={drawer}
      aria-labelledby={dialogId}
      onClickCapture={(event) => {
        // The current page's own link does not change the address or dispatch popstate.
        if (
          isPlainClick(event) &&
          event.target instanceof Element &&
          event.target.closest('.library-finder a')
        )
          drawer.current?.close();
      }}
      onClick={(event) => {
        // A press on the backdrop is a press on the dialog itself.
        if (event.target === event.currentTarget) drawer.current?.close();
      }}
    >
      <div className="library-finder-drawer">
        <header className="library-finder-heading">
          <h2 id={dialogId}>Omniview Kit</h2>
          <IconButton
            icon="close"
            label="Close navigation"
            variant="ghost"
            onClick={() => drawer.current?.close()}
          />
        </header>
        <LibraryFinder
          {...props}
          onSelect={(path) => {
            drawer.current?.close();
            onSelect(path);
          }}
        />
        {footer}
      </div>
    </dialog>
  );
}
