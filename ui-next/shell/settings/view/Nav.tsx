import {
  createMatcher,
  focusEntry,
  Highlight,
  RovingGroup,
  SearchField,
  Text,
  Tree,
  type Matcher,
  type TreeNode,
} from '@omniviewdev/kit';
import { allGroupIds, revealed } from '@omniviewdev/kit/tree';
import { useMemo, useRef, useState, useSyncExternalStore, type FocusEvent } from 'react';
import type { PageView } from './Page';
import styles from './Nav.module.css';

/** Inventory progress and retry actions are not pages and never become search hits. */
export type NavNotice = {
  readonly id: string;
  readonly label: string;
  readonly retry?: () => void;
};

type NavProps = {
  readonly pages: readonly PageView[];
  readonly selected: string | undefined;
  readonly notices: readonly NavNotice[];
  readonly onSelect: (id: string) => void;
  readonly onResult: (id: string, field: string | undefined, matcher: Matcher | undefined) => void;
};

type NavNode = TreeNode & { readonly children?: readonly NavNode[] };

/** The pages of one branch as a forest: a page whose `parent` names another page of the branch nests under it; any other is top level. Roots keep their order unless `byTitle`. */
function forestOf(
  pages: readonly PageView[],
  modified: ReadonlySet<string>,
  byTitle: boolean,
): readonly NavNode[] {
  const ids = new Set(pages.map((page) => page.id));
  const kids = new Map<string, PageView[]>();
  const roots: PageView[] = [];
  for (const page of pages) {
    if (
      page.parent !== undefined &&
      page.parent !== '' &&
      page.parent !== page.id &&
      ids.has(page.parent)
    ) {
      const list = kids.get(page.parent) ?? [];
      list.push(page);
      kids.set(page.parent, list);
    } else {
      roots.push(page);
    }
  }

  if (byTitle) {
    roots.sort((a, b) => a.title.localeCompare(b.title));
  }

  const build = (page: PageView, depth: number, trail: ReadonlySet<string>): NavNode => {
    const own = trail.has(page.id) ? undefined : kids.get(page.id);
    const next = new Set(trail).add(page.id);
    const children = own?.map((child) => build(child, depth + 1, next));
    return {
      id: page.id,
      label: page.title,
      ...(modified.has(page.id) ? { modified: true } : {}),
      ...(children !== undefined && children.length > 0 ? { children } : {}),
    };
  };

  return roots.map((page) => build(page, 0, new Set()));
}

/** The ids of the pages that hold a value that differs from its default, or a draft: the dot of their row. One string per form, so the snapshot is stable until a page changes. */
function modifiedKeyOf(pages: readonly PageView[]): string {
  const ids: string[] = [];
  for (const page of pages) {
    for (const id of page.fields) {
      const field = page.form.field(id);
      if (field !== undefined && field.visible && (field.modified || field.dirty)) {
        ids.push(page.id);
        break;
      }
    }
  }

  return ids.join('\n');
}

function useModified(pages: readonly PageView[]): ReadonlySet<string> {
  const store = useMemo(() => {
    const forms = new Map<PageView['form'], PageView[]>();
    for (const page of pages) {
      forms.set(page.form, [...(forms.get(page.form) ?? []), page]);
    }

    return {
      subscribe: (changed: () => void) => {
        const stops = [...forms].map(([form, own]) =>
          form.subscribeTo(() => modifiedKeyOf(own), changed),
        );
        return () => {
          for (const stop of stops) {
            stop();
          }
        };
      },
      read: () => modifiedKeyOf(pages),
    };
  }, [pages]);
  const key = useSyncExternalStore(store.subscribe, store.read);
  return useMemo(() => new Set(key === '' ? [] : key.split('\n')), [key]);
}

type Hit = {
  readonly page: PageView;
  /** What matched, as the row says it. */
  readonly title: string;
  readonly field?: string;
  /** The settings the hit is about: it is listed while one of them is visible. Absent for a page. */
  readonly needs?: readonly string[];
  /** Where it is: the page's path, and the group of a setting. */
  readonly path: string;
};

function pathOf(page: PageView, byId: ReadonlyMap<string, PageView>): string {
  const names = [page.title];
  const seen = new Set([page.id]);
  for (
    let up = page.parent === undefined ? undefined : byId.get(page.parent);
    up !== undefined && !seen.has(up.id);
    up = up.parent === undefined ? undefined : byId.get(up.parent)
  ) {
    seen.add(up.id);
    names.unshift(up.title);
  }

  return names.join(' › ');
}

