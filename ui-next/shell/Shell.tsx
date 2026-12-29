import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { Cards } from './Cards';
import type { ActivityBinding } from './ActivityIndicator';
import type { ChromeBindings } from './chrome/types';
import { platformOf } from './core/chords';
import type { ModifierEvent, TabId, TabsStore } from './core/tabs';
import type { MenuItem } from '@omniviewdev/kit';
import { createTreeMemory } from '@omniviewdev/kit/tree';
import { areaTabs } from './frame/areaTabs';
import { FrameTop } from './frame/FrameTop';
import { createScopeSeat, LinedPages } from './frame/PageScope';
import type { PlacesSource } from './frame/types';
import { InspectorSlot } from './Inspector';
import { DEFAULT_TAB_LABELS, TabLabelsContext, type TabLabels } from './labels';
import { NEW_FRAME } from './newFrame';
import { NoticesProvider } from './notices/context';
import type { NoticesBindings } from './notices/host';
import { Toasts } from './notices/Toasts';
import { PaletteProvider } from './palette/context';
import type { PaletteBindings } from './palette/host';
import { Palette } from './palette/Palette';
import { Panel } from './panel/Panel';
import { PanelProvider } from './panel/context';
import type { PanelBindings } from './panel/host';
import { TERMINAL_TOOL_ID } from './panel/terminal/tool';
import { usePanelChords } from './panel/usePanelChords';
import { Rail } from './Rail';
import type { ShellRegistration } from './registration';
import { ScopeLane } from './ScopeLane';
import { SettingsProvider } from './settings/context';
import type { SettingsControl } from './settings/host';
import { Settings } from './settings/Settings';
import styles from './Shell.module.css';
import { Sidebar } from './Sidebar';
import { StatusBar } from './StatusBar';
import { TabsProvider } from './tabs/context';
import { HistoryGestures } from './tabs/HistoryGestures';
import { usePageHold } from './tabs/hold';
import { PageHost, type PageTab } from './tabs/PageHost';
import { useTabChords } from './tabs/useTabChords';
import { TopRow } from './TopRow';
import type { TreeIntent } from './Tree';
import { useInspectorRoom } from './useInspectorRoom';
import { useRegionKeys } from './useRegionKeys';

const NO_ITEMS = (): readonly MenuItem[] => [];

