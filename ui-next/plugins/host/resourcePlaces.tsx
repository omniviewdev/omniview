import type { MenuItem, MenuSource, PageHeaderProps } from '@omniviewdev/kit';
import { HOST_GENERATION, HOST_OWNER } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { typeVisualKey, type HostRecord } from '@omniviewdev/runtime/ui/v2';
import { useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { ShownReading } from '../../../packages/omniviewdev-runtime/src/resource/v2/shown';
import type { DetailLayoutBinding } from '../../page/columnLayout';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useMaybeNotices } from '../../shell/notices/context';
import { useActionHost } from './actions/context';
import type { ConnectionNames } from './connectionName';
import { DetailFocus } from './DetailFocus';
import { UnlinkedPage, useHeaderMenu, useResourceOffers, type Hosted } from './DetailOutlets';
import { DetailFact } from './DetailScalar';
import { joinRowMenu } from './actions/project/rowMenu';
import { READING_ID } from './offerButtons';
import { bindingLabel, detailTabPoint, useDetailPoints } from './detailPlacements';
import { detailIdentityOf, detailResourceParams, heldOf, namedBy, placeNow, useScopeAt, type DetailScope, type Named, type PlaceHost } from './detailScope';
import type { ExtensionAuthority } from './extensionAuthority';
import { ExtensionAuthorityContext } from './extensionAuthorityContext';
import { pluginOf } from './extensionDeclarations';
import { contributedMenu, rowActs, sidebarActs, supersedeOthers, type Contributed, type LinkedObject } from './extensionMenu';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import LinkedFollower from './LinkedFollower';
import { contributorName, contributorSignature } from './notices';
import { targetOf } from './pageMenus';
import type { PluginEntry } from './pluginStore';
import type { RelationshipsSource } from './relationships/port';
import { answered, failuresOf } from './servedNeeds';
import type { Graphs } from './graphHost';
import { reloadable } from './reloadable';
import { useDetailLayout } from '../../page/columnLayout';
import type { PanelsHeld, PanelVisit, ResourcePanelsProps } from './ResourcePanels';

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
/** The separator before what is still to come when a menu opens (`upwardOf`). */
const BEFORE_LATER: MenuItem = { ...SEPARATOR };
/** How long a row's menu says that it reads. Nothing else ends that read: neither the call to the host nor the host has a limit of its own for it. */
const READING_LIMIT_MS = 10_000;
/** How long the table rests before the rows it draws are asked about, so that the rows a scroll passes are not. */
const ROWS_REST_MS = 80;
/** The most rows of one list that are asked about: the host keeps 256 asks of a window, for every list on screen. */
const READ_ROWS = 100;
/** What a row's menu has in place of the host's items while the host has not answered of the row. */
const READING: readonly MenuItem[] = [{ id: READING_ID, kind: 'action', label: 'Reading…', disabled: true, onSelect: () => undefined }];
/** What it has where the read failed: not known is not none. */
const UNREAD: readonly MenuItem[] = [{ id: READING_ID, kind: 'action', label: 'Could not be read', disabled: true, onSelect: () => undefined }];
type Menu = readonly MenuItem[] | MenuSource;
const itemsOf = (menu: Menu): readonly MenuItem[] => ('subscribe' in menu ? menu.items : menu);

/** The items as a menu that opened upward has them: what stands after `BEFORE_LATER` goes above what was there, which so does not move. */
function upwardOf(items: readonly MenuItem[]): readonly MenuItem[] {
  const at = items.indexOf(BEFORE_LATER);
  return at < 0 ? items : [...items.slice(at + 1), BEFORE_LATER, ...items.slice(0, at)];
}

const isDestructive = (item: MenuItem): boolean => 'destructive' in item && item.destructive === true;
/** The second's items after the first's, `between` them where both have some. */
const appended = (between: readonly MenuItem[]) => (a: readonly MenuItem[], b: readonly MenuItem[]) => (a.length && b.length ? [...a, ...between, ...b] : a.length ? a : b);

/** The second's items among the first's, before its destructive group, which stays last. No separator where the first's other items end with a contributor's. */
function beforeDestructive(a: readonly MenuItem[], b: readonly MenuItem[]): readonly MenuItem[] {
  if (b.length === 0) {
    return a;
  }

  const last = a.findLast((item) => item.kind !== 'separator' && !isDestructive(item));
  return joinRowMenu(a, { regular: b.filter((item) => !isDestructive(item)), destructive: b.filter(isDestructive) }, last?.id.startsWith('extension:') ? undefined : SEPARATOR);
}

