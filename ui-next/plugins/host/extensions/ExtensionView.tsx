import {
  EmptyState,
  Button,
  LinkProvider,
  LoadingRegion,
  MissingValue,
  Notice,
  PENDING_DELAY_MS,
  SLOW_PENDING_MS,
  usePendingVisible,
  type LinkHandler,
} from '@omniviewdev/kit';
import { PluginContext, type NotificationOptions } from '@omniviewdev/runtime';
import type { PlacementOf, ViewParams } from '@omniviewdev/runtime/internal/extensions-v2';
import type { OfferLinkedV2, ViewGraphV2 } from '@omniviewdev/runtime/ui/extensions/v2';
// The runtime's own context object, by the path the build resolves `@omniviewdev/runtime` to (`vite.config.ts`, `resolve.alias`): the package's entry does not export it, and the hooks of the curated entry read this one.
import { ActivityActionsContext } from '../../../../packages/omniviewdev-runtime/src/activity/context';
import {
  Activity,
  Component,
  createRef,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ContextType,
  type ReactElement,
  type ReactNode,
} from 'react';
import { flushSync } from 'react-dom';
import { PlacementBoundary } from '../../../page';
import { NoticesProvider } from '../../../shell/notices/context';
import { PaletteProvider } from '../../../shell/palette/context';
import { PanelProvider } from '../../../shell/panel/context';
import { SettingsProvider } from '../../../shell/settings/context';
import { TabsProvider } from '../../../shell/tabs/context';
import {
  EXTENSION_INPUT_CHANGED,
  type ExtensionAuthority,
  type ExtensionBinding,
  type ExtensionDemand,
  type ExtensionPlacement,
} from './extensionAuthority';
import {
  ContributorLinksContext,
  ExtensionAuthorityContext,
  type ContributorLinks,
} from './extensionAuthorityContext';
import {
  ExtensionMenuNavigationContext,
  type ExtensionMenuNavigation,
  type OwnPageHow,
  type OwnViews,
} from './extensionMenuNavigation';
import { LentOwnView, type OwnViewCalls } from './ownView';
import { recordKey } from './extensionDiagnostics';
import { linkedOfferOf, pluginOf } from './extensionDeclarations';
import {
  LentReaderContext,
  type LentPage,
  type LentRow,
} from '../../../../packages/omniviewdev-runtime/src/viewdata/lentReader';
import { linkedFor, linkedTargetOf, type LinkedAnswer } from './extensionLinked';
import {
  loadExtensionBody,
  neverRead,
  EXTENSION_DEADLINE_MS,
  type ExtensionBody,
} from './extensionRoleLoader';
import styles from '../detail/DetailOutlets.module.css';
import { DiscardTyped, DraftOffer } from '../../DraftOffer';
import { leaving } from './ViewStays';
import { cameIn } from './Still';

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
  /** Told when what drew the Body ends in this place: what it calls of its own goes with it, before the next one is drawn. */
  readonly onEnded?: (() => void) | undefined;
  /** The view's own code failed here before, in these words: nothing of it runs until a person's Retry, also not a newer build mounted in the same place. */
  readonly held?: string | undefined;
  /** The view's code did not load, did not draw in time, or threw while it drew. */
  readonly onFailed?: ((why: string) => void) | undefined;
  /** The view is away because its connection does not serve what it asks: no one withdrew it, so it starts again when the connection does. */
  readonly unserved?: boolean | undefined;
  /** Whether the view's tab is the one on screen, for a place that stays while another tab is: it is asked as the tab changes, before React has drawn the change. Absent: the place goes with its tab. */
  readonly onScreen?: (() => boolean) | undefined;
  /** What stands in the view's place while what it is drawn under is on its way, which is no time to judge it: what rested is kept beside it, out of sight. */
  readonly pending?: ReactNode;
  /** How often the view's connection was lost. A view that rested across a loss starts anew, as one on screen does. */
  readonly lost?: (() => number) | undefined;
  /** What the tab's address holds of a view of a sidebar (`useViewParams`). */
  readonly params?: ViewParams | undefined;
  /** The view asks for other parameters; `push` for a step that Back leaves. Only a view of a sidebar is given it: no other has parameters. Asked only of the view that stands. */
  readonly onParams?: ((next: unknown, push: boolean) => void) | undefined;
  /** The views of the sidebar that the view stands in, found by its own lease: a view of a sidebar is given it. Absent: they are those of the sidebar of the page the view is on. */
  readonly ownViews?: OwnViews | undefined;
} & (
  | {
      readonly surface: 'sidebar';
      readonly onBack?: (() => void) | undefined;
      readonly by?: never;
      readonly refreshes?: never;
    }
  | {
      readonly surface?: 'detail-tab' | 'resource-tab' | undefined;
      readonly onBack?: never;
      readonly by?: never;
      readonly refreshes?: never;
    }
  /** A panel on a page: `by` is its plugin's name, which what it says of itself names, and `refreshes` the page's count of the person's Refresh, which its view is given. */
  | {
      readonly surface: 'resource-panel' | 'connection-panel';
      readonly onBack?: never;
      readonly by: string;
      readonly refreshes: number;
    }
);
type Visit = {
  readonly authority: ExtensionAuthority;
  readonly demand: ExtensionDemand;
  readonly started: number;
  committed: boolean;
  /** What the view is lent of its own plugin's views: its hooks' calls, and what a press of its links does. */
  readonly calls: OwnViewCalls;
  readonly links: LinkHandler;
  /** When the Body arrived: its render is timed from here to its first commit, which is the commit of the wait that stands for it when it suspends, so a wait for its data is never render time. Unset once timed. */
  bodyAt?: number;
};
type Mount = {
  readonly visit: Visit;
  readonly Body?: ExtensionBody;
  /** What the Body is drawn under: the same from one demand to the next of a view that rested, so that it is the same Body. */ readonly key: number;
};
/** What a view that nobody sees keeps: the Body as it was drawn, out of sight, and what tells whether a new demand is for the same view. */
type Rest = {
  readonly binding: ExtensionBinding;
  readonly page: string | undefined;
  readonly lost: number | undefined;
  readonly input: string;
  readonly key: number;
  /** The code it was drawn with, so that the same view is drawn again in the turn that its new demand is begun. */
  readonly Body: ExtensionBody;
  readonly drawn: ReactNode;
  /** What was scrolled, in the view and around it: an element that is not laid out loses its place. */
  readonly scrolled: ReadonlyArray<readonly [element: Element, left: number, top: number]>;
  readonly focused: HTMLElement | undefined;
};

