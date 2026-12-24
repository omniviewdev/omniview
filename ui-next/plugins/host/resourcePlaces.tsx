import type { MenuItem, MenuSource, PageHeaderProps } from '@omniviewdev/kit';
import { HOST_GENERATION, HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { typeVisualKey, type HostRecord } from '@omniviewdev/runtime/ui/v2';
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { ShownReading } from '../../../packages/omniviewdev-runtime/src/resource/v2/shown';
import type { DetailLayoutBinding } from '../../page/columnLayout';
import { line } from '../../shell/core/notices/text';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useMaybeNotices } from '../../shell/notices/context';
import { useActionHost } from './actions/context';
import type { ConnectionNames } from './connectionName';
import { DetailFocus } from './DetailFocus';
import { UnlinkedPage, useHeaderMenu, type Hosted } from './DetailOutlets';
import { DetailFact } from './DetailScalar';
import { bindingLabel, detailTabPoint, useDetailPoints } from './detailPlacements';
import { detailIdentityOf, detailResourceParams, heldOf, namedBy, placeNow, useScopeAt, type DetailScope, type Named, type PlaceHost } from './detailScope';
import type { ExtensionAuthority } from './extensionAuthority';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { pluginOf } from './extensionDeclarations';
import { contributedMenu, rowActs, sidebarActs, supersedeOthers, type Contributed, type LinkedObject } from './extensionMenu';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import LinkedFollower from './LinkedFollower';
import { contributorName } from './notices';
import { targetOf } from './pageMenus';
import type { PluginEntry } from './pluginStore';
import type { RelationshipsSource } from './relationships/port';
import { INTENT_DWELL_MS } from './prefetch';
import { answered } from './servedNeeds';

// The host's own points of a resource: a tab and menu items that a plugin puts on any resource, on the pages and rows of other plugins. A page states which resource it shows with its record, and nothing else
// is taken from it: what a contributor is told (`resourceFacts`) is the host's own reading of the object at that key, in the page's connection (`askShown`). Loaded only where something is offered at these points.

/** The facts of a point of the host at a resource: the catalogue's (`facts` of `resource-tab`, `resource-item` and `resource-section`), each absent where the host has none of it. */
export function resourceFacts(plugin: string, connection: string, key: string, { reference, name, scope, version }: ShownReading) {
  const { provider, type, id } = reference.address;
  return Object.freeze({
    plugin, connection, resourceType: typeVisualKey(provider, type), resourceKey: key, provider, type, id,
    ...(name ? { name } : {}), ...(scope ? { scope: Object.freeze([...scope]) } : {}), ...(version ? { version } : {}),
  });
}

const needOf = (plugin: string, connection: string, key: string): string => JSON.stringify([plugin, connection, key]);
const readingOf = (authority: ExtensionAuthority, need: string | undefined) => (need === undefined ? undefined : authority.asking()[7].get(need));

const SEPARATOR: MenuItem = { id: 'extension:host:separator', kind: 'separator' };
type Menu = readonly MenuItem[] | MenuSource;
const itemsOf = (menu: Menu): readonly MenuItem[] => ('subscribe' in menu ? menu.items : menu);

/** Two menus as one: the first's items and then the second's, `between` them where both have some. It is dismissed when either is. */
function joined(first: Menu, second: Menu, between: readonly MenuItem[]): Menu {
  const both = (a: readonly MenuItem[], b: readonly MenuItem[]) => (a.length && b.length ? [...a, ...between, ...b] : a.length ? a : b);
  const items = both(itemsOf(first), itemsOf(second));
  if (!('subscribe' in first) && !('subscribe' in second)) {
    return items;
  }

  return {
    items,
    subscribe: (update) => {
      let a: readonly MenuItem[] | null = itemsOf(first);
      let b: readonly MenuItem[] | null = itemsOf(second);
      const tell = () => {
        update(a && b && both(a, b));
      };

      const stops = [
        'subscribe' in first ? first.subscribe((next) => {
          a = next;
          tell();
        }) : undefined,
        'subscribe' in second ? second.subscribe((next) => {
          b = next;
          tell();
        }) : undefined,
      ];
      return (selected) => {
        for (const stop of stops) {
          stop?.(selected);
        }
      };
    },
  };
}