export type ShellProps = {
  /** What the tab on screen's plugin says about its frame: the regions around the page. Plain data, but for the right region's content and `onClose`; the shell reads it and knows nothing of the plugin behind it. */
  readonly registration: ShellRegistration;
  /** The tab model: the strip, the status bar's path and the page host read it. The shell never writes to a tab but at a user's request (select, close, back, forward). */
  readonly tabs: TabsStore;
  /** Draws the page of one tab. Called for every tab the model keeps mounted, so a hidden page keeps its state. */
  readonly renderPage: (tab: PageTab) => ReactNode;
  /** What stands around the pages of the tabs (`PageHost`). */
  readonly around?: ((pages: ReactNode) => ReactNode) | undefined;
  /** What a tab's page is drawn from scratch for (`PageHost`): by default its place, so a new route is a new page. A page that keeps part of its route in its own state gives a key without that part, and is given the new location instead of being drawn again. */
  readonly pageKey?: ((tab: PageTab) => string) | undefined;
  /** What the island shows while no tab is on screen: the plugins are loading, or none is installed. */
  readonly empty: ReactNode;
  /**
   * An entry of the sidebar's tree was chosen (a click, Enter or Space on an entry, not a group): its id, the click when it was one, and the pane its tree is in when that is not the main one: the id of an entry is unique in its own tree. The registration stays plain data and the shell
   * does not navigate: the host opens a tab through the model, and the page it shows registers with that entry as `current`, and only then is it selected.
   */
  readonly onChoose?:
    | ((id: string, event: ModifierEvent | undefined, pane?: string) => void)
    | undefined;
  /**
   * The groups of the sidebar's tree that are open on screen, and the rail entry whose tree it is (the owner): told when the tree mounts, each time the user opens or closes a group, and as none when the tree goes away.
   * The host tells the plugin's sidebar hook, which asks for the counts of the entries that are on screen. Absent: nobody listens.
   */
  readonly onSidebarOpen?:
    | ((owner: string | undefined, open: readonly string[], pane?: string) => void)
    | undefined;
  /**
   * An entry of the sidebar's tree may be chosen soon: the pointer rests on it or the focus is on it (`on`), or it no longer does (`off`), with its id, which of the two it was (the host waits longer for a focus) and the pane of its tree when that is not the main one. Told before the choice so that the host can get the page ready; the shell keeps no
   * timer for it, and the host does the timing. The tree says `off` for what is still on when it goes away, for neither a leave nor a blur comes. Absent: nobody listens.
   */
  readonly onSidebarIntent?: TreeIntent | undefined;
  /**
   * An entry of the rail was chosen: its id. As with the tree, the shell does not switch anything itself: the host shows a page of that entry and registers it as `current`, and only then
   * is it selected. Choosing one closes no tab: tabs of several places stay open together.
   */
  readonly onSelectRail?: ((id: string) => void) | undefined;
  /** An entry of the rail's bottom group was chosen: its id among the group's (`ShellRail.footer`). The host opens what it stands for and registers the entry as `current` when it is on screen. */
  readonly onSelectRailFooter?: ((id: string) => void) | undefined;
  /**
   * An entry of the rail was dropped before another (`before`: the id of the entry it now stands before, none when it is last), by the pointer or by Alt and the arrows. The shell reorders nothing: the host keeps the order and registers the rail in it. Absent: the entries cannot be moved.
   */
  readonly onMoveRail?: ((id: string, before: string | undefined) => void) | undefined;
  /** An entry of the rail was taken off it, or put back (`hidden`): the host keeps it and registers the entry with `hidden`. Absent: no entry can be taken off the rail, and the overflow menu only lists the entries that do not fit. */
  readonly onHideRail?: ((id: string, hidden: boolean) => void) | undefined;
  /** What the strip's new-tab control does. Absent: the strip draws none. */
  readonly onNewTab?: ((after?: TabId) => void) | undefined;
  /**
   * The bottom panel: its model, and what draws the tools' bodies and the sessions' cards, which are the owners' and not the shell's (`panel/host.ts`). Absent: the window has no panel, no
   * splitter and no toggle, and the grid's panel row is 0 px.
   */
  readonly panel?: PanelBindings | undefined;
  /**
   * The command palette: its model, its live region, and what it opens with (`palette/host.ts`). Absent: the top row has no Search control, no chord opens anything, and there is no surface.
   */
  readonly palette?: PaletteBindings | undefined;
  /**
   * The toast layer (`notices/host.ts`): the model's store and the window's live regions. The layer is the last region of the window, after the status bar, and draws at the bottom right above it. Absent: the window has no
   * toasts, and nothing is mounted for them.
   */
  readonly notices?: NoticesBindings | undefined;
  /**
   * Settings (`settings/host.ts`): whether the sheet is open, the page it was last on and the loading of its code, which is a lazy chunk. With one, the top row has a gear, Command comma (Control comma elsewhere) opens the sheet from anywhere, and the
   * sheet is a modal over the window. Absent: no gear, no chord, nothing mounted.
   */
  readonly settings?: SettingsControl | undefined;
  /**
   * What the host says of the items its bars draw (`chrome/types.ts`): the items plugins offer and the host adds, as the bar's own stores, with what a person can do with them (hide one, arrange the bar), and the component that draws them, for the status bar and for the top row.
   * The host reads that code after the window's first paint and only for a window whose bars have something to arrange, so the shell carries none of it: it seats what it is given and knows nothing of what the items are or where they come from. Absent, and while the host has
   * nothing to give: the bars are as they were, with no item, no gap and no menu of their own.
   */
  readonly chrome?: ChromeBindings | undefined;
  /** The operations of the host's activity service, for the status bar. Absent: it shows this window's own work alone. */
  readonly activity?: ActivityBinding | undefined;
  /**
   * How much of a tab's name its tab draws, for the strip of pages and the strip of sessions: the window's setting (Settings, Appearance, Tab labels), which the host reads and the shell never does. `full`, the default, is the title; `short` the
   * name of the resource the tab is about; `icon` the glyph alone. The accessible name and the card of a tab say the whole name in every case.
   */
  readonly tabLabels?: TabLabels | undefined;
  /** The places of the window, for its new frame (`newFrame.ts`): with them the window has the row of places over the tabs of the one on screen, and no rail. Without that frame they are not read. */
  readonly places?: PlacesSource | undefined;
  /** The ways of the rail, in that frame. */
  readonly homeMenu?: (() => readonly MenuItem[]) | undefined;
};