/** How long a view that nobody touched is kept while nobody sees it. One that was touched, or that has what is around it scrolled, is kept for as long as its place: what was chosen, typed or scrolled would be lost. */
export const REST_MS = 10 * 60_000;

function scrolledIn(region: Element): Rest['scrolled'] {
  const all = [...region.querySelectorAll('*')];
  for (let at: Element | null = region; at; at = at.parentElement) {
    all.push(at);
  }

  return all
    .filter((element) => element.scrollTop !== 0 || element.scrollLeft !== 0)
    .map((element) => [element, element.scrollLeft, element.scrollTop] as const);
}

type State = { readonly mount: Mount | null };

// A view can use kit presentation, not the surrounding page's link handler. Even a copied href has no owner locator.
const isolatedLinks: LinkHandler = {
  hrefOf: () => '#',
  onOpen: () => {
    /* No page navigation from a Body. */
  },
};

const memberOf = (value: unknown, name: string): unknown =>
  typeof value === 'object' && value !== null ? Reflect.get(value, name) : undefined;

/**
 * The links of a view that reads what is linked, as its rows stand: a press on a row it was given opens the resource the row names, as a link to it would. A view names a row by its handle alone, so it opens nothing that the host did
 * not tell it here, and what a press opens is what the handle names when it is pressed: a row that was taken back since it was drawn opens nothing.
 */
function linksOf(
  own: LinkHandler,
  authority: ExtensionAuthority,
  demand: ExtensionDemand,
  offer: OfferLinkedV2,
  answer: LinkedAnswer | undefined,
  resources: ContributorLinks | undefined,
): LinkHandler {
  const contributor = pluginOf(demand.binding.offer);
  return {
    ...own,
    trusts: resources?.trusts,
    linked: (handle) => {
      const drawn = linkedTargetOf(answer, offer, handle);
      if (drawn === undefined) {
        return undefined;
      }

      const href = resources?.hrefOf(drawn);
      // The address of another plugin's resource names its connection, which the contributor is not told: the link has none, and the press opens the page.
      return href === undefined
        ? 'No page shows it.'
        : {
            href: drawn.plugin === contributor ? href : '#',
            open: (activation) => {
              const named = linkedTargetOf(authority.linkedOf(demand), offer, handle);
              if (named !== undefined) {
                resources!.onOpen(named, activation);
              }
            },
          };
    },
  };
}