/**
 * What the page's record names (`at`, what it answers as `recordShown` writes it), and what it named last while it has nothing current to say: a record answers nothing while the page takes in a change of its object, and a page leaves it out while it reads again. Neither is a no. `answers` is false where the page says
 * there is nothing of the object to read (refused, gone, failed), and a record that names another connection or no incarnation is an answer too. What the host holds of the object decides everything else.
 */
function useNamed(at: string | undefined, recorded: boolean, route: PlaceHost['route'], answers: boolean): Named | undefined {
  const given = at === undefined ? undefined : (JSON.parse(at) as Named | null) ?? undefined;
  const silent = answers && (!recorded || at === undefined);
  const [last, setLast] = useState<{ readonly route: PlaceHost['route']; readonly named: Named }>();
  if (given !== undefined) {
    if (last?.route !== route || last.named.key !== given.key || last.named.incarnation !== given.incarnation || last.named.connection !== given.connection) {
      setLast({ route, named: given });
    }
  } else if (last !== undefined && !silent) {
    setLast(undefined);
  }

  return given ?? (silent && last?.route === route ? last.named : undefined);
}

export type DetailPlacesProps = {
  readonly host: PlaceHost;
  readonly entries: readonly PluginEntry[];
  /** What the page's record answers in this draw of the page (`useRecordShown`), and whether the page gives a record at all. */
  readonly at: string | undefined;
  readonly recorded: boolean;
  /** Whether the page's source still shows its object or reads it: it has not said that there is nothing to read. */
  readonly answers: boolean;
  readonly layout: DetailLayoutBinding | undefined;
  readonly relationships?: RelationshipsSource | undefined;
  readonly names?: ConnectionNames | undefined;
  readonly publish: (hosted: Hosted) => void;
};

/** The most of a plugin's name a card says. */
const NAME_LIMIT = 80;

type CardsProps = {
  readonly scope: DetailScope;
  readonly context: unknown;
  readonly entries: readonly PluginEntry[];
  readonly strip: Pick<OwnerDetailStrip, 'id' | 'selected'>;
};

/**
 * The cards of other plugins in the Overview of a resource, each with the name of its plugin. They start in the host's order. One that comes to apply later is added after those on screen, whatever its place in that order, so that nothing the person reads moves for it.
 */
function ResourceCards({ scope, context, entries, strip }: CardsProps) {
  const requests = useMemo(() => [{ surface: 'resource-section' as const, point: 'host/resource-section', context }], [context]);
  const { displayed } = useDetailPoints(scope, requests);
  const point = displayed[0];
  const rows = point?.bindings ?? [];
  const [before, setBefore] = useState<readonly string[]>([]);
  const offers = rows.map((row) => row.offer);
  const order = [...before.filter((offer) => offers.includes(offer)), ...offers.filter((offer) => !before.includes(offer))];
  if (order.length !== before.length || order.some((offer, at) => offer !== before[at])) {
    setBefore(order);
  }

  return <DetailFocus id={strip.id} selected={strip.selected}>
    {order.map((offer) => {
      const row = rows.find((candidate) => candidate.offer === offer)!;
      const plugin = pluginOf(row.offer);
      // The inventory's name of the plugin and not the one its code gives itself, so that no card signs itself as another.
      const by = line(entries.find((entry) => entry.id === plugin)?.name ?? scope.authority.sourceName(plugin) ?? plugin, NAME_LIMIT);
      return <DetailFact key={`${point.placement.generation}/${row.generation}`} scope={scope} placement={point.placement} binding={row} label={bindingLabel(row, rows)} by={by} />;
    })}
  </DetailFocus>;
}