/** Two menus as one, their items put together by `both`. It is dismissed when either is. */
function joined(first: Menu, second: Menu, both: (a: readonly MenuItem[], b: readonly MenuItem[]) => readonly MenuItem[]): Menu {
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

type CardsProps = {
  readonly scope: DetailScope;
  readonly context: unknown;
  readonly entries: readonly PluginEntry[];
  readonly strip: Pick<OwnerDetailStrip, 'id' | 'selected' | 'refreshes'>;
};

/** The cards of other plugins in the Overview of a resource, each with the name of its plugin, in the order the authority gives them: the host's, and one that comes to apply later after those on screen. */
function ResourceCards({ scope, context, entries, strip }: CardsProps) {
  const requests = useMemo(() => [{ surface: 'resource-section' as const, point: 'host/resource-section', context }], [context]);
  const { displayed } = useDetailPoints(scope, requests);
  const point = displayed[0];
  return <DetailFocus id={strip.id} selected={strip.selected}>
    {point?.bindings.map((row) => {
      const by = contributorSignature(entries, scope.authority, pluginOf(row.offer));
      return <DetailFact key={`${point.placement.generation}/${row.generation}`} scope={scope} placement={point.placement} binding={row} label={bindingLabel(row, point.bindings)} by={by} refreshes={strip.refreshes} />;
    })}
  </DetailFocus>;
}

const ResourcePanels = reloadable(async () => (await import('./ResourcePanels')).default, null);

/** The panels of the page, whose code is loaded once one is offered. Once there they stay, so that the heading of a plugin that is turned off stands until the page is left. */
function PanelsSeat(props: ResourcePanelsProps) {
  const offered = useResourceOffers('host/resource-panel');
  const [seen, setSeen] = useState(offered);
  if (offered && !seen) {
    setSeen(true);
  }

  return seen ? <ResourcePanels {...props} /> : null;
}

/** The host's points of an object's page: its tabs, its cards, its panels and the items of the header's menu, published to the page's strip and header. */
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
  // Kept apart from what is read of the object: newer facts are placed in the same scope, and an open menu stays.
  const pointScope = useMemo<DetailScope | undefined>(() => {
    if (need === undefined || !placed) {
      return undefined;
    }

    const [plugin, , key] = JSON.parse(need) as [string, string, string];
    return { ...placed, owner: HOST_OWNER, generation: HOST_GENERATION, resource: { plugin, key } };
  }, [need, placed]);
  const made = useMemo(() => {
    if (need === undefined || !pointScope || !shown) {
      return undefined;
    }

    const [plugin, connection, key] = JSON.parse(need) as [string, string, string];
    const facts = resourceFacts(plugin, connection, key, shown);
    const scope = pointScope;
    const subject = { plugin, connection, reference: shown.reference };
    const object: LinkedObject = { plugin, connection, reference: () => shown.reference, tab: tabId };
    return { scope, facts, subject, object, tab: { tabOutlet: { point: 'resource-tab', context: facts } }, menu: { point: 'resource-item', context: facts }, about: facts.name ?? facts.id };
  }, [need, pointScope, shown, tabId]);
  const scope = made?.scope;
  const requests = useMemo(() => detailTabPoint(scope, made?.tab), [scope, made]);
  const { displayed, snapshot } = useDetailPoints(scope, requests);
  const header = useHeaderMenu(scope, made?.menu, entries, made?.about ?? '', undefined, made?.object);
  const subjectText = useMemo(() => made && JSON.stringify(made.subject), [made]);
  const object = made?.scope.extensionScopeKey;
  // Another object, another memory: nothing of the last one is drawn for the next.
  const visit = useMemo((): PanelVisit => {
    let held: PanelsHeld = { kept: [], open: [] };
    return { held: () => held, hold: next => {
      held = next;
    } };
  }, [object]); // eslint-disable-line react-hooks/exhaustive-deps
  const cards = useMemo(() => made && subjectText !== undefined ? (strip: CardsProps['strip'], graphOf: Graphs['page']) => <>
    <ResourceCards scope={made.scope} context={made.facts} entries={entries} strip={strip} />
    {/* Of one object: nothing of the last one is drawn for the next. */}
    <PanelsSeat key={made.scope.extensionScopeKey} visit={visit} scope={made.scope} context={made.facts} subject={subjectText} layout={layout} entries={entries} strip={strip} graphOf={graphOf} />
  </> : undefined, [made, subjectText, layout, entries, visit]);
  const panels = usePanelsMenu(authority, layout);
  const latest = useRef(header);
  useLayoutEffect(() => {
    latest.current = header;
  });
  const present = header?.present;
  const menu = useMemo(() => present === undefined && !panels ? undefined : (owner: PageHeaderProps['extendMenu']): PageHeaderProps['extendMenu'] => ({
    present: present === true || panels !== undefined || owner?.present === true,
    'data-extension-slot': [owner?.['data-extension-slot'], 'host/resource-item'].filter(Boolean).join(' '),
    items: (own) => {
      const theirs = owner?.items(own) ?? [];
      const contributed = joined(theirs, latest.current?.items([...own, ...itemsOf(theirs)]) ?? [], appended([]));
      return panels ? joined(contributed, panels(), appended([SEPARATOR])) : contributed;
    },
  }), [present, panels]);
  // Awaited while the page has no record yet or its connection is looked up, and until the host has said what it holds of the record's object and each test asked with it has an answer.
  const pending = at === undefined || (need === undefined ? named !== undefined && looking : reading === undefined || (reading !== null && !matches) || !tested);
  const point = displayed[0];
  useLayoutEffect(() => {
    // A point just placed is shown by the next render: the page is not told it is settled between the two.
    if (snapshot() === displayed) {
      publish({ scope, point, subject: subjectText, pending, at, menu, cards });
    }
  }, [publish, scope, point, subjectText, pending, at, menu, cards, snapshot, displayed]);
  if (!made) {
    return null;
  }

  return relationships && names
    ? <LinkedFollower authority={authority} visit={made.scope.visit} page={{ subject: made.subject, menu: made.object, relationships, names }} />
    : <UnlinkedPage authority={authority} visit={made.scope.visit} />;
}