/** Pages, groups, setting labels and the words that name them: everything a search can reach, with where it is. Settings that can become visible later are kept; `searchOf` drops the hidden ones. */
function candidatesOf(
  pages: readonly PageView[],
  matcher: Matcher | undefined,
): { readonly named: readonly Hit[]; readonly described: readonly Hit[] } {
  const hits: Hit[] = [];
  // Settings that only their description finds: shown where no name does, so that a word of a sentence never crowds out the setting of that name.
  const described: Hit[] = [];
  if (matcher === undefined) {
    return { named: hits, described };
  }

  const byId = new Map(pages.map((page) => [page.id, page]));
  const reads = (words: readonly string[] | undefined) =>
    words?.some((word) => matcher.test(word)) === true;
  for (const page of pages) {
    const path = pathOf(page, byId);
    if (matcher.test(page.title) || reads(page.keywords)) {
      hits.push({ page, title: page.title, path });
    }

    // The groups of this page only (every core page shares one form), by section identity and not by label: a group is its fields and those of the groups nested in it.
    const own = new Set(page.fields);
    const sections = page.form
      .getSnapshot()
      .sections.filter((section) => section.id !== page.id && section.label !== '');
    const sectionOf = new Map<string, (typeof sections)[number]>();
    const ownerOf = new Map<string, string>();
    for (const section of sections) {
      sectionOf.set(section.id, section);
      for (const id of section.fields) {
        if (own.has(id)) {
          ownerOf.set(id, section.id);
        }
      }
    }

    // What nests under what is declared with the page's sections, not in the form's state of them.
    const parentOf = new Map((page.sections ?? []).map((section) => [section.id, section.parent]));
    const membersOf = (sectionId: string): string[] => {
      const members = sections
        .filter((section) => section.id === sectionId || parentOf.get(section.id) === sectionId)
        .flatMap((section) => (section.id === sectionId ? section.fields : membersOf(section.id)));
      return members.filter((id) => own.has(id));
    };

    const groups = new Set<string>();
    for (const id of page.fields) {
      const field = page.form.field(id);
      const owner = ownerOf.get(id);
      // The group the field is in and the ones above it, outermost first, so that a group with nothing of its own is still found by its name.
      const chain: string[] = [];
      for (
        let up = owner;
        up !== undefined && sectionOf.has(up) && !chain.includes(up);
        up = parentOf.get(up)
      ) {
        chain.unshift(up);
      }

      for (const sectionId of chain) {
        const label = sectionOf.get(sectionId)?.label ?? '';
        if (!groups.has(sectionId) && matcher.test(label)) {
          groups.add(sectionId);
          hits.push({ page, title: label, path, needs: membersOf(sectionId) });
        }
      }

      const group = owner === undefined ? undefined : sectionOf.get(owner)?.label;
      if (field !== undefined) {
        const found =
          matcher.test(field.label) || reads(field.spec.keywords)
            ? hits
            : matcher.test(field.help)
              ? described
              : undefined;
        found?.push({
          page,
          title: field.label,
          field: id,
          needs: [id],
          path: group === undefined ? path : `${path} › ${group}`,
        });
      }
    }
  }

  return { named: hits, described };
}