/** The host's points of an object's page: its tabs, its cards and the items of the header's menu, published to the page's strip and header. */
export function DetailPlaces({ host, entries, at, recorded, answers, layout, relationships, names, publish }: DetailPlacesProps) {
  const authority = useContext(ExtensionAuthorityContext)!;
  const { entry, route, tabId } = host;
  const identity = useMemo(() => detailIdentityOf(entry.contribution.pages, route.contribution, route.params), [entry.contribution.pages, route]);
  const params = useMemo(() => (identity ? detailResourceParams(identity, route.params) : undefined), [identity, route.params]);
  const named = useNamed(at, recorded, route, answers);
  const { scope: placed, pending: looking } = useScopeAt(host, named && params ? { scopeKey: named.incarnation, params, identity, layout } : undefined);
  // Asked while the page is on screen and the record is of the connection it is read in.
  const need = placed && named?.connection === placed.connection ? needOf(entry.id, placed.connection, named.key) : undefined;
  useEffect(() => (need === undefined ? undefined : authority.want(need)), [authority, need]);
  const subscribe = useMemo(() => (notify: () => void) => authority.subscribeSlots(notify), [authority]);
  const reading = useSyncExternalStore(subscribe, () => readingOf(authority, need));
  // Read as the reading is: what it says changes while what it is asked with stays the same.
  const tested = useSyncExternalStore(subscribe, () => need !== undefined && answered(authority, need));
  const matches = reading?.reference.incarnation === named?.incarnation;
  // The same object for as long as the host says the same, so that what stands at the page does not end with each answer.
  const answer = reading && matches ? JSON.stringify(reading) : undefined;
  const shown = useMemo(() => (answer === undefined ? undefined : JSON.parse(answer) as ShownReading), [answer]);
  const made = useMemo(() => {
    if (need === undefined || !placed || !shown) {
      return undefined;
    }

    const [plugin, connection, key] = JSON.parse(need) as [string, string, string];
    const facts = resourceFacts(plugin, connection, key, shown);
    const scope: DetailScope = { ...placed, owner: HOST_OWNER, generation: HOST_GENERATION, resource: { plugin, key } };
    const subject = { plugin, connection, reference: shown.reference };
    const object: LinkedObject = { plugin, connection, reference: () => shown.reference, tab: tabId };
    return { scope, facts, subject, object, tab: { tabOutlet: { point: 'resource-tab', context: facts } }, menu: { point: 'resource-item', context: facts }, about: facts.name ?? facts.id };
  }, [need, placed, shown, tabId]);
  const scope = made?.scope;
  const requests = useMemo(() => detailTabPoint(scope, made?.tab), [scope, made]);
  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const header = useHeaderMenu(scope, made?.menu, entries, made?.about ?? '', undefined, made?.object);
  const cards = useMemo(() => made && ((strip: CardsProps['strip']) => <ResourceCards scope={made.scope} context={made.facts} entries={entries} strip={strip} />), [made, entries]);
  const latest = useRef(header);
  useLayoutEffect(() => {
    latest.current = header;
  });
  const present = header?.present;
  const menu = useMemo(() => present === undefined ? undefined : (owner: PageHeaderProps['extendMenu']): PageHeaderProps['extendMenu'] => ({
    present: present || owner?.present === true,
    'data-extension-slot': [owner?.['data-extension-slot'], 'host/resource-item'].filter(Boolean).join(' '),
    items: (own) => {
      const theirs = owner?.items(own) ?? [];
      return joined(theirs, latest.current?.items([...own, ...itemsOf(theirs)]) ?? [], []);
    },
  }), [present]);
  const subject = useMemo(() => made && JSON.stringify(made.subject), [made]);
  // Awaited while the page has no record yet or its connection is looked up, and until the host has said what it holds of the record's object and each test asked with it has an answer.
  const pending = at === undefined || (need === undefined ? named !== undefined && looking : reading === undefined || (reading !== null && !matches) || !tested);
  const point = displayed[0];
  useLayoutEffect(() => {
    // A point just placed is shown by the next render: the page is not told it is settled between the two.
    if (snapshot() === displayed) {
      publish({ scope, point, subject, pending, at, menu, cards });
    }
  }, [publish, scope, point, subject, pending, at, menu, cards, snapshot, displayed]);
  if (!made) {
    return null;
  }

  return relationships && names
    ? <LinkedFollower authority={authority} visit={made.scope.visit} page={{ subject: made.subject, menu: made.object, relationships, names }} />
    : <UnlinkedPage authority={authority} visit={made.scope.visit} />;
}