/**
 * The way back of a panel the person hid for this type of resource: `Panels` in the page's own menu, which is there while one is hidden. What it offers is made when the menu is opened, so a plugin that is gone is not named.
 */
function usePanelsMenu(authority: ExtensionAuthority, layout: DetailLayoutBinding | undefined): (() => readonly MenuItem[]) | undefined {
  const { arrangement, onArrangementChange } = useDetailLayout(layout);
  const hidden = arrangement.panels.filter(item => item.hidden);
  const some = useSyncExternalStore(
    useMemo(() => (notify: () => void) => authority.subscribePoint('host/resource-panel', notify), [authority]),
    () => hidden.some(item => authority.point('host/resource-panel').some(binding => binding.offer === item.id)),
  );
  const latest = useRef({ arrangement, onArrangementChange });
  useLayoutEffect(() => {
    latest.current = { arrangement, onArrangementChange };
  });
  return useMemo(() => (some ? (): readonly MenuItem[] => {
    const { arrangement: now, onArrangementChange: write } = latest.current;
    const bindings = authority.point('host/resource-panel');
    const items = now.panels.filter(item => item.hidden).flatMap((item): MenuItem[] => {
      const binding = bindings.find(candidate => candidate.offer === item.id);
      return binding && write ? [{ kind: 'action', id: `extension:host:panel:${item.id}`, label: bindingLabel(binding, bindings), onSelect: () => {
        write({ tabs: now.tabs, sections: now.sections, panels: now.panels.map(other => (other.id === item.id ? { id: other.id, ...(other.open ? { open: true } : {}) } : other)) });
      } }] : [];
    });
    return items.length === 0 ? [] : [{ kind: 'submenu', id: 'extension:host:panels', label: 'Panels', items }];
  } : undefined), [authority, some]);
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

/**
 * The items of an opening that is made before the host has answered: the one row that says so, and then what `make` answers, in the same menu, once `answered` does. With nothing to add the row goes, and a menu that had nothing else (`alone`) goes with it,
 * unless the read failed (`failed`), which the row says. It goes too when the host has not answered in `READING_LIMIT_MS`: what it says later is not taken into this menu.
 */
function awaited(authority: ExtensionAuthority, alone: boolean, answered: () => boolean, make: () => Contributed | undefined, failed: () => boolean): Contributed {
  let made: Contributed | undefined;
  let ended = false;
  let update: ((items: readonly MenuItem[] | null) => void) | undefined;
  let stop: (() => void) | undefined;
  let limit: ReturnType<typeof setTimeout> | undefined;
  const settle = () => {
    clearTimeout(limit);
    stop?.();
    stop = undefined;
  };

  const end = () => {
    ended = true;
    settle();
  };

  const retire = () => {
    if (made) {
      made.retire();
    } else if (!ended) {
      end();
      update?.(null);
    }
  };

  return {
    items: READING,
    retire,
    supersede: () => {
      if (made) {
        made.supersede();
      } else {
        retire();
      }
    },
    live: () => made?.live() ?? !ended,
    // The facts of these items are the host's, which reads them itself.
    replace: () => undefined,
    subscribe(notify) {
      if (ended) {
        notify(null);
        return () => undefined;
      }

      update = notify;
      let close: ((selected?: string) => void) | undefined;
      const nothing = () => {
        end();
        notify(alone ? null : []);
      };

      const fill = () => {
        if (ended || made !== undefined || !answered()) {
          return;
        }

        settle();
        made = make();
        if (!made) {
          if (failed()) {
            end();
            notify(UNREAD);
          } else {
            nothing();
          }

          return;
        }

        notify(made.items);
        close = made.subscribe(notify);
      };

      limit = setTimeout(nothing, READING_LIMIT_MS);
      stop = authority.subscribeSlots(fill);
      fill();
      return (selected) => {
        update = undefined;
        if (close) {
          close(selected);
        } else {
          retire();
        }
      };
    },
  };
}

/** `answered`: the items of the opening are what the host holds of the row, so that they go when it holds that no more. */
type RowOpening = { readonly menu: Contributed; readonly need: string; readonly incarnation: string; readonly key: string; readonly release: () => void; readonly answered: () => boolean; shown: boolean };

/**
 * The host's points of a list's rows. The host is asked about the rows the table draws, where something offered at a row's menu could hold for their type, so that a press on any of them finds its items. A menu that opens before the answer has one row that says so,
 * and takes the items in when the answer comes. The rows are the table's own (`data-ov-menu-key` is what its menu is opened by).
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
      let resourceType: string | undefined;
      const named = namedBy(() => {
        const record = latest.current.recordOf(row);
        const address = record?.record.reference.address;
        resourceType = address && typeVisualKey(address.provider, address.type);
        return record;
      });
      return place?.connection !== undefined && named?.connection === place.connection
        ? { place, connection: place.connection, named, resourceType, need: needOf(entry.id, place.connection, named.key) } : undefined;
    };

    /** What is asked about for the rows of these keys: nothing for a row that nothing offered could hold for. */
    const needsOf = (keys: Set<string>): Set<string> => {
      const needs = new Set<string>();
      const offered = new Map<string | undefined, boolean>();
      for (const row of latest.current.rows ?? []) {
        if (keys.size === 0 || needs.size === READ_ROWS) {
          break;
        }

        const at = keys.delete(getRowKey(row)) ? rowNeed(row) : undefined;
        if (!at) {
          continue;
        }

        let may = offered.get(at.resourceType);
        if (may === undefined) {
          may = authority.mayHold('host/resource-item', { owner: HOST_OWNER, connection: at.connection, context: { plugin: entry.id, connection: at.connection, resourceType: at.resourceType } });
          offered.set(at.resourceType, may);
        }

        if (may) {
          needs.add(at.need);
        }
      }

      return needs;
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
      if (!at || !notices || entry.generation === undefined) {
        return menu;
      }

      const { place, connection, named, need } = at;
      const key = getRowKey(row);
      // A row whose read failed is read again now that a person looks: what stands until then is not an answer.
      const failed = failuresOf(authority, need);
      const known = () => readingOf(authority, need) !== undefined && answered(authority, need) && (failed === 0 || failuresOf(authority, need) !== failed);
      /** The items of the contributors, from what the host has answered of the row: none where it holds another object at the row's key, or nothing. */
      const contribute = (): Contributed | undefined => {
        const reading = readingOf(authority, need);
        if (!reading || reading.reference.incarnation !== named.incarnation) {
          return undefined;
        }

        const reach = latest.current.navigation;
        const facts = resourceFacts(entry.id, connection, named.key, reading);
        const sidebar = sidebarActs(authority, place, reach, notices.store, plugin => contributorName(latest.current.entries, authority, plugin), actions);
        const detail = targetOf(entry, route.contribution, definition, row, key);
        // A choice that opens the row's page holds the page's object to the incarnation, which is what the host's tabs there are keyed by.
        const acts = detail
          ? rowActs(authority, reach, sidebar, { entry, connection, extensionScopeKey: named.incarnation, route: { page: detail.page, params: detail.params }, ...heldOf({ entry, route, connections }, connection) })
          : sidebar;
        return contributedMenu(authority, itemsOf(menu), {
          owner: HOST_OWNER, ownerGeneration: HOST_GENERATION, point: 'host/resource-item', context: facts, subject: entry.id, connection,
          scopeKey: named.incarnation, resource: { plugin: entry.id, key: named.key }, visit: place.visit, about: facts.name ?? facts.id,
        }, { ...acts, linked: { plugin: entry.id, connection, reference: () => reading.reference, tab: () => tabs.getSnapshot().active } });
      };

      // Asked for here too: a menu may open before the row was read with the list.
      const release = authority.want(need);
      let filled = known();
      const late = !filled;
      if (failed > 0) {
        authority.retryServed();
      }

      const contributed = filled ? contribute() : awaited(authority, itemsOf(menu).length === 0, known, () => {
        filled = true;
        return contribute();
      }, () => failuresOf(authority, need) > 0);
      if (!contributed) {
        release();
        return menu;
      }

      const made: RowOpening = { menu: contributed, need, incarnation: named.incarnation, key, release, answered: () => filled, shown: false };
      openings.add(made);
      // Items known at the opening stand before the destructive group. Items that arrive in an open menu go after what is there, so that nothing a person is about to press moves.
      const all = joined(menu, contributed, late ? appended([BEFORE_LATER]) : beforeDestructive);
      return !('subscribe' in all) ? all : {
        items: all.items,
        subscribe: (update, upward) => {
          supersedeOthers(openings, made);
          made.shown = true;
          if (!upward || !late) {
            return all.subscribe(update);
          }

          const draw = (items: readonly MenuItem[] | null) => {
            update(items && upwardOf(items));
          };

          draw(all.items);
          return all.subscribe(draw);
        },
      };
    };

    return { extend, needsOf, sweep, getRowKey };
  }, [authority, notices, actions, definition, entry, route, tabs, tabId, connections, openings]);

  useLayoutEffect(() => {
    publish(extension);
  }, [publish, extension]);

  // The drawn rows are followed: what is asked of one is held while it is drawn, and read a moment after the table draws other rows, or comes to rest after a scroll.
  const later = useRef<() => void>(undefined);
  useLayoutEffect(() => {
    const page = [...document.querySelectorAll('[data-page-slot]')].find((slot) => slot.getAttribute('data-tab-id') === tabId);
    const held = new Map<string, () => void>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = () => {
      timer = undefined;
      const needs = extension.needsOf(new Set([...page?.querySelectorAll('tr[data-ov-menu-key]') ?? []].map((row) => row.getAttribute('data-ov-menu-key')!)));
      for (const need of needs) {
        if (!held.has(need)) {
          held.set(need, authority.want(need));
        }
      }

      for (const [need, release] of held) {
        if (!needs.has(need)) {
          held.delete(need);
          release();
        }
      }
    };

    const soon = () => {
      timer ??= setTimeout(read, ROWS_REST_MS);
    };

    const scrolled = () => {
      clearTimeout(timer);
      timer = undefined;
      soon();
    };

    const drawn = new MutationObserver(soon);
    if (page) {
      drawn.observe(page, { childList: true, subtree: true, attributeFilter: ['data-ov-menu-key'] });
      page.addEventListener('scroll', scrolled, true);
    }

    const stop = authority.subscribePoint('host/resource-item', soon);
    later.current = soon;
    soon();
    return () => {
      later.current = undefined;
      clearTimeout(timer);
      drawn.disconnect();
      page?.removeEventListener('scroll', scrolled, true);
      stop();
      for (const release of held.values()) {
        release();
      }

      extension.sweep(true);
    };
  }, [authority, extension, tabId, menuScope]);

  // A row's record can come, or name another object, with no row drawn anew.
  useEffect(() => later.current?.(), [rows, recordOf]);

  // An open menu goes with what it is of: its row, or what the host holds of the row's object.
  useEffect(() => {
    const check = () => {
      for (const open of openings) {
        const reading = readingOf(authority, open.need);
        const replaced = open.answered() && reading !== undefined && reading?.reference.incarnation !== open.incarnation;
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