/** The links of a view to the rows another plugin lent it (`row.target`): a press opens the row where the host holds it. */
function LentLinks({
  rows,
  around,
  children,
}: {
  readonly rows: ReadonlyMap<string, LentRow>;
  readonly around: LinkHandler;
  readonly children: ReactNode;
}) {
  const resources = useContext(ContributorLinksContext);
  const links = useMemo(
    (): LinkHandler => ({
      ...around,
      linked: (handle) => {
        const row = rows.get(handle);
        if (row === undefined) {
          return around.linked?.(handle);
        }

        const href = resources?.hrefOf(row);
        // The address of another plugin's resource names its connection, which the contributor is not told: the link has none, and the press opens the page.
        return href === undefined
          ? 'No page shows it.'
          : {
              href: '#',
              open: (activation) => {
                resources!.onOpen(row, activation);
              },
            };
      },
    }),
    [around, resources, rows],
  );
  return <LinkProvider handler={links}>{children}</LinkProvider>;
}

/** What the page's resource is linked to, as far as this offer reads it: rows by their handles, and no address, lease or owner context. */
function LinkedBody({
  authority,
  demand,
  offer,
  reads,
  lentRows,
  own,
  Body,
}: {
  readonly authority: ExtensionAuthority;
  readonly demand: ExtensionDemand;
  readonly offer: OfferLinkedV2;
  readonly reads: (Partial<ViewGraphV2> & { readonly refreshes?: number }) | undefined;
  readonly lentRows: ReadonlyMap<string, LentRow>;
  readonly own: LinkHandler;
  readonly Body: ExtensionBody;
}) {
  const subscribe = useCallback(
    (notify: () => void) => authority.subscribeLinked(notify),
    [authority],
  );
  const answer = useSyncExternalStore(subscribe, () => authority.linkedOf(demand));
  const linked = useMemo(() => linkedFor(answer, offer), [answer, offer]);
  const resources = useContext(ContributorLinksContext);
  // Another handler when the rows change, so that every link of the view is drawn again, one that the contributor memoised too.
  const links = linksOf(own, authority, demand, offer, answer, resources);
  return (
    <LentLinks rows={lentRows} around={links}>
      <Body input={demand.input} linked={linked} {...reads} />
    </LentLinks>
  );
}

/**
 * The runtime's hooks tell the window's activity centre when a read fails (`useConnections` turns the failure into an empty list and says so there). For a contributor's view that failure is the contributor's: it is counted (`ExtensionAuthority.backendCalls`).
 */
function Attributed({
  authority,
  binding,
  children,
}: {
  readonly authority: ExtensionAuthority;
  readonly binding: ExtensionBinding;
  readonly children: ReactNode;
}) {
  const actions = useContext(ActivityActionsContext);
  const attributed = useMemo(
    () =>
      actions && {
        ...actions,
        notify: async (options: NotificationOptions, plugin?: string) => {
          authority.countFailure(binding);
          return actions.notify(options, plugin);
        },
      },
    [actions, authority, binding],
  );
  return (
    <ActivityActionsContext.Provider value={attributed}>{children}</ActivityActionsContext.Provider>
  );
}

/**
 * Whether the demand of `signal` took the Body away: one that ended because nobody sees the view leaves it where it is, out of sight. A function of the signal, so that what the compiler holds the snapshot by is the signal and not what it said when
 * the closure was made: the Body stays from one demand to the next, and each is read by its own.
 */
const withdrawn = (signal: AbortSignal, rests: () => boolean): boolean =>
  signal.aborted && !rests();