function searchOf(pages: readonly PageView[], matcher: Matcher | undefined) {
  const { named, described } = candidatesOf(pages, matcher);
  const shown = (hit: Hit) =>
    hit.needs === undefined || hit.needs.some((id) => hit.page.form.field(id)?.visible === true);
  let hits: readonly Hit[] = [];

  return {
    subscribe: (changed: () => void) => {
      const stops: Array<() => void> = [];
      for (const {
        page: { form },
        needs,
      } of [...named, ...described]) {
        if (needs !== undefined) {
          stops.push(
            form.subscribeTo(() => needs.some((id) => form.field(id)?.visible === true), changed),
          );
        }
      }

      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    read: () => {
      let next: Hit[] | undefined;
      let index = 0;
      // A hidden setting of that name is no result, and so keeps no description from being one.
      const visible = named.filter(shown);
      for (const hit of visible.length > 0 ? visible : described.filter(shown)) {
        if (next === undefined && hits[index] !== hit) {
          next = hits.slice(0, index);
        }

        next?.push(hit);
        index++;
      }

      hits = next ?? (index < hits.length ? hits.slice(0, index) : hits);
      return hits;
    },
  };
}

const NOTHING: readonly Hit[] = [];

/**
 * Core pages at the top level in semibold with their child pages nested; then a "Plugins" caption and the pages of the plugins with theirs. The search stays fixed above; browsing follows focus, and a search lists what
 * it found (pages, groups, settings) with its matches marked until one is chosen.
 */
export function Nav({ pages, selected, notices, onSelect, onResult }: NavProps) {
  const [query, setQuery] = useState('');
  const [current, setCurrent] = useState<string>();
  const [closed, setClosed] = useState<ReadonlySet<string>>(new Set());
  const nav = useRef<HTMLElement>(null);
  const needle = query.trim();
  const made = useMemo(() => (needle === '' ? undefined : createMatcher(needle)), [needle]);
  const matcher = made !== undefined && !('error' in made) ? made : undefined;
  const search = useMemo(() => searchOf(pages, matcher), [pages, matcher]);
  const hits = useSyncExternalStore(search.subscribe, search.read);
  const modified = useModified(pages);

  const core = useMemo(
    () =>
      forestOf(
        pages.filter((page) => page.branch === 'core'),
        modified,
        false,
      ),
    [pages, modified],
  );
  const plugins = useMemo(
    () =>
      forestOf(
        pages.filter((page) => page.branch === 'plugins'),
        modified,
        true,
      ),
    [pages, modified],
  );
  const all = useMemo(() => [...core, ...plugins], [core, plugins]);
  // Every group is open unless the person closed it. A page that becomes selected (a search, a plugin that went away) opens the groups above it once; a deliberate close then stays.
  const [shown, setShown] = useState(selected);
  if (shown !== selected) {
    setShown(selected);
    if (selected !== undefined) {
      const above = revealed(all, [], selected);
      if ([...above].some((id) => closed.has(id))) {
        setClosed(new Set([...closed].filter((id) => !above.has(id))));
      }
    }
  }

  const open = useMemo(() => {
    const groups = new Set(allGroupIds(all));
    for (const id of closed) {
      groups.delete(id);
    }

    return groups;
  }, [all, closed]);
  const setOpen = (next: ReadonlySet<string>) => {
    setClosed(new Set([...allGroupIds(all)].filter((id) => !next.has(id))));
  };

  const choose = (hit: Hit) => {
    setQuery('');
    // A group opens on its first visible setting: a folded group opens for the setting a result names.
    onResult(
      hit.page.id,
      hit.field ?? hit.needs?.find((id) => hit.page.form.field(id)?.visible === true),
      matcher,
    );
  };

  // The arrows go from row to row of a tree, and its pages with them. Tab only passes through on its way to the page on screen.
  const follow = (event: FocusEvent<HTMLElement>) => {
    const row =
      event.target instanceof Element
        ? event.target.closest<HTMLElement>('[role="treeitem"]')
        : null;
    const id = row?.dataset.ovId;
    const moved =
      event.relatedTarget instanceof Element &&
      event.relatedTarget.closest('[role="tree"]') === row?.closest('[role="tree"]');
    if (moved && row === event.target && id !== undefined && pages.some((page) => page.id === id)) {
      onSelect(id);
    }
  };

  const onSearchKey = (event: React.KeyboardEvent<HTMLElement>) => {
    if (
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.shiftKey ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    ) {
      return;
    }

    if (event.key === 'Enter' && event.target instanceof HTMLInputElement && hits[0]) {
      // Choosing a result can focus an editor. Do not let this Enter type into its new target.
      event.preventDefault();
      choose(hits[0]);
    } else if (event.key === 'ArrowDown' && event.target instanceof HTMLInputElement) {
      const first = nav.current?.querySelector<HTMLElement>(
        needle === '' ? '[role="treeitem"][tabindex="0"]' : '[data-settings-result-page]',
      );
      if (first) {
        event.preventDefault();
        first.focus();
      }
    } else if (event.key === 'Escape' && query !== '') {
      event.preventDefault();
      event.stopPropagation();
      setQuery('');
      focusEntry(event.currentTarget);
    }
  };

  const invalid = made !== undefined && 'error' in made;
  const results = needle === '' ? NOTHING : hits;
  // A page, a group and a setting can share a title: the kind tells their results apart.
  const keyOf = (hit: Hit) =>
    JSON.stringify([
      hit.page.id,
      hit.field === undefined ? (hit.needs === undefined ? 'page' : 'group') : 'field',
      hit.field,
      hit.title,
    ]);
  // The row Enter chooses, or the one the focus is on: the tree's selected row, muted until the results hold the focus.
  const marked = results.find((hit) => keyOf(hit) === current) ?? results[0];
  return (
    <nav
      ref={nav}
      className={styles.nav}
      data-ov-area="sidebar"
      aria-label="Settings pages"
      data-settings-part="nav"
      onKeyDown={onSearchKey}
    >
      <div className={styles.search}>
        <SearchField
          label="Search settings"
          data-settings-part="search"
          data-page-entry=""
          value={query}
          onValueChange={setQuery}
          invalid={invalid}
        />
      </div>
      <div
        key={needle === '' ? 'browse' : 'search'}
        className={styles.scroll}
        data-ov-scrolls="rows"
        data-settings-part="tree-scroll"
      >
        {needle === '' ? (
          <div className={styles.browse} onFocus={follow}>
            {core.length === 0 ? (
              <p className={styles.empty} role="status">
                No core settings available.
              </p>
            ) : (
              <Tree
                label="Settings pages"
                data-settings-part="tree"
                height="content"
                nodes={core}
                open={open}
                onOpenChange={setOpen}
                selected={selected}
                onSelect={onSelect}
              />
            )}
            <h2 className={styles.heading} data-settings-part="plugins-heading">
              Plugins
            </h2>
            {plugins.length === 0 ? null : (
              <Tree
                label="Plugin settings"
                data-settings-part="plugin-tree"
                height="content"
                nodes={plugins}
                open={open}
                onOpenChange={setOpen}
                selected={selected}
                onSelect={onSelect}
              />
            )}
            {plugins.length === 0 && notices.length === 0 ? (
              <p className={styles.empty} role="status">
                No plugin settings available.
              </p>
            ) : null}
            {notices.map((note) =>
              note.retry ? (
                <button
                  key={note.id}
                  type="button"
                  tabIndex={0}
                  className={styles.notice}
                  data-ov-chosen="focus"
                  onClick={() => {
                    if (nav.current) {
                      focusEntry(nav.current);
                    }

                    note.retry?.();
                  }}
                >
                  {note.label}
                </button>
              ) : (
                <p key={note.id} className={styles.empty} role="status">
                  {note.label}
                </p>
              ),
            )}
          </div>
        ) : (
          <div className={styles.results} data-ov-chooser="">
            <p role="status" className={results.length === 0 ? styles.empty : styles.live}>
              {results.length === 0
                ? invalid
                  ? 'Not a valid search.'
                  : notices.length === 0
                    ? 'No matching settings.'
                    : 'No matches on loaded pages.'
                : `${results.length} ${results.length === 1 ? 'result' : 'results'}`}
            </p>
            {results.length > 0 ? (
              <RovingGroup label="Search results" kind="column">
                {results.map((hit) => (
                  <button
                    key={keyOf(hit)}
                    type="button"
                    className={styles.result}
                    data-ov-chosen={hit === marked ? '' : undefined}
                    onFocus={() => {
                      setCurrent(keyOf(hit));
                    }}
                    data-settings-result-page={hit.page.id}
                    data-settings-result-field={hit.field}
                    onClick={() => {
                      choose(hit);
                    }}
                  >
                    <span data-ov-clip="">
                      <Highlight text={hit.title} matcher={matcher} />
                    </span>
                    <Text variant="caption" tone="muted">
                      {hit.path}
                    </Text>
                  </button>
                ))}
              </RovingGroup>
            ) : null}
            {notices.map((note) =>
              note.retry ? (
                <button
                  key={note.id}
                  type="button"
                  tabIndex={0}
                  className={styles.result}
                  onClick={() => {
                    if (nav.current) {
                      focusEntry(nav.current);
                    }

                    note.retry?.();
                  }}
                >
                  {note.label}
                </button>
              ) : (
                <p key={note.id} className={styles.empty} role="status">
                  {note.label}
                </p>
              ),
            )}
          </div>
        )}
      </div>
    </nav>
  );
}
