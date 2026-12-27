import { EmptyState, Button, LinkProvider, LoadingRegion, MissingValue, Notice, PENDING_DELAY_MS, SLOW_PENDING_MS, usePendingVisible, type LinkHandler } from '@omniviewdev/kit';
import { PluginContext, type NotificationOptions } from '@omniviewdev/runtime';
import type { PlacementOf } from '@omniviewdev/runtime/internal/extensions-v2';
import type { OfferLinkedV2, ViewGraphV2 } from '@omniviewdev/runtime/ui/extensions/v2';
// The runtime's own context object, by the path the build resolves `@omniviewdev/runtime` to (`vite.config.ts`, `resolve.alias`): the package's entry does not export it, and the hooks of the curated entry read this one.
import { ActivityActionsContext } from '../../../packages/omniviewdev-runtime/src/activity/context';
import { Component, createRef, Suspense, useCallback, useContext, useEffect, useInsertionEffect, useLayoutEffect, useMemo, useState, useSyncExternalStore, type ContextType, type ReactElement, type ReactNode } from 'react';
import { PlacementBoundary } from '../../page';
import { NoticesProvider } from '../../shell/notices/context';
import { PaletteProvider } from '../../shell/palette/context';
import { PanelProvider } from '../../shell/panel/context';
import { SettingsProvider } from '../../shell/settings/context';
import { TabsProvider } from '../../shell/tabs/context';
import { countedDrafts, DraftScope } from '../../shell/useHeldDraft';
import { EXTENSION_INPUT_CHANGED, type ExtensionAuthority, type ExtensionBinding, type ExtensionDemand, type ExtensionPlacement } from './extensionAuthority';
import { ContributorLinksContext, ExtensionAuthorityContext, type ContributorLinks } from './extensionAuthorityContext';
import { ExtensionMenuNavigationContext } from './extensionMenuNavigation';
import { recordKey } from './extensionDiagnostics';
import { linkedOfferOf, pluginOf } from './extensionDeclarations';
import { LentReaderContext, type LentRow } from '../../../packages/omniviewdev-runtime/src/viewdata/lentReader';
import { linkedFor, linkedTargetOf, type LinkedAnswer } from './extensionLinked';
import { loadExtensionBody, neverRead, EXTENSION_DEADLINE_MS, type ExtensionBody } from './extensionRoleLoader';
import styles from './DetailOutlets.module.css';
import { leaving } from './ViewStays';

type Props = {
  /** The foreground outlet owns both handles. Never derive either from a tab title, route or contributor prop. */
  readonly placement: ExtensionPlacement | undefined;
  readonly binding: ExtensionBinding | undefined;
  /** What the Body reads the graph through (`ViewProps`), made by the page for the view's contributor and held for as long as both are what they are. */
  readonly reads?: ViewGraphV2 | undefined;
  /** The connection the view stands on, with the resource that the page shows where it shows one (a `LentPage`, as text): what its `useBinding` reads with `of`. */
  readonly page?: string | undefined;
  /** Why the view is not here, where the host knows: said in place of the general advice. */
  readonly why?: string | undefined;
  /** What Retry does where the reason is one that the host can try again. */
  readonly onReread?: (() => void) | undefined;
  /** Told once the view's Body is drawn. */
  readonly onDrawn?: (() => void) | undefined;
  /** The view's own code failed here before, in these words: nothing of it runs until a person's Retry, also not a newer build mounted in the same place. */
  readonly held?: string | undefined;
  /** The view's code did not load, did not draw in time, or threw while it drew. */
  readonly onFailed?: ((why: string) => void) | undefined;
  /** The view is away because its connection does not serve what it asks: no one withdrew it, so it starts again when the connection does. */
  readonly unserved?: boolean | undefined;
} & ({ readonly surface: 'sidebar'; readonly onBack?: (() => void) | undefined; readonly by?: never; readonly refreshes?: never }
  | { readonly surface?: 'detail-tab' | 'resource-tab' | undefined; readonly onBack?: never; readonly by?: never; readonly refreshes?: never }
  /** A panel on a page: `by` is its plugin's name, which what it says of itself names, and `refreshes` the page's count of the person's Refresh, which its view is given. */
  | { readonly surface: 'resource-panel' | 'connection-panel'; readonly onBack?: never; readonly by: string; readonly refreshes: number });
