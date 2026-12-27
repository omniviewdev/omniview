import { IconButton, LoadingRegion, menuTrigger, MissingValue, SectionCard, SectionPart, tip, useMenu } from '@omniviewdev/kit';
import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, Fragment, type ReactNode } from 'react';
import { useDetailLayout, type ArrangedItem, type DetailLayoutBinding } from '../../page/columnLayout';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { useViewReads } from './DetailOutlets';
import { detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel, useDetailPoints } from './detailPlacements';
import type { DetailScope } from './detailScope';
import type { ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { pluginOf } from './extensionDeclarations';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import { ExtensionView } from './ExtensionView';
import type { Graphs } from './graphHost';
import { besides, contributorMark, contributorSignature } from './notices';
import type { PluginEntry } from './pluginStore';
import { ViewStays } from './ViewStays';
import { retried, starting, stuck } from './panelStarts';
import { PLUGIN_FAILED, PLUGIN_OFF } from './extensionWords';
import { Staying, type StayingPart } from '../../page/Staying';
import styles from './DetailOutlets.module.css';
import type { cardMark } from './DetailScalar';

// The panels of other plugins on the page of a resource. A panel is a heading that the person opens: closed, no code of its plugin runs and nothing is read for it; open, it stands open on every object of its type. Its body keeps the
// height its offer says from the first frame, so that nothing above or below it moves when its data comes, is late or fails. What the person opened and hid is kept with the page's other choices for the type (`columnLayout`).
// A plugin that has a card and a panel as the page draws them has one frame for them: the card's title, its facts, its panels as parts under them, one menu. Other plugins' panels have their own frames. What stands on the page stays as it stands until the
// object is left: a card that comes later has its own frame below, and a card that goes leaves its heading.

/** The rows of the body of each size. */
const ROWS = { small: 5, medium: 10, large: 15 } as const;
const NONE: readonly ExtensionBinding[] = Object.freeze([]);

export type Heading = { readonly offer: string; readonly label: string; readonly rows: number; readonly opens: string | undefined };

function headingOf(binding: ExtensionBinding, all: readonly ExtensionBinding[]): Heading {
  const { declaration } = binding;
  // A panel's offer has a size: the decoder refuses one without it.
  const size = 'size' in declaration ? declaration.size : undefined;
  return { offer: binding.offer, label: bindingLabel(binding, all), rows: ROWS[size ?? 'small'], opens: 'opens' in declaration ? declaration.opens : undefined };
}

const same = (a: Heading, b: Heading): boolean => a.offer === b.offer && a.label === b.label && a.rows === b.rows && a.opens === b.opens;

/**
 * The headings of one visit, after `kept`: a heading that was shown keeps its place until the page is left, also while its plugin is turned off, reloaded, or its condition says no or is not known; one that comes to apply later joins at the
 * end; and one the person hid is gone at once. `kept` itself where nothing changed.
 */
function headingsAfter(kept: readonly Heading[], bindings: readonly ExtensionBinding[], items: readonly ArrangedItem[]): readonly Heading[] {
  const hidden = new Set(items.filter(item => item.hidden).map(item => item.id));
  const fresh = new Map(bindings.map(binding => [binding.offer, headingOf(binding, bindings)]));
  const next = kept.filter(heading => !hidden.has(heading.offer)).map(heading => fresh.get(heading.offer) ?? heading);
  const held = new Set(next.map(heading => heading.offer));
  for (const [offer, heading] of fresh) {
    if (!held.has(offer) && !hidden.has(offer)) {
      next.push(heading);
    }
  }

  return next.length === kept.length && next.every((heading, at) => same(heading, kept[at])) ? kept : next;
}

/**
 * What the panels of one object's visit hold while the Overview is not drawn (another tab is chosen): the headings it showed, and what was opened where nothing can be kept. And the offers that apply and have no room, which the page's menu lists:
 * `crowd` says them, one offer per line.
 */
export type PanelVisit = {
  readonly held: () => PanelsHeld;
  readonly hold: (next: PanelsHeld) => void;
  readonly crowd: (offers: string) => void;
  readonly crowded: () => string;
  readonly subscribe: (notify: () => void) => () => void;
};
export type PanelsHeld = { readonly kept: readonly Heading[]; readonly open: readonly ArrangedItem[] };

export type ResourcePanelsProps = {
  readonly visit: PanelVisit;
  readonly scope: DetailScope;
  /** The facts of the resource, as every point of the host at a resource is told them. */
  readonly context: unknown;
  /** The page's resource as text: what a panel's lent reads and links are of. */
  readonly subject: string;
  readonly layout: DetailLayoutBinding | undefined;
  readonly entries: readonly PluginEntry[];
  readonly strip: Pick<OwnerDetailStrip, 'id' | 'selected' | 'refreshes'>;
  readonly graphOf: Graphs['page'];
};

/** A card of the page, and the plugin whose it is. */
export type Card = {
  readonly plugin: string; readonly offer: string; readonly key: string; readonly title: string; readonly meta: string | undefined; readonly mark: ReturnType<typeof cardMark>;
  /** The card, in its own frame, or (`within`) its answer alone. */
  readonly draw: (within?: 'line' | 'padded') => ReactNode;
};
/** What a plugin had when it was first drawn: the cards its one frame holds, none where it had no card with a panel then, and everything else it had. */
type Stand = { readonly plugin: string; readonly framed: readonly Card[]; readonly first: readonly string[] };
/** What stands on the page, and the order its places came in: a plugin's place (`plugin:`), or that of one card or panel that came after its plugin's. */
type Page = { readonly stands: readonly Stand[]; readonly order: readonly string[] };
const EMPTY_PAGE: Page = { stands: [], order: [] };
type PanelBlock = StayingPart & { readonly plugin: string; readonly offer: string; readonly label: string; readonly binding: ExtensionBinding | undefined };

const NO_REQUESTS: readonly never[] = Object.freeze([]);

/** The cards of others and their panels, in the order the page draws them. Nothing is asked of panels before one is `offered`. */
export function ResourcePanels({ visit, scope, context, subject, layout, entries, strip, graphOf, offered, cards, settled, point: at = 'host/resource-panel' }: ResourcePanelsProps & {
  readonly offered: boolean; readonly cards: readonly Card[]; readonly settled: boolean;
  /** The host's point of the panels: that of an object's page, or that of the page of a connection. */
  readonly point?: 'host/resource-panel' | 'host/connection-panel';
}) {
  const requests = useMemo(() => offered ? [{ surface: at === 'host/resource-panel' ? 'resource-panel' as const : 'connection-panel' as const, point: at, context }] : NO_REQUESTS, [offered, at, context]);
  const { displayed } = useDetailPoints(scope, requests);
  const point = displayed[0];
  const bindings = point?.bindings ?? NONE;
  const { arrangement, onArrangementChange } = useDetailLayout(layout);
  // Where nothing can be kept, a panel still opens, for as long as the page is here.
  const [local, setLocal] = useState(() => visit.held().open);
  const items = onArrangementChange ? arrangement.panels : local;
  const [kept, setKept] = useState(() => visit.held().kept);
  const headings = headingsAfter(kept, bindings, items);
  if (headings !== kept) {
    setKept(headings);
  }

  useEffect(() => {
    visit.hold({ kept: headings, open: local });
  }, [visit, headings, local]);

  const placement = point?.placement;
  const slots = useMemo(() => (notify: () => void) => scope.authority.subscribeSlots(notify), [scope.authority]);
  // What applies and is not on the page: the limit left it out.
  const crowded = useSyncExternalStore(slots, () => {
    if (placement === undefined) {
      return '';
    }

    const taken = new Set([...headings.map(heading => heading.offer), ...items.filter(item => item.hidden).map(item => item.id)]);
    return scope.authority.point(at).filter(binding => !taken.has(binding.offer) && scope.authority.unshown(placement, binding.offer) === undefined).map(binding => binding.offer).join('\n');
  });
  useEffect(() => {
    visit.crowd(crowded);
  }, [visit, crowded]);

  const change = (id: string, patch: Pick<ArrangedItem, 'open' | 'hidden'>) => {
    const next = items.some(item => item.id === id) ? items.map(item => (item.id === id ? { ...item, ...patch } : item)) : [...items, { id, ...patch }];
    if (onArrangementChange) {
      onArrangementChange({ tabs: arrangement.tabs, sections: arrangement.sections, panels: next });
    } else {
      setLocal(next);
    }
  };

  // What stands, decided as each plugin first comes: the plugins in the cards' order, then those that have panels alone. What comes later is placed after all of them, and moves nothing that is on the page.
  const [stored, setPage] = useState(EMPTY_PAGE);
  const page = standing(stored, cards, headings.map(heading => heading.offer));
  // Kept once every condition is answered and a turn has passed with nothing new, as the points tell of what an answer lets in just after it: before that an offer may only be late, and what is drawn then is made again.
  useEffect(() => {
    if (!settled || page === stored) {
      return undefined;
    }

    const keep = setTimeout(setPage, 0, page);
    return () => {
      clearTimeout(keep);
    };
  }, [settled, page, stored]);

  const panels: readonly PanelBlock[] = headings.map(heading => {
    const binding = bindings.find(candidate => candidate.offer === heading.offer);
    const plugin = pluginOf(heading.offer);
    const key = `panel:${heading.offer}`;
    return {
      plugin,
      offer: heading.offer,
      label: heading.label,
      key,
      binding,
      node: <Panel scope={scope} heading={heading} entries={entries} subject={subject} refreshes={strip.refreshes} graphOf={graphOf} part={page.stands.some(stand => stand.framed.length > 0 && stand.first.includes(key))}
        placement={placement} binding={binding} open={items.some(item => item.id === heading.offer && item.open === true)}
        onOpenChange={open => {
          change(heading.offer, { open });
        }}
        onHide={onArrangementChange && (() => {
          change(heading.offer, { hidden: true });
        })} />,
    };
  });
  const onHideOffer = onArrangementChange && ((offer: string) => {
    change(offer, { hidden: true });
  });
  return <>
    {page.order.map(place => {
      const stand = page.stands.find(one => `plugin:${one.plugin}` === place);
      if (stand) {
        return <ViewStays key={place} authority={scope.authority}><PluginBlock authority={scope.authority} by={contributorSignature(entries, scope.authority, stand.plugin)} stand={stand} cards={cards} panels={panels} onHide={onHideOffer} /></ViewStays>;
      }

      // What came late keeps its place also while it is gone: what it throws as it goes is caught there.
      const panel = panels.find(one => one.key === place);
      const card = cards.find(one => `card:${one.offer}` === place);
      return <ViewStays key={place} authority={scope.authority} binding={panel?.binding}>{panel ? panel.node : card ? <Fragment key={card.key}>{card.draw()}</Fragment> : null}</ViewStays>;
    })}
  </>;
}

/** `page` with what has come since: the same object where nothing has. `offers` are the panels' headings. */
function standing(page: Page, cards: readonly Card[], offers: readonly string[]): Page {
  const plugins = [...new Set([...cards.map(card => card.plugin), ...offers.map(pluginOf)])];
  const stands: Stand[] = [];
  const order: string[] = [];
  for (const plugin of plugins) {
    const theirs = cards.filter(card => card.plugin === plugin);
    const panels = offers.filter(offer => pluginOf(offer) === plugin).map(offer => `panel:${offer}`);
    const stand = page.stands.find(one => one.plugin === plugin);
    if (!stand) {
      const framed = panels.length > 0 ? theirs : [];
      stands.push({ plugin, framed, first: [...theirs.map(card => `card:${card.offer}`), ...panels] });
      order.push(`plugin:${plugin}`);
    } else {
      order.push(...[...theirs.map(card => `card:${card.offer}`), ...panels].filter(one => !stand.first.includes(one) && !page.order.includes(one)));
    }
  }

  return order.length === 0 ? page : { stands: [...page.stands, ...stands], order: [...page.order, ...order] };
}

/** What one plugin had as it was first drawn: its one frame of cards and panels, where it had both, or else each in its own frame. */
function PluginBlock({ authority, by, stand, cards, panels, onHide }: {
  readonly authority: DetailScope['authority']; readonly by: string; readonly stand: Stand; readonly cards: readonly Card[]; readonly panels: readonly PanelBlock[]; readonly onHide: ((offer: string) => void) | undefined;
}) {
  const standing = useStanding(authority, stand.plugin);
  const framed = stand.framed.length > 0;
  const theirs = panels.filter(panel => stand.first.includes(panel.key));
  const hide = framed && theirs.length > 0 ? onHide : undefined;
  const menu = useMenu(() => (hide ? theirs.map(panel => ({ kind: 'action' as const, id: panel.offer, label: `Hide ${panel.label}`, onSelect: () => {
    hide(panel.offer);
  } })) : null), hide);
  // Each panel and card leaves through a boundary of its own: its siblings are not drawn anew for what its view throws.
  const around = (content: ReactNode, block: { readonly binding?: ExtensionBinding | undefined } | undefined) => <ViewStays authority={authority} binding={block?.binding}>{content}</ViewStays>;
  if (!framed) {
    const own = cards.filter(card => stand.first.includes(`card:${card.offer}`)).map(card => ({ key: card.key, node: card.draw(), binding: undefined }));
    return <Staying items={[...own, ...theirs]} around={around} />;
  }

  const [head, ...more] = stand.framed;
  const facts = (first: Card, line: boolean) => {
    const card = cards.find(candidate => candidate.offer === first.offer);
    return card === undefined
      ? <div className={line ? styles.answerLine : styles.facts}>{standing === 'starting' ? <span role="status">Loading…</span> : <><MissingValue state="unknown" reason="It is not available." />Not available</>}</div>
      : <ViewStays key={card.key} authority={authority}>{card.draw(line ? 'line' : 'padded')}</ViewStays>;
  };

  const standingCard = cards.find(candidate => candidate.offer === head.offer) ?? head;
  return <SectionCard title={standingCard.title} meta={standingCard.meta} mark={standingCard.mark} actions={hide ? <IconButton icon="ellipsis" label={`More for ${by}`} variant="ghost" size="row" {...menuTrigger(menu)} /> : undefined}>
    {facts(head, theirs.length > 0)}
    {more.map(card => <SectionPart key={card.offer} title={card.title}>{facts(card, theirs.length > 0)}</SectionPart>)}
    <Staying items={theirs} around={around} />
  </SectionCard>;
}

type PanelProps = {
  readonly scope: DetailScope;
  readonly heading: Heading;
  readonly entries: readonly PluginEntry[];
  readonly subject: string;
  readonly refreshes: number;
  readonly graphOf: Graphs['page'];
  readonly placement: ExtensionPlacement | undefined;
  /** Whether the panel is a part of its plugin's card, and not a frame of its own. */
  readonly part: boolean;
  /** Absent while the offer is not there to run: its plugin is off or being loaded, or its condition no longer holds. */
  readonly binding: ExtensionBinding | undefined;
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly onHide: (() => void) | undefined;
};

function Panel({ scope, heading, entries, subject, refreshes, graphOf, placement, binding, open, onOpenChange, onHide, part }: PanelProps) {
  const plugin = pluginOf(heading.offer);
  const by = contributorSignature(entries, scope.authority, plugin);
  const opening = useOpening(scope, heading.opens === undefined ? undefined : `${plugin}/${heading.opens}`);
  const menu = useMenu(() => (onHide ? [{ kind: 'action', id: 'hide', label: 'Hide', onSelect: onHide }] : null), onHide);
  // Closed while its last start never finished, until the person opens it.
  const [held, setHeld] = useState(() => stuck(heading.offer));
  const shown = open && !held;
  const framed = binding !== undefined || open;
  const collapse = framed ? { open: shown, onOpenChange: (next: boolean) => {
    retried(heading.offer);
    setHeld(false);
    onOpenChange(next);
  } } : undefined;
  const opens = binding && opening && <IconButton icon="external-link" label={`Open ${by}`} variant="ghost" size="row" {...tip(`Open ${by}`)} onClick={opening} />;
  const standing = useStanding(scope.authority, plugin);
  // A plugin on its way is loading and no failure; one that is off or did not start says so.
  const away = standing === 'off' ? PLUGIN_OFF : standing === 'failed' ? PLUGIN_FAILED : 'It is not available.';
  const body = !shown ? null : binding && placement ? <PanelView scope={scope} placement={placement} binding={binding} subject={subject} refreshes={refreshes} by={by} graphOf={graphOf} />
    : standing === 'starting' ? <LoadingRegion label={heading.label} />
      : <div className={styles.panelLine}><MissingValue state="unknown" reason={away} />{standing === 'off' || standing === 'failed' ? away : null}</div>;
  if (part) {
    return <SectionPart title={heading.label} by={besides(heading.label, by)} rows={framed ? heading.rows : undefined} collapse={collapse} actions={opens}>{body}</SectionPart>;
  }

  return <SectionCard title={heading.label} meta={besides(heading.label, by)} mark={contributorMark(entries, scope.authority, plugin)} rows={framed ? heading.rows : undefined} collapse={collapse}
    actions={<>
      {opens}
      {onHide && <IconButton icon="ellipsis" label={`More for ${heading.label}`} variant="ghost" size="row" {...menuTrigger(menu)} />}
    </>}>
    {body}
  </SectionCard>;
}

/** Where a plugin's extensions stand (`ExtensionAuthority.standing`). */
function useStanding(authority: DetailScope['authority'], plugin: string) {
  const subscribe = useCallback((notify: () => void) => authority.subscribeCatalogue(notify), [authority]);
  return useSyncExternalStore(subscribe, () => authority.standing(plugin));
}

/** What a panel's heading opens: a tab the same plugin adds to the page, or its view in the sidebar of the page's plugin. Nothing while neither is there to open. */
function useOpening(scope: DetailScope, offer: string | undefined): (() => void) | undefined {
  const { authority } = scope;
  const navigation = useContext(ExtensionMenuNavigationContext);
  const subscribe = useMemo(() => (notify: () => void) => {
    const stops = [subscribeDetailTarget(authority, notify), authority.subscribeSlots(notify)];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  }, [authority]);
  const where = useSyncExternalStore(subscribe, () => {
    if (offer === undefined) {
      return undefined;
    }

    // The strip on screen is told of after it is drawn: until then there is no tab to open.
    if (detailMenuTarget(authority, scope, 'host/resource-tab', offer)) {
      return 'tab';
    }

    return navigation?.canOpenOwnView(offer, scope.connection) ? 'sidebar' : undefined;
  });
  if (offer === undefined || where === undefined) {
    return undefined;
  }

  return () => {
    if (where === 'tab') {
      detailMenuTarget(authority, scope, 'host/resource-tab', offer)?.(scope.current);
    } else {
      navigation?.openOwnView(offer, scope.connection, scope.current);
    }
  };
}

/** The body of an open panel: its view, started when the panel is within a screen of what is visible, and kept until the page goes. */
/** How long a view has to be drawn, or to fail, before its start is taken to have finished: a view that holds the window never lets this run out. */
const STARTED_MS = 7_000;

function PanelView({ scope, placement, binding, subject, refreshes, by, graphOf }: {
  readonly scope: DetailScope; readonly placement: ExtensionPlacement; readonly binding: ExtensionBinding; readonly subject: string; readonly refreshes: number; readonly by: string; readonly graphOf: Graphs['page'];
}) {
  const around = useRef<HTMLDivElement>(null);
  const [near, setNear] = useState(() => typeof IntersectionObserver === 'undefined');
  useEffect(() => {
    if (near) {
      return undefined;
    }

    // The margin is of the box the page scrolls in: a margin of the window would not reach past that box's edge.
    let root = around.current!.parentElement;
    while (root && !/auto|scroll/.test(getComputedStyle(root).overflowY)) {
      root = root.parentElement;
    }

    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) {
        setNear(true);
      }
    }, { root, rootMargin: '100% 0px' });
    observer.observe(around.current!);
    return () => {
      observer.disconnect();
    };
  }, [near]);
  const reads = useViewReads(graphOf, pluginOf(binding.offer), subject, scope.current);
  // Marked before the view starts, and unmarked once it is drawn, after a while, or when it is taken away: a window that is held does none of these.
  const { offer } = binding;
  const settling = useRef<ReturnType<typeof setTimeout>>(undefined);
  // Whether focus may stay in the panel: only a person who pressed in it or came by the keyboard has it there while it starts, and whoever sets it once it is drawn.
  const asked = useRef(false);
  useLayoutEffect(() => {
    if (!near) {
      return undefined;
    }

    starting(offer, true);
    const finished = setTimeout(starting, STARTED_MS, offer, false);
    return () => {
      clearTimeout(finished);
      clearTimeout(settling.current);
      starting(offer, false);
    };
  }, [near, offer]);
  const drawn = useCallback(() => {
    // A view that holds the window does so as it is drawn or right after: the mark stays for a moment past it.
    settling.current = setTimeout(() => {
      starting(offer, false);
      asked.current = true;
    }, 1_000);
  }, [offer]);
  // A panel that the page opens with takes no focus of its own as it starts. Past that, a screen reader may set it with no press and no key.
  useEffect(() => {
    const keyed = (event: KeyboardEvent) => {
      if (event.key === 'Tab') {
        asked.current = true;
      }
    };

    document.addEventListener('keydown', keyed, true);
    return () => {
      document.removeEventListener('keydown', keyed, true);
    };
  }, []);
  const pressed = () => {
    asked.current = true;
  };

  // A screen reader's press sends the mouse's events and no pointer's.
  return <div ref={around} className={styles.panel} onPointerDownCapture={pressed} onMouseDownCapture={pressed} onFocus={event => {
    if (!asked.current) {
      const from = event.relatedTarget;
      if (from instanceof HTMLElement) {
        from.focus({ preventScroll: true });
      } else if (event.target instanceof HTMLElement) {
        event.target.blur();
      }
    }
  }}>
    {near && <ExtensionView key={`${placement.generation}/${binding.generation}`} surface={binding.placement === 'connection-panel' ? 'connection-panel' : 'resource-panel'} placement={placement} binding={binding} reads={reads} page={subject} by={by} refreshes={refreshes} onDrawn={drawn} />}
  </div>;
}
