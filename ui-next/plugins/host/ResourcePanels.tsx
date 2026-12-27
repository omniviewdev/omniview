import { IconButton, menuTrigger, MissingValue, SectionCard, tip, useMenu } from '@omniviewdev/kit';
import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { useDetailLayout, type ArrangedItem, type DetailLayoutBinding } from '../../page/columnLayout';
import type { OwnerDetailStrip } from '../../page/DetailPage';
import { DetailFocus } from './DetailFocus';
import { useViewReads } from './DetailOutlets';
import { detailMenuTarget, subscribeDetailTarget } from './detailMenuTarget';
import { bindingLabel, useDetailPoints } from './detailPlacements';
import type { DetailScope } from './detailScope';
import type { ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { pluginOf } from './extensionDeclarations';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import { ExtensionView } from './ExtensionView';
import type { Graphs } from './graphHost';
import { contributorMark, contributorSignature } from './notices';
import type { PluginEntry } from './pluginStore';
import { ViewStays } from './ViewStays';
import styles from './DetailOutlets.module.css';

// The panels of other plugins on the page of a resource. A panel is a heading that the person opens: closed, no code of its plugin runs and nothing is read for it; open, it stands open on every object of its type. Its body keeps the
// height its offer says from the first frame, so that nothing above or below it moves when its data comes, is late or fails. What the person opened and hid is kept with the page's other choices for the type (`columnLayout`).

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

/** What the panels of one object's visit hold while the Overview is not drawn (another tab is chosen): the headings it showed, and what was opened where nothing can be kept. */
export type PanelVisit = {
  readonly held: () => PanelsHeld;
  readonly hold: (next: PanelsHeld) => void;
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

export default function ResourcePanels({ visit, scope, context, subject, layout, entries, strip, graphOf }: ResourcePanelsProps) {
  const requests = useMemo(() => [{ surface: 'resource-panel' as const, point: 'host/resource-panel', context }], [context]);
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

  const change = (id: string, patch: Pick<ArrangedItem, 'open' | 'hidden'>) => {
    const next = items.some(item => item.id === id) ? items.map(item => (item.id === id ? { ...item, ...patch } : item)) : [...items, { id, ...patch }];
    if (onArrangementChange) {
      onArrangementChange({ tabs: arrangement.tabs, sections: arrangement.sections, panels: next });
    } else {
      setLocal(next);
    }
  };

  return <DetailFocus id={strip.id} selected={strip.selected}>
    {headings.map(heading => <ViewStays key={heading.offer} authority={scope.authority} binding={bindings.find(binding => binding.offer === heading.offer)}><Panel scope={scope} heading={heading} entries={entries} subject={subject} refreshes={strip.refreshes} graphOf={graphOf}
      placement={point?.placement} binding={bindings.find(binding => binding.offer === heading.offer)} open={items.some(item => item.id === heading.offer && item.open === true)}
      onOpenChange={open => {
        change(heading.offer, { open });
      }}
      onHide={onArrangementChange && (() => {
        change(heading.offer, { hidden: true });
      })} /></ViewStays>)}
  </DetailFocus>;
}

type PanelProps = {
  readonly scope: DetailScope;
  readonly heading: Heading;
  readonly entries: readonly PluginEntry[];
  readonly subject: string;
  readonly refreshes: number;
  readonly graphOf: Graphs['page'];
  readonly placement: ExtensionPlacement | undefined;
  /** Absent while the offer is not there to run: its plugin is off or being loaded, or its condition no longer holds. */
  readonly binding: ExtensionBinding | undefined;
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly onHide: (() => void) | undefined;
};

function Panel({ scope, heading, entries, subject, refreshes, graphOf, placement, binding, open, onOpenChange, onHide }: PanelProps) {
  const plugin = pluginOf(heading.offer);
  const by = contributorSignature(entries, scope.authority, plugin);
  const opening = useOpening(scope, heading.opens === undefined ? undefined : `${plugin}/${heading.opens}`);
  const menu = useMenu(() => (onHide ? [{ kind: 'action', id: 'hide', label: 'Hide', onSelect: onHide }] : null), onHide);
  // Closed while its last start never finished, until the person opens it.
  const [held, setHeld] = useState(() => stuck(heading.offer));
  const shown = open && !held;
  const framed = binding !== undefined || open;
  return <SectionCard title={heading.label} meta={by} mark={contributorMark(entries, scope.authority, plugin)} rows={framed ? heading.rows : undefined}
    collapse={framed ? { open: shown, onOpenChange: next => {
      starting(heading.offer, false);
      setHeld(false);
      onOpenChange(next);
    } } : undefined}
    actions={<>
      {binding && opening && <IconButton icon="external-link" label={`Open ${by}`} variant="ghost" size="row" {...tip(`Open ${by}`)} onClick={opening} />}
      {onHide && <IconButton icon="ellipsis" label={`More for ${heading.label}`} variant="ghost" size="row" {...menuTrigger(menu)} />}
    </>}>
    {!shown ? null : binding && placement ? <PanelView scope={scope} placement={placement} binding={binding} subject={subject} refreshes={refreshes} by={by} graphOf={graphOf} />
      : <div className={styles.panelLine}><MissingValue state="unknown" reason="It is not available." /></div>}
  </SectionCard>;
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
/** Where the window keeps that a panel is starting. One whose last start never finished (its view held the window) is drawn closed, or every object of its type would hold it again, after a restart too. */
const STARTING = 'ov.panel.starting:';
/** How long a view has to be drawn, or to fail, before its start is taken to have finished: a view that holds the window never lets this run out. */
const STARTED_MS = 7_000;

/** Whether the start of a panel's view never finished. Where the window keeps nothing it did. */
function stuck(offer: string): boolean {
  try {
    return window.localStorage.getItem(STARTING + offer) !== null;
  } catch {
    return false;
  }
}

function starting(offer: string, on: boolean): void {
  try {
    if (on) {
      window.localStorage.setItem(STARTING + offer, '1');
    } else {
      window.localStorage.removeItem(STARTING + offer);
    }
  } catch {
    // A window that keeps nothing keeps no guard.
  }
}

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
  useLayoutEffect(() => {
    if (!near) {
      return undefined;
    }

    starting(offer, true);
    const finished = setTimeout(starting, STARTED_MS, offer, false);
    return () => {
      clearTimeout(finished);
      starting(offer, false);
    };
  }, [near, offer]);
  const drawn = useCallback(() => {
    // A view that holds the window does so as it is drawn or right after: the mark stays for a moment past it.
    setTimeout(starting, 1_000, offer, false);
  }, [offer]);
  // A panel that the page opens with takes no focus of its own: only a person who pressed in it or came by the keyboard has it there.
  const asked = useRef(false);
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
  return <div ref={around} className={styles.panel} onPointerDownCapture={() => {
    asked.current = true;
  }} onFocus={event => {
    if (!asked.current) {
      const from = event.relatedTarget;
      if (from instanceof HTMLElement) {
        from.focus({ preventScroll: true });
      } else if (event.target instanceof HTMLElement) {
        event.target.blur();
      }
    }
  }}>
    {near && <ExtensionView key={`${placement.generation}/${binding.generation}`} surface="resource-panel" placement={placement} binding={binding} reads={reads} page={subject} by={by} refreshes={refreshes} onDrawn={drawn} />}
  </div>;
}