// A page settling changes only the island. Keep the release update below the
// surrounding navigation, providers and window controls.
function PageIsland({
  registration,
  tabs,
  renderPage,
  around,
  pageKey,
  empty,
  prefix,
  panelId,
}: Pick<ShellProps, 'registration' | 'tabs' | 'renderPage' | 'around' | 'pageKey' | 'empty'> & {
  readonly prefix: string;
  readonly panelId: string;
}) {
  const { plugin, layout = 'document' } = registration;
  const hold = usePageHold(tabs, layout, pageKey);
  const shown = hold.held?.layout ?? layout;
  return (
    <main
      className={styles.island}
      data-shell-region="island"
      data-split={shown === 'split' ? '' : undefined}
      data-shell-focus=""
      tabIndex={-1}
      aria-label={`${plugin.name} workspace`}
    >
      <PageHost
        renderPage={renderPage}
        around={around}
        pageKey={pageKey}
        empty={empty}
        layout={layout}
        hold={hold}
        prefix={prefix}
        panelId={panelId}
      />
    </main>
  );
}

/**
 * The window header owns navigation, tabs, scope and window actions. The plugin frame holds the rail, sidebar and page island; the page host fills the island in either layout.
 * F6 and Escape move between named regions. A loading plugin reserves its navigation, never a scope slot. See README.md for the frame contract.
 */
