import type { HostConnections } from '../../../shell/connections/contracts';
import type { PluginSource } from '../../loader/pluginSource';
import { HomeContent } from '../home/homePage';
import { type HomeProblems } from '../../../shell/panel/problems/hostProblems';
import type { HostPageProps } from '../../../shell/hostPages';
import styles from './NoTabs.module.css';

// What the island shows when no tab is open and the plugins have settled: the Home page (`homePage.tsx`, the same content the Home tab draws) with the line that says so (ch16 S8, amended by decision A17: the window is empty,
// not refilled, when the last tab closes, and it says where to go from here). What that page has and lacks against the mock's Home is written in `Home.tsx`; this file adds what is the empty window's own: the
// part the shell's probes read.

type NoTabsProps = {
  /** Whether the window has no tab, which the page then says. */
  readonly none: boolean;
  /** The window's plugin store: Home lists the plugins that can be opened and the connections of the ones that contribute. */
  readonly plugins: PluginSource;
  /** What the window knows of the connections and what choosing one does. Absent: the window has none, and no section is drawn for them. */
  readonly connections?: HostConnections | undefined;
  /** A plugin was chosen: its id. The host opens its home page in a tab. */
  readonly onOpen: (id: string) => void;
  /** Opens the registry: no plugin is installed. Absent: one is. */
  readonly onAddPlugin?: (() => void) | undefined;
  /** Opens the registry, whatever is installed. */
  readonly onBrowsePlugins?: (() => void) | undefined;
  /** What resolved. Absent: the window has no list of problems. */
  readonly problems?: HomeProblems | undefined;
  /** The same two as the page in a tab is given. */
  readonly runs?: HostPageProps['runs'];
  readonly onRetry?: HostPageProps['onRetry'] | undefined;
  readonly openSettings?: HostPageProps['openSettings'];
};

/**
 * The empty window: the Home page with a muted line that says no tab is open. Each plugin is a button that opens the plugin's home page in a tab, each connection a row that opens the connection.
 * Command W does nothing here: the app menu's Close Window closes the window.
 */
export function NoTabs({
  none,
  plugins,
  connections,
  onOpen,
  onAddPlugin,
  onBrowsePlugins,
  problems,
  runs,
  onRetry,
  openSettings,
}: NoTabsProps) {
  return (
    <div className={styles.window} data-shell-part="home">
      <HomeContent
        empty={none}
        plugins={plugins}
        connections={connections}
        problems={problems}
        runs={runs}
        onRetry={onRetry}
        openSettings={openSettings}
        onAddPlugin={onAddPlugin}
        onBrowsePlugins={onBrowsePlugins}
        onOpenPlugin={(id) => {
          onOpen(id);
        }}
      />
    </div>
  );
}