type Visit = {
  readonly authority: ExtensionAuthority; readonly demand: ExtensionDemand; readonly started: number; committed: boolean;
  /** When the Body arrived: its render is timed from here to its first commit, which is the commit of the wait that stands for it when it suspends, so a wait for its data is never render time. Unset once timed. */
  bodyAt?: number;
};
type Mount = { readonly visit: Visit; readonly Body?: ExtensionBody };
type State = { readonly mount: Mount | null };

// A view can use kit presentation, not the surrounding page's link handler. Even a copied href has no owner locator.
const isolatedLinks: LinkHandler = { hrefOf: () => '#', onOpen: () => { /* No page navigation from a Body. */ } };

/**
 * The links of a view that reads what is linked, as its rows stand: a press on a row it was given opens the resource the row names, as a link to it would. A view names a row by its handle alone, so it opens nothing that the host did
 * not tell it here, and what a press opens is what the handle names when it is pressed: a row that was taken back since it was drawn opens nothing.
 */
function linksOf(authority: ExtensionAuthority, demand: ExtensionDemand, offer: OfferLinkedV2, answer: LinkedAnswer | undefined, resources: ContributorLinks | undefined): LinkHandler {
  const contributor = pluginOf(demand.binding.offer);
  return {
    ...isolatedLinks,
    trusts: resources?.trusts,
    linked: handle => {
      const drawn = linkedTargetOf(answer, offer, handle);
      if (drawn === undefined) {
        return undefined;
      }

      const href = resources?.hrefOf(drawn);
      // The address of another plugin's resource names its connection, which the contributor is not told: the link has none, and the press opens the page.
      return href === undefined ? 'No page shows it.' : { href: drawn.plugin === contributor ? href : '#', open: activation => {
        const named = linkedTargetOf(authority.linkedOf(demand), offer, handle);
        if (named !== undefined) {
          resources!.onOpen(named, activation);
        }
      } };
    },
  };
}

/** The links of a view to the rows another plugin lent it (`row.target`): a press opens the row where the host holds it. */
function LentLinks({ rows, around, children }: { readonly rows: ReadonlyMap<string, LentRow>; readonly around: LinkHandler; readonly children: ReactNode }) {
  const resources = useContext(ContributorLinksContext);
  const links = useMemo((): LinkHandler => ({
    ...around,
    linked: handle => {
      const row = rows.get(handle);
      if (row === undefined) {
        return around.linked?.(handle);
      }

      const href = resources?.hrefOf(row);
      // The address of another plugin's resource names its connection, which the contributor is not told: the link has none, and the press opens the page.
      return href === undefined ? 'No page shows it.' : { href: '#', open: activation => {
        resources!.onOpen(row, activation);
      } };
    },
  }), [around, resources, rows]);
  return <LinkProvider handler={links}>{children}</LinkProvider>;
}

/** What the page's resource is linked to, as far as this offer reads it: rows by their handles, and no address, lease or owner context. */
function LinkedBody({ authority, demand, offer, reads, lentRows, Body }: {
  readonly authority: ExtensionAuthority; readonly demand: ExtensionDemand; readonly offer: OfferLinkedV2; readonly reads: (Partial<ViewGraphV2> & { readonly refreshes?: number }) | undefined; readonly lentRows: ReadonlyMap<string, LentRow>; readonly Body: ExtensionBody;
}) {
  const subscribe = useCallback((notify: () => void) => authority.subscribeLinked(notify), [authority]);
  const answer = useSyncExternalStore(subscribe, () => authority.linkedOf(demand));
  const linked = useMemo(() => linkedFor(answer, offer), [answer, offer]);
  const resources = useContext(ContributorLinksContext);
  // Another handler when the rows change, so that every link of the view is drawn again, one that the contributor memoised too.
  const links = linksOf(authority, demand, offer, answer, resources);
  return <LentLinks rows={lentRows} around={links}><Body input={demand.input} linked={linked} {...reads} /></LentLinks>;
}

/**
 * The runtime's hooks tell the window's activity centre when a read fails (`useConnections` turns the failure into an empty list and says so there). For a contributor's view that failure is the contributor's: it is counted (`ExtensionAuthority.backendCalls`).
 */