/** React checks this snapshot again before a concurrent render commits. A queued parent update alone cannot fence that commit. */
function LiveBody({
  authority,
  demand,
  rests,
  onCommit,
  onEnd,
  body,
}: {
  readonly authority: ExtensionAuthority;
  readonly demand: ExtensionDemand;
  readonly rests: () => boolean;
  readonly onCommit: (demand: ExtensionDemand) => void;
  readonly onEnd: () => void;
  readonly body: ReactElement;
}) {
  const { signal } = demand;
  const subscribe = useCallback(
    (notify: () => void) => {
      signal.addEventListener('abort', notify, { once: true });
      return () => {
        signal.removeEventListener('abort', notify);
      };
    },
    [signal],
  );
  const isWithdrawn = useSyncExternalStore(subscribe, () => withdrawn(signal, rests));
  useLayoutEffect(() => {
    onCommit(demand);
    return onEnd;
  }, [demand, onCommit, onEnd]);
  useLayoutEffect(() => {
    if (isWithdrawn) {
      onEnd();
    }
  }, [isWithdrawn, onEnd]);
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
                    <LinkProvider handler={isolatedLinks}>
                      <Attributed authority={authority} binding={demand.binding}>
                        {body}
                      </Attributed>
                    </LinkProvider>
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

function Loading({
  visit,
  panel,
  onTimeout,
  onShown,
}: {
  readonly visit: Visit;
  readonly panel: boolean;
  readonly onTimeout?: (token: ExtensionDemand) => void;
  readonly onShown?: (token: ExtensionDemand) => void;
}) {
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

    const expire = setTimeout(
      () => {
        onTimeout(demand);
      },
      Math.max(0, EXTENSION_DEADLINE_MS - elapsed),
    );
    return () => {
      clearTimeout(expire);
    };
  }, [demand, elapsed, onTimeout]);
  // A panel holds its height and says what a region that waits says: still bars after a moment, and no words in the page.
  if (panel) {
    return <LoadingRegion label={demand.binding.declaration.label} lines={3} />;
  }

  // Keep the live announcement outside the busy group: assistive technology may defer messages inside a busy subtree.
  return (
    <>
      <div role="group" aria-label="View content" aria-busy="true" />
      <span role="status">{slow ? 'Still loading view…' : announced ? 'Loading view…' : ''}</span>
    </>
  );
}

const subscribeNone = () => () => undefined;

/** What the region says when it has no live view. When the contributor's view failed, the sentence that attributes the failure to it takes the place of the general advice. */
function Unavailable({
  authority,
  binding,
  surface,
  why,
  by,
  onBack,
  onRetry,
  retryReason,
}: {
  readonly authority: ExtensionAuthority | null;
  readonly binding: ExtensionBinding | undefined;
  readonly surface: PlacementOf<'view'> | undefined;
  readonly why: string | undefined;
  readonly by: string | undefined;
  readonly onBack: (() => void) | undefined;
  readonly onRetry: () => void;
  readonly retryReason: string | undefined;
}) {
  const diagnostics = authority?.diagnostics;
  const key = binding && recordKey(binding);
  const failure = useSyncExternalStore(diagnostics?.subscribe ?? subscribeNone, () =>
    diagnostics && key ? diagnostics.getSnapshot().records.get(key)?.failure?.sentence : undefined,
  );
  // A panel says who did not load and no more: what went wrong is on the Extensions page.
  if (surface === 'resource-panel' || surface === 'connection-panel') {
    return (
      <div className={styles.panelLine} role="status" data-unavailable="">
        {by} did not load
        <Button size="compact" onClick={onRetry} disabledReason={retryReason}>
          Retry
        </Button>
        {binding && <DiscardTyped plugin={pluginOf(binding.offer)} offer={binding.offer} />}
      </div>
    );
  }

  return (
    <Notice
      data-unavailable=""
      title="View unavailable"
      live="status"
      actions={
        <>
          {onBack && (
            <Button size="compact" onClick={onBack}>
              Back
            </Button>
          )}
          <Button size="compact" onClick={onRetry} disabledReason={retryReason}>
            Retry
          </Button>
          {binding && <DiscardTyped plugin={pluginOf(binding.offer)} offer={binding.offer} />}
        </>
      }
    >
      {failure ??
        why ??
        `Choose another ${surface === 'sidebar' ? 'item in the sidebar' : 'detail tab'} or try again when this view is available.`}
    </Notice>
  );
}

/** What stands in a contributed view's place while the host starts its plugin again after it stopped. */
export function Restarting() {
  return (
    <EmptyState
      icon="unplug"
      title="Starting again"
      hint="The plugin stopped. Omniview is starting it again."
    />
  );
}

/**
 * Mounted only for the foreground tab, keyed by its visit, not by admission. Once withdrawn, only a fresh visit or Retry can run. It owns the contributor's view and the demand behind it; a view that throws while it renders is contained by the one
 * boundary for what a placement draws (`PlacementBoundary`), which this reports to the extension diagnostics, so that the failure is told under the contributor's name.
 */
export function ExtensionView(props: Props): ReactElement {
  // Read here, outside the view: what is under it has none.
  const navigation = useContext(ExtensionMenuNavigationContext);
  return <ExtensionViewRegion {...props} navigation={navigation} />;
}