export function Shell({
  registration,
  tabs,
  renderPage,
  around,
  pageKey,
  empty,
  onChoose,
  onSidebarOpen,
  onSidebarIntent,
  onSelectRail,
  onSelectRailFooter,
  onMoveRail,
  onHideRail,
  onNewTab,
  panel,
  palette,
  notices,
  settings,
  chrome,
  activity,
  tabLabels = DEFAULT_TAB_LABELS,
  places,
  homeMenu = NO_ITEMS,
}: ShellProps) {
  const { plugin, rail, sidebar, scope, pending = false, held = false, inspector } = registration;
  const ids = useId();
  const prefix = `${ids}-tab`;
  const panelId = `${ids}-panel`;
  const root = useRef<HTMLDivElement>(null);
  const [platform] = useState(() => platformOf(navigator));
  // HTML preload fetches the bytes but leaves the face inactive until the
  // first identifier uses it. Activate it with the shell, not on navigation.
  useEffect(() => {
    const fonts = document.fonts as FontFaceSet | undefined;
    void fonts?.load('400 1em "Int UI Mono"').catch(() => {
      // The code font stack supplies the fallback. Never block the page on it.
    });
  }, []);
  // A window the system has taken the focus from calms its selection (the kit's tree and nav list read the mark). `hasFocus` answers,
  // so that the focus going into a frame of this window is not a loss.
  useEffect(() => {
    const sync = () => {
      root.current?.toggleAttribute('data-window-inactive', !document.hasFocus());
    };

    sync();
    window.addEventListener('blur', sync);
    window.addEventListener('focus', sync);
    return () => {
      window.removeEventListener('blur', sync);
      window.removeEventListener('focus', sync);
    };
  }, []);
  // What the window remembers of its sidebars' trees, for as long as it lives: the sidebar itself goes away while its plugin is not running, and its groups are what the user left open (S3).
  const [treeMemory] = useState(createTreeMemory);
  // The right region needs the window to be wide enough; when it is not, the owner is asked to close it (useInspectorRoom). Escape from inside it is that owner's close (useRegionKeys).
  const room = useInspectorRoom(inspector);
  const drawn = room ? inspector : undefined;
  useRegionKeys(root, drawn?.onClose);
  usePanelChords(panel?.store, panel?.newSessionOf(TERMINAL_TOOL_ID)?.start);
  const placed = NEW_FRAME ? places : undefined;
  // The tabs that are drawn, which the keys count.
  const row = useMemo(
    () => (NEW_FRAME && placed ? areaTabs(tabs, placed.of, placed.here) : tabs),
    [placed, tabs],
  );
  const [scopeSeat] = useState(createScopeSeat);
  useTabChords(row, panel?.store, onNewTab);

  const hasRail =
    placed === undefined && ((rail !== undefined && rail.entries.length > 0) || pending || held);
  const hasSidebar = sidebar !== undefined || pending;
  const scopeLabel = `${plugin.name} scope`;
  const pages = (
    <PageIsland
      registration={registration}
      tabs={tabs}
      renderPage={renderPage}
      around={around}
      pageKey={pageKey}
      empty={empty}
      prefix={prefix}
      panelId={panelId}
    />
  );
  const content = (
    <TabsProvider store={tabs}>
      <div ref={root} className={styles.window} data-shell-part="window">
        {NEW_FRAME && placed ? (
          <FrameTop
            places={placed}
            homeMenu={homeMenu}
            row={row}
            prefix={prefix}
            panelId={panelId}
            onNewTab={onNewTab}
            scope={scope}
            scopeLabel={scopeLabel}
            scopeSeat={scopeSeat}
            chrome={chrome?.topBar}
          />
        ) : (
          <TopRow
            prefix={prefix}
            panelId={panelId}
            onNewTab={onNewTab}
            scope={<ScopeLane label={scopeLabel} faces={scope} />}
            chrome={chrome?.topBar}
          />
        )}
        <div
          className={styles.frame}
          data-shell-part="frame"
          data-rail={hasRail ? '' : undefined}
          data-sidebar={hasSidebar ? '' : undefined}
          data-inspector={drawn === undefined ? undefined : ''}
        >
          {hasRail ? (
            <Rail
              rail={rail}
              onSelect={onSelectRail}
              onSelectFooter={onSelectRailFooter}
              onMove={onMoveRail}
              onHide={onHideRail}
            />
          ) : null}
          {hasSidebar ? (
            <Sidebar
              sidebar={sidebar}
              owner={rail?.current}
              onChoose={onChoose}
              onOpen={onSidebarOpen}
              memory={treeMemory}
              onIntent={onSidebarIntent}
              platform={platform}
            />
          ) : null}
          {NEW_FRAME && placed ? (
            <LinedPages places={placed} seat={scopeSeat} label={scopeLabel} scope={scope}>
              {pages}
            </LinedPages>
          ) : (
            pages
          )}
          <InspectorSlot tabs={tabs} pageKey={pageKey} inspector={inspector} room={room} />
        </div>
        {panel === undefined ? null : <Panel platform={platform} />}
        <StatusBar platform={platform} chrome={chrome?.statusBar} activity={activity} />
        <HistoryGestures />
        {notices === undefined ? null : <Toasts />}
        {/* Settings before the palette: both listen on the window in the capture phase, and Settings' listener must be the first, so that a palette chord pressed over the open sheet is taken before the palette sees it. */}
        {settings === undefined ? null : <Settings />}
        {palette === undefined ? null : <Palette />}
      </div>
    </TabsProvider>
  );
  const framed = (
    <PanelProvider panel={panel ?? null}>
      <TabLabelsContext value={tabLabels}>
        <Cards tabs={tabs}>{content}</Cards>
      </TabLabelsContext>
    </PanelProvider>
  );
  const noticed =
    notices === undefined ? framed : <NoticesProvider notices={notices}>{framed}</NoticesProvider>;
  const settled =
    settings === undefined ? (
      noticed
    ) : (
      <SettingsProvider settings={settings}>{noticed}</SettingsProvider>
    );
  return palette === undefined ? (
    settled
  ) : (
    <PaletteProvider palette={palette}>{settled}</PaletteProvider>
  );
}