function Attributed({ authority, binding, children }: { readonly authority: ExtensionAuthority; readonly binding: ExtensionBinding; readonly children: ReactNode }) {
  const actions = useContext(ActivityActionsContext);
  const attributed = useMemo(() => actions && {
    ...actions,
    notify: async (options: NotificationOptions, plugin?: string) => {
      authority.countFailure(binding);
      return actions.notify(options, plugin);
    },
  }, [actions, authority, binding]);
  return <ActivityActionsContext.Provider value={attributed}>{children}</ActivityActionsContext.Provider>;
}

/** React checks this snapshot again before a concurrent render commits. A queued parent update alone cannot fence that commit. */
function LiveBody({ authority, demand, onCommit, body }: { readonly authority: ExtensionAuthority; readonly demand: ExtensionDemand; readonly onCommit: (demand: ExtensionDemand) => void; readonly body: ReactElement }) {
  const { signal } = demand;
  const subscribe = useCallback((notify: () => void) => {
    signal.addEventListener('abort', notify, { once: true });
    return () => {
      signal.removeEventListener('abort', notify);
    };
  }, [signal]);
  const isWithdrawn = useSyncExternalStore(subscribe, () => signal.aborted);
  useLayoutEffect(() => {
    onCommit(demand);
  }, [demand, onCommit]);
  // Keep kit presentation. Do not lend the peer the surrounding page's stores, session controls or routes. Its data hooks read the window's query cache, in the partition of its own plugin ID (`extensionRuntime.ts`), and a plugin ID that an ancestor provides never takes the place of that one.
  return isWithdrawn ? null : (
    <ExtensionAuthorityContext.Provider value={null}>
      <ExtensionMenuNavigationContext.Provider value={null}>
        <PluginContext.Provider value={undefined}>
          <TabsProvider store={null}>
            <PanelProvider panel={null}>
              <PaletteProvider palette={null}>
                <SettingsProvider settings={null}>
                  <NoticesProvider notices={null}>
                    <LinkProvider handler={isolatedLinks}><Attributed authority={authority} binding={demand.binding}>{body}</Attributed></LinkProvider>
                  </NoticesProvider>
                </SettingsProvider>
              </PaletteProvider>
            </PanelProvider>
          </TabsProvider>
        </PluginContext.Provider>
      </ExtensionMenuNavigationContext.Provider>
    </ExtensionAuthorityContext.Provider>
  );
}

function Loading({ visit, panel, onTimeout, onShown }: { readonly visit: Visit; readonly panel: boolean; readonly onTimeout?: (token: ExtensionDemand) => void; readonly onShown?: (token: ExtensionDemand) => void }) {
  const { demand } = visit;
  // The native role read and the first suspended render share one deadline. A later suspension is a new local wait.
  const [elapsed] = useState(() => (visit.committed ? 0 : performance.now() - visit.started));
  const announced = usePendingVisible(true, { delayMs: Math.max(0, PENDING_DELAY_MS - elapsed) });
  const slow = usePendingVisible(true, { delayMs: Math.max(0, SLOW_PENDING_MS - elapsed) });
  // The wait that stands for a Body that suspended is the first commit of that Body: its render ended there.
  useLayoutEffect(() => {
    onShown?.(demand);
  }, [demand, onShown]);
  useEffect(() => {
    if (onTimeout === undefined) {
      return undefined;
    }

    const expire = setTimeout(() => {
      onTimeout(demand);
    }, Math.max(0, EXTENSION_DEADLINE_MS - elapsed));
    return () => {
      clearTimeout(expire);
    };
  }, [demand, elapsed, onTimeout]);
  // A panel holds its height and says what a region that waits says: still bars after a moment, and no words in the page.
  if (panel) {
    return <LoadingRegion label={demand.binding.declaration.label} lines={3} />;
  }

  // Keep the live announcement outside the busy group: assistive technology may defer messages inside a busy subtree.
  return <><div role="group" aria-label="View content" aria-busy="true" /><span role="status">{slow ? 'Still loading view…' : announced ? 'Loading view…' : ''}</span></>;
}

const subscribeNone = () => () => undefined;