class ExtensionViewRegion extends Component<
  Props & { readonly navigation: ExtensionMenuNavigation | null },
  State
> {
  static contextType = ExtensionAuthorityContext;

  declare context: ContextType<typeof ExtensionAuthorityContext>;
  state: State = { mount: null };
  private readonly region = createRef<HTMLElement>();
  private recoverFocus = false;
  private attempted = false;
  private hidden = document.hidden;
  private paused?: ExtensionBinding;
  /** The Body as the last draw made it. */
  private drawn?: ReactNode;
  private kept?: Rest;
  /** A person did something in the view since its Body was made. */
  private touched = false;
  private expiry?: ReturnType<typeof setTimeout>;
  /** Where the keyboard last was in the view. */
  private lastFocused?: HTMLElement;
  private updatedView?: ExtensionDemand;
  private live?: Visit;
  /** Where each row another plugin lent the view is, by the handle the row was given (`LentReader.rows`). */
  private readonly lentRows = new Map<string, LentRow>();

  componentDidMount(): void {
    document.addEventListener('visibilitychange', this.visibilityChanged);
    this.hidden = document.hidden;
    // A tab that comes back: a view that is another's now starts from the beginning.
    if (this.kept && this.props.pending === undefined && this.kept.binding !== this.props.binding) {
      this.forget();
    }

    this.autostart();
  }

  getSnapshotBeforeUpdate(before: Props): boolean {
    const hadFocus = this.region.current?.contains(document.activeElement) === true;
    // With nothing at rest, a view on its way starts from the beginning once it is there, as one that was taken away. Before React takes the Body, so that what fails as it goes is its contributor's.
    if (this.props.pending !== undefined && !this.kept) {
      this.retire();
      this.attempted = false;
      this.updatedView = undefined;
    } else if (
      before.pending !== undefined &&
      this.props.pending === undefined &&
      this.kept &&
      this.kept.binding !== this.props.binding
    ) {
      // What was on its way is another than what rested: it starts from the beginning.
      this.forget();
      this.attempted = false;
      this.paused = undefined;
    }

    return hadFocus;
  }

  componentDidUpdate(_before: Props, _state: State, hadFocus: boolean): void {
    this.resumed();
    if (
      (hadFocus || this.recoverFocus) &&
      !document.hidden &&
      document.activeElement === document.body
    ) {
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
    // A tab that goes behind another releases the effects of its page as this does, and the page stays: what was drawn is kept for it. A view that is taken away while somebody sees its place keeps nothing.
    if (this.unseen()) {
      this.rest();
    } else {
      this.retire();
      this.forget();
    }

    this.attempted = false;
    const region = this.region.current;
    queueMicrotask(() => {
      if (!region?.isConnected) {
        this.forget();
      }
    });
  }

  render(): ReactNode {
    const { mount } = this.state;
    const live = mount && this.current(mount.visit.demand) ? mount.visit : null;
    const { onBack, binding, placement, surface, why, onReread, by, pending } = this.props;
    const panel = surface === 'resource-panel' || surface === 'connection-panel';
    const kept = pending !== undefined || this.kept?.binding === binding ? this.kept : undefined;
    const fresh =
      pending === undefined && live && mount?.Body
        ? this.draw(live, mount.Body, mount.key)
        : undefined;
    this.drawn = fresh ?? this.drawn;
    if (document.hidden && !kept) {
      return null;
    }

    const drawn = fresh ?? kept?.drawn;
    if (pending !== undefined && !drawn) {
      return pending;
    }

    // What is kept stands alone while nobody sees it, and until the lease it is seen under again is the authority's.
    const waits =
      kept !== undefined &&
      (this.unseen() || (placement !== undefined && this.context?.placed(placement) === false));
    return (
      <section
        aria-label={
          (live?.demand.binding ?? kept?.binding ?? (panel ? binding : undefined))?.declaration
            .label ?? 'Extension view'
        }
        ref={this.region}
        tabIndex={-1}
        // Not a scroll: code makes those too, and what makes a person's is heard.
        onPointerDownCapture={this.touch}
        onKeyDownCapture={this.touch}
        onClickCapture={this.touch}
        onInputCapture={this.touch}
        onWheelCapture={this.touch}
        onFocusCapture={this.focused}
      >
        {/* Out of sight its effects are released, so its subscriptions and the timers of its effects stop, and its state and its elements stay. */}
        {drawn ? <Activity mode={fresh ? 'visible' : 'hidden'}>{drawn}</Activity> : null}
        {fresh ? null : pending !== undefined ? (
          pending
        ) : waits ? null : live ? (
          <Loading key={live.demand.generation} visit={live} panel={panel} />
        ) : (
          <Unavailable
            authority={this.context}
            binding={binding}
            surface={surface}
            why={why ?? this.props.held}
            by={by}
            onBack={onBack}
            onRetry={onReread ?? this.retry}
            retryReason={
              onReread === undefined && (!binding || !placement)
                ? 'This view is not currently available.'
                : undefined
            }
          />
        )}
      </section>
    );
  }

  private draw(live: Visit, Body: ExtensionBody, key: number): ReactElement {
    const { surface, reads, page, refreshes } = this.props;
    const panel = surface === 'resource-panel' || surface === 'connection-panel';
    const given = panel ? { ...reads, refreshes } : reads;
    const linked = linkedOfferOf(live.demand.binding.declaration);
    return (
      <DraftOffer offer={live.demand.binding.offer}>
        <LentReaderContext.Provider
          value={{ contributor: pluginOf(live.demand.binding.offer), page, rows: this.lentRows }}
        >
          <PlacementBoundary
            placement={surface ?? 'detail-tab'}
            plugin={pluginOf(live.demand.binding.offer)}
            onError={this.failed}
            fallback={() => {
              // Drawn while the DOM is still the Body's: if focus is inside it, the region takes the focus back once the Body is gone (`componentDidUpdate`).
              this.recoverFocus ||= this.region.current?.contains(document.activeElement) === true;
              return (
                <Unavailable
                  authority={this.context}
                  binding={this.props.binding}
                  surface={surface}
                  why={this.props.why ?? this.props.held}
                  by={this.props.by}
                  onBack={this.props.onBack}
                  onRetry={this.props.onReread ?? this.retry}
                  retryReason={
                    this.props.onReread === undefined &&
                    (!this.props.binding || !this.props.placement)
                      ? 'This view is not currently available.'
                      : undefined
                  }
                />
              );
            }}
          >
            <Suspense
              key={key}
              fallback={
                <Loading
                  visit={live}
                  panel={panel}
                  onTimeout={this.expire}
                  onShown={this.rendered}
                />
              }
            >
              <LiveBody
                authority={live.authority}
                demand={live.demand}
                rests={this.rests}
                onCommit={this.committed}
                onEnd={this.ended}
                body={
                  <LentOwnView calls={live.calls} params={this.props.params}>
                    {linked ? (
                      <LinkedBody
                        authority={live.authority}
                        demand={live.demand}
                        offer={linked}
                        reads={given}
                        lentRows={this.lentRows}
                        own={live.links}
                        Body={Body}
                      />
                    ) : (
                      <LentLinks rows={this.lentRows} around={live.links}>
                        <Body input={live.demand.input} {...given} />
                      </LentLinks>
                    )}
                  </LentOwnView>
                }
              />
            </Suspense>
            {/* After the view: what is drawn before it hides this (`.unsaid`). */}
            {panel && (
              <div className={`${styles.panelLine} ${styles.unsaid}`}>
                <MissingValue state="unknown" reason="The panel drew nothing." />
                Nothing to show
              </div>
            )}
          </PlacementBoundary>
        </LentReaderContext.Provider>
      </DraftOffer>
    );
  }

  /** The contributor's view threw while it rendered. Its own `message`, as one line, is the one thing read of what it threw: it is recorded, attributed to `<plugin>/<offer>`, and drawn by `Unavailable`. */
  private readonly failed = (error: unknown) => {
    // A view that rests fails as its effects are released.
    const binding = this.live?.demand.binding ?? this.kept?.binding;
    if (binding) {
      this.context?.diagnostics.failed(binding, 'render', error);
    }

    this.retire();
    this.forget();
    this.setState({ mount: null });
    this.told(binding);
  };

  /** Says that the view's own code failed, with what was recorded of it: the place keeps the words for the builds that follow. */
  private told(binding: ExtensionBinding | undefined): void {
    const sentence =
      binding &&
      this.context?.diagnostics.getSnapshot().records.get(recordKey(binding))?.failure?.sentence;
    this.props.onFailed?.(
      `${sentence ?? 'Its view failed before.'} Retry runs it with the plugin as it is now.`,
    );
  }

  private readonly visibilityChanged = () => {
    const hidden = document.hidden;
    if (this.hidden === hidden) {
      return;
    }

    this.hidden = hidden;
    if (hidden) {
      this.paused = this.live?.demand.binding ?? this.kept?.binding;
      this.rest();
    } else {
      // Resume only an uninterrupted selection, never an already withdrawn mount or a replacement binding.
      if (this.paused && this.props.pending === undefined && this.paused !== this.props.binding) {
        this.attempted = true;
        this.forget();
      }

      this.paused = undefined;
      // Drawn within the event: the first frame of the window that is seen again has what rested, not the space of it.
      if (this.kept) {
        flushSync(() => {
          this.setState({ mount: null });
        });
        return;
      }
    }

    this.setState({ mount: null });
  };

  private current(demand: ExtensionDemand): boolean {
    return (
      !document.hidden &&
      (this.props.surface ?? 'detail-tab') === demand.binding.placement &&
      this.props.binding === demand.binding &&
      this.props.placement === demand.placement &&
      this.live?.demand === demand &&
      this.context === this.live.authority &&
      !demand.signal.aborted &&
      this.live.authority.current(demand)
    );
  }

  private readonly unseen = (): boolean => document.hidden || this.props.onScreen?.() === false;

  private readonly rests = (): boolean => this.kept !== undefined || this.unseen();

  private readonly touch = () => {
    this.touched = true;
  };

  private readonly focused = (event: { readonly target: EventTarget }) => {
    this.lastFocused = event.target as HTMLElement;
  };

  /** Nobody sees the view: its demand ends and what it drew is kept. A view that drew nothing yet has nothing to keep. */
  private rest(): void {
    const live = this.live;
    if (!live) {
      return;
    }

    const region = this.region.current;
    const { mount } = this.state;
    if (region && mount?.visit === live && mount.Body) {
      // A press on another tab takes the focus before the tab changes: a view whose tab goes behind gives back where the keyboard last was in it.
      const active = document.activeElement;
      const held =
        active instanceof HTMLElement && region.contains(active)
          ? active
          : this.props.onScreen?.() === false
            ? this.lastFocused
            : undefined;
      const scrolled = scrolledIn(region);
      this.touched ||= scrolled.some(([element]) => element !== region && element.contains(region));
      this.kept = {
        binding: live.demand.binding,
        page: this.props.page,
        lost: this.props.lost?.(),
        input: JSON.stringify(live.demand.input),
        key: mount.key,
        Body: mount.Body,
        drawn: this.drawn,
        scrolled,
        focused: held !== undefined && region.contains(held) ? held : undefined,
      };
    }

    if (this.kept) {
      clearTimeout(this.expiry);
      // Held weakly: a tab that is closed while it rests is not told, and nothing else holds its view.
      const view = new WeakRef(this);
      this.expiry = setTimeout(() => view.deref()?.expireRest(), REST_MS);
    }

    this.attempted = false;
    this.retire();
  }

  /** The Body that rested is drawn under a demand again: it is where it was. */
  private resumed(): void {
    const { kept, live } = this;
    const { mount } = this.state;
    if (!kept || !live || mount?.visit !== live || !mount.Body || !this.current(live.demand)) {
      return;
    }

    this.kept = undefined;
    clearTimeout(this.expiry);
    for (const [element, left, top] of kept.scrolled) {
      element.scrollLeft = left;
      element.scrollTop = top;
    }

    // Nothing has the keyboard, or only what stands around the view, which a page takes as its tab comes (`usePageEntry`). What a person chose elsewhere keeps it.
    const active = document.activeElement;
    const region = this.region.current;
    // A browser starts a view's entry animations anew when its box is laid out again.
    if (region) {
      cameIn(region);
    }

    if (!active || active === document.body || (region && active.contains(region))) {
      kept.focused?.focus({ preventScroll: true });
    }
  }

  private forget(): void {
    clearTimeout(this.expiry);
    this.kept = undefined;
    this.drawn = undefined;
    this.touched = false;
    this.lastFocused = undefined;
    this.lentRows.clear();
  }

  private readonly expireRest = () => {
    if (this.kept && !this.live && !this.touched) {
      this.forget();
      this.setState({ mount: null });
    }
  };

  private retire(): void {
    const live = this.live;
    this.live = undefined;
    if (live) {
      leaving(live.authority, live.demand.binding);
      live.demand.signal.removeEventListener('abort', this.withdraw);
      live.authority.endDemand(live.demand);
    }
  }

  private readonly withdraw = () => {
    // A place that ends its lease because its tab went behind another withdraws nothing from anyone.
    if (this.unseen()) {
      this.rest();
      this.setState({ mount: null });
      return;
    }

    // The external-store fence can remove the focused child before the parent's own fallback commit.
    this.recoverFocus ||= this.region.current?.contains(document.activeElement) === true;
    const prior = this.live?.demand;
    this.updatedView = prior?.signal.reason === EXTENSION_INPUT_CHANGED ? prior : undefined;
    this.retire();
    this.forget();
    this.attempted = this.updatedView === undefined;
    this.setState({ mount: null });
  };

  private readonly expire = (demand: ExtensionDemand) => {
    if (this.current(demand)) {
      this.live?.authority.diagnostics.failed(
        demand.binding,
        'render',
        undefined,
        `It did not finish rendering within ${String(EXTENSION_DEADLINE_MS / 1000)} s.`,
      );
      this.withdraw();
      this.told(demand.binding);
    }
  };

  private readonly retry = () => {
    this.retire();
    this.forget();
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

  private readonly ended = () => {
    this.props.onEnded?.();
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

  /** What the visit of `demand` is lent of its plugin's own views. A call that comes once the visit no longer stands (the view is behind, withdrawn or gone, or a promise ended late) changes nothing. */
  private lend(demand: ExtensionDemand): Pick<Visit, 'calls' | 'links'> {
    const standing = () => this.current(demand);
    const open = (target: unknown, how: OwnPageHow) => {
      const { navigation, ownViews, page } = this.props;
      if (standing() && navigation) {
        const at = page === undefined ? undefined : (JSON.parse(page) as LentPage);
        navigation.openOwnPage(
          pluginOf(demand.binding.offer),
          ownViews ?? (at && navigation.viewsAt(at.plugin, at.connection)),
          target,
          how,
          standing,
        );
      }
    };

    return {
      calls: {
        setParams: (next, options) => {
          if (standing()) {
            this.props.onParams?.(next, memberOf(options, 'history') === 'push');
          }
        },
        openPage: (target, options) => {
          open(target, { newTab: memberOf(options, 'newTab') === true });
        },
      },
      links: {
        ...isolatedLinks,
        onOpen: (target, activation) => {
          open(target, { event: activation });
        },
      },
    };
  }

  /** A start nobody asked for: of this mount, or of a binding that arrived. */
  private autostart(): void {
    if (this.props.held === undefined) {
      this.start();
    }
  }

  private start(): void {
    const { binding, placement } = this.props;
    const authority = this.context;
    // A tab that comes back draws with the lease it had before its place takes the next one.
    if (
      this.attempted ||
      this.unseen() ||
      !placement ||
      !binding ||
      !authority ||
      !authority.placed(placement)
    ) {
      return;
    }

    this.attempted = true;
    const surface = this.props.surface ?? 'detail-tab';
    if (binding.placement !== surface || binding.declaration.kind !== 'view') {
      return;
    }

    const demand = authority.beginDemand(placement, binding, this.updatedView);
    this.updatedView = undefined;
    // What rested stays only for the view that it was: the same offer, of the same page, told the same.
    if (
      this.kept &&
      (!demand ||
        this.kept.binding !== binding ||
        this.kept.page !== this.props.page ||
        this.kept.lost !== this.props.lost?.() ||
        this.kept.input !== JSON.stringify(demand.input))
    ) {
      this.forget();
      this.setState({ mount: null });
    }

    if (!demand) {
      return;
    }

    const visit: Visit = {
      authority,
      demand,
      started: performance.now(),
      committed: false,
      ...this.lend(demand),
    };
    this.live = visit;
    demand.signal.addEventListener('abort', this.withdraw, { once: true });
    // What rested is the same view: its code is here, and it is drawn under the new demand at once.
    if (this.kept) {
      this.setState({ mount: { visit, Body: this.kept.Body, key: this.kept.key } });
      return;
    }

    const key = demand.generation;
    this.setState({ mount: { visit, key } });
    void loadExtensionBody(authority, demand, surface).then(
      (Body) => {
        if (this.current(demand)) {
          visit.bodyAt = performance.now();
          this.setState({ mount: { visit, Body, key } });
        }
      },
      (error: unknown) => {
        if (this.current(demand)) {
          this.withdraw();
          if (!neverRead(error)) {
            this.told(demand.binding);
          }
        }
      },
    );
  }
}