/** What a list's row menu takes in of the host's points: `menu` is the row's menu so far, which their items go after. */
export type RowExtension<TRow> = { readonly extend: (row: TRow, menu: Menu) => Menu };

export type RowPlacesProps<TRow> = {
  readonly host: PlaceHost;
  readonly entries: readonly PluginEntry[];
  readonly definition: Pick<ListPageDefinition<TRow>, 'getRowKey' | 'rowDetail'>;
  readonly rows: readonly TRow[] | undefined;
  readonly recordOf: (row: TRow) => HostRecord | undefined;
  readonly menuScope: string | undefined;
  readonly publish: (extension: RowExtension<TRow>) => void;
};

type RowOpening = { readonly menu: Contributed; readonly need: string; readonly incarnation: string; readonly key: string; readonly release: () => void; shown: boolean };

/**
 * The host's points of a list's rows. The host is asked about ONE row, when a person shows intent: the pointer rests on it or the focus is in it. A menu takes no newcomer once it is open, so an answer that has not come by then leaves the host's items out of that opening.
 * The rows are the table's own (`data-ov-menu-key` is what its menu is opened by).
 */
export function RowPlaces<TRow>({ host, entries, definition, rows, recordOf, menuScope, publish }: RowPlacesProps<TRow>) {
  const authority = useContext(ExtensionAuthorityContext)!;
  const navigation = useContext(ExtensionMenuNavigationContext);
  const notices = useMaybeNotices();
  const actions = useActionHost();
  const { entry, route, tabs, tabId, connections } = host;
  const latest = useRef({ rows, recordOf, navigation, entries });
  useLayoutEffect(() => {
    latest.current = { rows, recordOf, navigation, entries };
  });
  const [openings] = useState(() => new Set<RowOpening>());
  const extension = useMemo(() => {
    const { getRowKey } = definition;
    /** What is asked about for a row of this list in the connection it is read in: nothing for a row whose record names no object of it. */
    const rowNeed = (row: TRow) => {
      const place = placeNow({ entry, route, tabs, tabId, connections }, false);
      const named = namedBy(() => latest.current.recordOf(row));
      return place?.connection !== undefined && named?.connection === place.connection
        ? { place, connection: place.connection, named, need: needOf(entry.id, place.connection, named.key) } : undefined;
    };

    const sweep = (every: boolean) => {
      for (const open of openings) {
        if (every || !open.shown || !open.menu.live()) {
          open.menu.retire();
          open.release();
          openings.delete(open);
        }
      }
    };

    const extend = (row: TRow, menu: Menu): Menu => {
      sweep(false);
      const at = rowNeed(row);
      const reading = readingOf(authority, at?.need);
      if (!at || !reading || reading.reference.incarnation !== at.named.incarnation || !notices || entry.generation === undefined) {
        return menu;
      }

      const { place, connection, named, need } = at;
      const reach = latest.current.navigation;
      const facts = resourceFacts(entry.id, connection, named.key, reading);
      const sidebar = sidebarActs(authority, place, reach, notices.store, plugin => contributorName(latest.current.entries, authority, plugin), actions);
      const key = getRowKey(row);
      const detail = targetOf(entry, route.contribution, definition, row, key);
      // A choice that opens the row's page holds the page's object to the incarnation, which is what the host's tabs there are keyed by.
      const acts = detail
        ? rowActs(authority, reach, sidebar, { entry, connection, extensionScopeKey: named.incarnation, route: { page: detail.page, params: detail.params }, ...heldOf({ entry, route, connections }, connection) })
        : sidebar;
      const contributed = contributedMenu(authority, itemsOf(menu), {
        owner: HOST_OWNER, ownerGeneration: HOST_GENERATION, point: 'host/resource-item', context: facts, subject: entry.id, connection,
        scopeKey: named.incarnation, resource: { plugin: entry.id, key: named.key }, visit: place.visit, about: facts.name ?? facts.id,
      }, { ...acts, linked: { plugin: entry.id, connection, reference: () => reading.reference, tab: () => tabs.getSnapshot().active } });
      if (!contributed) {
        return menu;
      }

      const made: RowOpening = { menu: contributed, need, incarnation: named.incarnation, key, release: authority.want(need), shown: false };
      openings.add(made);
      // A separator of their own, unless what is above them ends with items of contributors: the owner's point's.
      const all = joined(menu, contributed, itemsOf(menu).at(-1)?.id.startsWith('extension:') ? [] : [SEPARATOR]);
      return !('subscribe' in all) ? all : {
        items: all.items,
        subscribe: (update) => {
          supersedeOthers(openings, made);
          made.shown = true;
          return all.subscribe(update);
        },
      };
    };

    return { extend, rowNeed, sweep, getRowKey };
  }, [authority, notices, actions, definition, entry, route, tabs, tabId, connections, openings]);

  useLayoutEffect(() => {
    publish(extension);
  }, [publish, extension]);

  // Heard from the first frame that shows the rows' menu: a person's intent may come before anything else does.
  useLayoutEffect(() => {
    const page = [...document.querySelectorAll('[data-page-slot]')].find((slot) => slot.getAttribute('data-tab-id') === tabId);
    let intent: { readonly need: string; readonly release: () => void } | undefined;
    // A row the pointer only crosses is not asked about: it has to rest on it. The focus is put on a row and means it.
    let resting: { readonly need: string; readonly timer: ReturnType<typeof setTimeout> } | undefined;
    const rest = () => {
      clearTimeout(resting?.timer);
      resting = undefined;
    };

    const ask = (need: string) => {
      if (need !== intent?.need) {
        intent?.release();
        intent = { need, release: authority.want(need) };
      }
    };

    const needAt = (target: EventTarget | null) => {
      const key = target instanceof Element ? target.closest('tr[data-ov-menu-key]')?.getAttribute('data-ov-menu-key') : undefined;
      const row = key === undefined ? undefined : latest.current.rows?.find((candidate) => extension.getRowKey(candidate) === key);
      return row === undefined ? undefined : extension.rowNeed(row)?.need;
    };

    const focused = ({ target }: Event) => {
      const need = needAt(target);
      if (need !== undefined) {
        ask(need);
      }
    };

    const pointed = ({ target }: Event) => {
      const need = needAt(target);
      if (need !== resting?.need) {
        rest();
        if (need !== undefined && need !== intent?.need) {
          resting = { need, timer: setTimeout(() => {
            resting = undefined;
            ask(need);
          }, INTENT_DWELL_MS) };
        }
      }
    };

    page?.addEventListener('pointerover', pointed);
    page?.addEventListener('pointerleave', rest);
    page?.addEventListener('focusin', focused);
    return () => {
      page?.removeEventListener('pointerover', pointed);
      page?.removeEventListener('pointerleave', rest);
      page?.removeEventListener('focusin', focused);
      rest();
      intent?.release();
      extension.sweep(true);
    };
  }, [authority, extension, tabId, menuScope]);

  // An open menu goes with what it is of: its row, or what the host holds of the row's object.
  useEffect(() => {
    const check = () => {
      for (const open of openings) {
        const reading = readingOf(authority, open.need);
        const replaced = reading !== undefined && reading?.reference.incarnation !== open.incarnation;
        if (replaced || !latest.current.rows?.some((row) => extension.getRowKey(row) === open.key)) {
          open.menu.retire();
        }
      }
    };

    check();
    return authority.subscribeSlots(check);
  }, [authority, openings, extension, rows]);
  return null;
}