/** What the region says when it has no live view. When the contributor's view failed, the sentence that attributes the failure to it takes the place of the general advice. */
function Unavailable({ authority, binding, surface, why, by, onBack, onRetry, retryReason }: {
  readonly authority: ExtensionAuthority | null; readonly binding: ExtensionBinding | undefined; readonly surface: PlacementOf<'view'> | undefined;
  readonly why: string | undefined; readonly by: string | undefined; readonly onBack: (() => void) | undefined; readonly onRetry: () => void; readonly retryReason: string | undefined;
}) {
  const diagnostics = authority?.diagnostics;
  const key = binding && recordKey(binding);
  const failure = useSyncExternalStore(diagnostics?.subscribe ?? subscribeNone, () => diagnostics && key ? diagnostics.getSnapshot().records.get(key)?.failure?.sentence : undefined);
  // A panel says who did not load and no more: what went wrong is on the Extensions page.
  if (surface === 'resource-panel' || surface === 'connection-panel') {
    return (
      <div className={styles.panelLine} role="status">
        {by} did not load
        <Button size="compact" onClick={onRetry} disabledReason={retryReason}>Retry</Button>
      </div>
    );
  }

  return (
    <Notice title="View unavailable" live="status" actions={<>
      {onBack && <Button size="compact" onClick={onBack}>Back</Button>}
      <Button size="compact" onClick={onRetry} disabledReason={retryReason}>Retry</Button>
    </>}>
      {failure ?? why ?? `Choose another ${surface === 'sidebar' ? 'item in the sidebar' : 'detail tab'} or try again when this view is available.`}
    </Notice>
  );
}

/** What stands in a contributed view's place while the host starts its plugin again after it stopped. */
export function Restarting() {
  return <EmptyState icon="unplug" title="Starting again" hint="The plugin stopped. Omniview is starting it again." />;
}

/** What a view's place knows that the view cannot: whether it holds typed text, and whether it is going for good or only out of sight (`Activity` tells a class of both the same way). */
function createSeat(around: Parameters<typeof countedDrafts>[0]) {
  const drafts = countedDrafts(around);
  let gone = false;
  let end: (() => void) | undefined;
  return {
    drafts,
    isGone: (): boolean => gone,
    /** Told how to end a view that is kept out of sight, and told that none is kept. */
    kept: (next: (() => void) | undefined): void => {
      end = next;
    },
    /** The place is taken away. */
    leave: (): void => {
      gone = true;
      if (end !== undefined) {
        // Nothing may be drawn again from here, and the end of a view tells the window.
        queueMicrotask(end);
      }
    },
  };
}

type Seat = ReturnType<typeof createSeat>;

export function ExtensionView(props: Props) {
  const around = useContext(DraftScope);
  // A place has one scope around it for as long as it lasts.
  const [seat] = useState(() => createSeat(around));
  // Runs before the view's own release at the end of its place, and not when it is only hidden.
  useInsertionEffect(() => () => {
    seat.leave();
  }, [seat]);
  return <DraftScope value={seat.drafts.scope}><MountedView {...props} seat={seat} /></DraftScope>;
}

/**
 * Mounted only for the foreground tab, keyed by its visit, not by admission. Once withdrawn, only a fresh visit or Retry can run. It owns the contributor's view and the demand behind it; a view that throws while it renders is contained by the one
 * boundary for what a placement draws (`PlacementBoundary`), which this reports to the extension diagnostics, so that the failure is told under the contributor's name.
 */
class MountedView extends Component<Props & { readonly seat: Seat }, State> {
  static contextType = ExtensionAuthorityContext;

  declare context: ContextType<typeof ExtensionAuthorityContext>;
  state: State = { mount: null };
  private readonly region = createRef<HTMLElement>();
  private recoverFocus = false;
  private attempted = false;
  private hidden = document.hidden;
  private paused?: ExtensionBinding;
  private updatedView?: ExtensionDemand;
  private parked = false;
  private live?: Visit;
  /** Where each row another plugin lent the view is, by the handle the row was given (`LentReader.rows`). */
  private readonly lentRows = new Map<string, LentRow>();

  componentDidMount(): void {
    document.addEventListener('visibilitychange', this.visibilityChanged);
    if (this.parked) {
      this.parked = false;
      this.props.seat.kept(undefined);
      if (this.live && this.current(this.live.demand)) {
        this.live.authority.resume(this.live.demand);
        return;
      }

      // It was withdrawn while it was out of sight: it starts as a view that is opened.
      this.retire();
      this.attempted = false;
    }

    this.autostart();
  }

  getSnapshotBeforeUpdate(): boolean {
    return this.region.current?.contains(document.activeElement) === true;
  }

  componentDidUpdate(_before: Props, _state: State, hadFocus: boolean): void {
    if ((hadFocus || this.recoverFocus) && !document.hidden && document.activeElement === document.body) {
      this.region.current?.focus({ preventScroll: true });
    }

    this.recoverFocus = false;
    if (this.props.unserved) {
      this.attempted = false;
    }

    if (this.live && !this.current(this.live.demand)) {
      this.withdraw();
    } else if (!this.attempted) {
      // Cold links can arrive before either the authoritative inventory or the owner's layout lease.
      this.autostart();
    }
  }

  componentWillUnmount(): void {
    document.removeEventListener('visibilitychange', this.visibilityChanged);
    const { seat } = this.props;
    // Out of sight and not gone, with text in it: the view stays as it is, and so does what was typed.
    if (this.live !== undefined && !seat.isGone() && seat.drafts.holds()) {
      this.parked = true;
      this.live.authority.park(this.live.demand);
      seat.kept(() => {
        this.retire();
      });

      return;
    }

    this.retire();
    this.attempted = false;
  }

  render(): ReactNode {
    if (document.hidden) {
      return null;
    }

    const { mount } = this.state;
    const live = mount && this.current(mount.visit.demand) ? mount.visit : null;
    const { onBack, binding, placement, surface, reads, why, onReread, page, by, refreshes } = this.props;
    const panel = surface === 'resource-panel' || surface === 'connection-panel';
    const given = panel ? { ...reads, refreshes } : reads;
    const Body = mount?.Body;
    const linked = live ? linkedOfferOf(live.demand.binding.declaration) : undefined;
    const unavailable = (
      <Unavailable authority={this.context} binding={binding} surface={surface} why={why ?? this.props.held} by={by} onBack={onBack} onRetry={onReread ?? this.retry}
        retryReason={onReread === undefined && (!binding || !placement) ? 'This view is not currently available.' : undefined} />
    );
    return (
      <section aria-label={(live ? live.demand.binding : panel ? binding : undefined)?.declaration.label ?? 'Extension view'} ref={this.region} tabIndex={-1}>
        {live && Body ? (
          <LentReaderContext.Provider value={{ contributor: pluginOf(live.demand.binding.offer), page, rows: this.lentRows }}>
            <PlacementBoundary placement={surface ?? 'detail-tab'} plugin={pluginOf(live.demand.binding.offer)} onError={this.failed} fallback={() => {
              // Drawn while the DOM is still the Body's: if focus is inside it, the region takes the focus back once the Body is gone (`componentDidUpdate`).
              this.recoverFocus ||= this.region.current?.contains(document.activeElement) === true;
              return unavailable;
            }}>
              <Suspense key={live.demand.generation} fallback={<Loading visit={live} panel={panel} onTimeout={this.expire} onShown={this.rendered} />}>
                <LiveBody authority={live.authority} demand={live.demand} onCommit={this.committed} body={linked
                  ? <LinkedBody authority={live.authority} demand={live.demand} offer={linked} reads={given} lentRows={this.lentRows} Body={Body} />
                  : <LentLinks rows={this.lentRows} around={isolatedLinks}><Body input={live.demand.input} {...given} /></LentLinks>} />
              </Suspense>
              {/* After the view: what is drawn before it hides this (`.unsaid`). */}
              {panel && <div className={`${styles.panelLine} ${styles.unsaid}`}><MissingValue state="unknown" reason="The panel drew nothing." />Nothing to show</div>}
            </PlacementBoundary>
          </LentReaderContext.Provider>
        ) : live ? <Loading key={live.demand.generation} visit={live} panel={panel} /> : unavailable}
      </section>
    );
  }

  /** The contributor's view threw while it rendered. Its own `message`, as one line, is the one thing read of what it threw: it is recorded, attributed to `<plugin>/<offer>`, and drawn by `Unavailable`. */
  private readonly failed = (error: unknown) => {
    const binding = this.live?.demand.binding;
    this.live?.authority.diagnostics.failed(this.live.demand.binding, 'render', error);
    this.retire();
    this.setState({ mount: null });
    this.told(binding);
  };

  /** Says that the view's own code failed, with what was recorded of it: the place keeps the words for the builds that follow. */
  private told(binding: ExtensionBinding | undefined): void {
    const sentence = binding && this.context?.diagnostics.getSnapshot().records.get(recordKey(binding))?.failure?.sentence;
    this.props.onFailed?.(`${sentence ?? 'Its view failed before.'} Retry runs it with the plugin as it is now.`);
  }

  private readonly visibilityChanged = () => {
    const hidden = document.hidden;
    if (this.hidden === hidden) {
      return;
    }

    this.hidden = hidden;
    if (hidden) {
      this.paused = this.live?.demand.binding;
      if (this.paused) {
        this.attempted = false;
      }

      this.retire();
    } else {
      // Resume only an uninterrupted selection, never an already withdrawn mount or a replacement binding.
      if (this.paused && this.paused !== this.props.binding) {
        this.attempted = true;
      }

      this.paused = undefined;
    }

    this.setState({ mount: null });
  };

  private current(demand: ExtensionDemand): boolean {
    return !document.hidden && (this.props.surface ?? 'detail-tab') === demand.binding.placement &&
      this.props.binding === demand.binding && this.props.placement === demand.placement &&
      this.live?.demand === demand && this.context === this.live.authority && !demand.signal.aborted && this.live.authority.current(demand);
  }

  private retire(): void {
    const live = this.live;
    this.live = undefined;
    this.lentRows.clear();
    if (live) {
      leaving(live.authority, live.demand.binding);
      live.demand.signal.removeEventListener('abort', this.withdraw);
      live.authority.endDemand(live.demand);
    }
  }

  private readonly withdraw = () => {
    // The external-store fence can remove the focused child before the parent's own fallback commit.
    this.recoverFocus ||= this.region.current?.contains(document.activeElement) === true;
    const prior = this.live?.demand;
    this.updatedView = prior?.signal.reason === EXTENSION_INPUT_CHANGED ? prior : undefined;
    this.retire();
    this.attempted = this.updatedView === undefined;
    this.setState({ mount: null });
  };

  private readonly expire = (demand: ExtensionDemand) => {
    if (this.current(demand)) {
      this.live?.authority.diagnostics.failed(demand.binding, 'render', undefined, `It did not finish rendering within ${String(EXTENSION_DEADLINE_MS / 1000)} s.`);
      this.withdraw();
      this.told(demand.binding);
    }
  };

  private readonly retry = () => {
    this.retire();
    this.updatedView = undefined;
    this.attempted = false;
    this.start();
    if (!this.live) {
      this.setState({ mount: null });
    }
  };

  private readonly rendered = (demand: ExtensionDemand) => {
    const visit = this.live;
    if (visit?.demand === demand && visit.bodyAt !== undefined) {
      visit.authority.diagnostics.timed(demand.binding, 'render', performance.now() - visit.bodyAt);
      visit.bodyAt = undefined;
    }
  };

  private readonly committed = (demand: ExtensionDemand) => {
    const visit = this.live;
    if (visit?.demand === demand && !demand.signal.aborted) {
      this.rendered(demand);
      visit.committed = true;
      visit.authority.viewCommitted(demand);
      this.props.onDrawn?.();
    }
  };

  /** A start nobody asked for: of this mount, or of a binding that arrived. */
  private autostart(): void {
    if (this.props.held === undefined) {
      this.start();
    }
  }

  private start(): void {
    const { binding, placement } = this.props;
    const authority = this.context;
    if (this.attempted || document.hidden || !placement || !binding || !authority) {
      return;
    }

    this.attempted = true;
    const surface = this.props.surface ?? 'detail-tab';
    if (binding.placement !== surface || binding.declaration.kind !== 'view') {
      return;
    }

    const demand = authority.beginDemand(placement, binding, this.updatedView);
    this.updatedView = undefined;
    if (!demand) {
      return;
    }

    const visit: Visit = { authority, demand, started: performance.now(), committed: false };
    this.live = visit;
    demand.signal.addEventListener('abort', this.withdraw, { once: true });
    this.setState({ mount: { visit } });
    void loadExtensionBody(authority, demand, surface).then(Body => {
      if (this.current(demand)) {
        visit.bodyAt = performance.now();
        this.setState({ mount: { visit, Body } });
      }
    }, (error: unknown) => {
      if (this.current(demand)) {
        this.withdraw();
        if (!neverRead(error)) {
          this.told(demand.binding);
        }
      }
    });
  }

}
