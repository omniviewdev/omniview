import { Button, Notice, Pending } from '@omniviewdev/kit';
import { createContext, type ReactNode } from 'react';
import { useAppearanceCapabilities, type SolidReason } from '../../../appearance';
import { deferredPart, PartBoundary } from '../../../plugins/host/pages/deferredPart';
import { lazyPart, readAhead } from '../../../plugins/host/pages/lazyPart';
import { THEME_DARK_FIELD, THEME_LIGHT_FIELD } from '../model/adapter';
import { CustomizeThemes } from '../themes/CustomizeThemes';
import { useWorkspacePages } from '../workspacePages';
import { hostAgentAccess } from '../agentAccessService';
import type { AgentAccessClient } from '../model/agentAccess';
import type { AgentServerClient } from '../model/agentServer';
import { AgentAccessSettings } from './AgentAccess';
import { hostClearClient } from './clearClient';
import { GraphHistoryCompaction } from './GraphHistoryCompaction';
import { GraphHistoryConnections } from './GraphHistoryConnections';
import { GraphHistoryGuide } from './GraphHistoryGuide';
import { GraphHistoryOlderDetails } from './GraphHistoryOlderDetails';
import { LayoutSettings } from './LayoutSettings';
import styles from './Page.module.css';
import { PluginRegistrySettings } from './PluginRegistrySettings';
import { LEVEL_FIELD, PrivacySummary, usePrivacyRules } from './PrivacySettings';
import { ResourceVisualSettings } from './ResourceVisualSettings';
import { createPluginSlotResolver } from '../plugins/pluginSlots';
import { pluginViews } from '../plugins/hostPluginViews';
import type { PluginViews } from '../plugins/pluginViews';
import { hostUpdateClient } from '../../updates/hostUpdateClient';
import type { UpdateClient } from '../../updates/types';
import { UpdatesSettings } from '../../updates/UpdatesSettings';
import { createSlotRegistry, type RowRules, type SlotRegistry } from './slots';
import { ThemePicker } from './ThemePicker';

// The host's own slots, each registered here by the view that owns what it draws; Page and its sections know none of them by name. They answer to what the host declares: a `host:` editor, a field, a group.

// Read once Settings is open (`preloadPages`), so that each page is there when it is pressed. The Keyboard page's rows need the workspace's catalogues when the window has them (`plugins/host/actions`), so its code is the workspace's.
const loadKeyboard = lazyPart(async () => import('../../../plugins/host/actions/KeyboardSettings'));
const loadAgentServer = lazyPart(async () => import('./AgentServer'));
const loadChecks = lazyPart(async () => import('../../checks-settings/page'));

/** Reads the code of the pages that have one of their own. */
export function preloadPages(): void {
  readAhead([loadKeyboard, loadAgentServer, loadChecks]);
}

/** What stands for a page whose code is on its way. */
const COMING = (
  <p role="status">
    <Pending>Loading</Pending>
  </p>
);
const KeyboardSettings = deferredPart(loadKeyboard, (part) => part.default, COMING);
const AgentServer = deferredPart(loadAgentServer, (part) => part.default, COMING);
const Checks = deferredPart(loadChecks, (part) => part.default, COMING);

/** A page whose code can fail to load, or throws while it draws: a line says so in its place, over what is left of the page, and Retry reads it again. The rest of Settings stands. */
function PagePart({
  name,
  problem,
  rest,
  children,
}: {
  readonly name: string;
  readonly problem: string;
  readonly rest?: ReactNode;
  readonly children: ReactNode;
}) {
  return (
    <PartBoundary
      placement={`settings ${name}`}
      fallback={(retry) => (
        <div className={styles.lost}>
          <Notice
            tone="error"
            live="alert"
            actions={
              <Button size="row" onClick={retry}>
                Retry
              </Button>
            }
          >
            {problem}
          </Notice>
          {rest}
        </div>
      )}
    >
      {children}
    </PartBoundary>
  );
}

/** The connections with the agent server around them. Where the server's part is lost, the connections are drawn under the line that says so. */
function AgentAccessPage({
  level,
  agents,
  server,
}: {
  readonly level: 'h3' | 'h4';
  readonly agents: AgentAccessClient;
  readonly server: AgentServerClient | undefined;
}) {
  const connections = <AgentAccessSettings level={level} client={agents} />;
  return (
    <PagePart
      name="agent access"
      problem="Couldn’t show the agent server’s settings."
      rest={connections}
    >
      <AgentServer level={level} client={server}>
        {connections}
      </AgentServer>
    </PagePart>
  );
}

function ThemeActions() {
  const openPage = useWorkspacePages();
  return (
    <div className={styles.action}>
      <CustomizeThemes />
      {openPage ? (
        <Button
          size="row"
          variant="ghost"
          icon="search"
          onClick={() => {
            openPage('themes');
          }}
        >
          Find more themes
        </Button>
      ) : null}
    </div>
  );
}

const SOLID_REASONS: Readonly<Record<SolidReason, string>> = {
  reduced: 'Solid while Reduce transparency is on, under Accessibility.',
  'high-contrast-theme': 'Solid in a high contrast theme.',
  'solid-theme': 'This theme is always solid.',
  'system-contrast': 'Solid while the system increases contrast.',
  'system-transparency': 'Solid while the system reduces transparency.',
  system: 'Solid while the system reduces transparency or increases contrast.',
};

/** What the system cannot show locks the control; it never rewrites the choice. */
function useTransparencyRules(): RowRules {
  const { glass, webview, solid } = useAppearanceCapabilities();
  return {
    disabledReason: !glass
      ? webview
        ? 'This Mac’s web view cannot show the desktop.'
        : 'Needs macOS 26 or later.'
      : solid && SOLID_REASONS[solid],
  };
}

/** The host's slots, with the views of plugins as `views` loads them, the policy for agents of `agents`, the updates of `updates` and the agent server of `server` (the window's own unless a test gives its own). */
export function createHostSlots(
  views: PluginViews = pluginViews,
  agents: AgentAccessClient = hostAgentAccess,
  updates: UpdateClient = hostUpdateClient,
  server?: AgentServerClient,
): SlotRegistry {
  const slots = createSlotRegistry();
  slots.registerPage({
    id: 'host:agent-access',
    position: 'replace',
    render: ({ level }) => <AgentAccessPage level={level} agents={agents} server={server} />,
  });
  slots.registerPage({
    id: 'host:keymap',
    position: 'replace',
    render: () => (
      <PagePart name="keymap" problem="Couldn’t show the keyboard shortcuts.">
        <KeyboardSettings />
      </PagePart>
    ),
  });
  slots.registerPage({
    id: 'host:layout',
    position: 'replace',
    render: ({ level }) => <LayoutSettings level={level} />,
  });
  slots.registerPage({
    id: 'host:resource-visuals',
    position: 'after-rows',
    render: ({ level }) => <ResourceVisualSettings level={level} />,
  });
  slots.registerPage({
    id: 'host:extensions-disabled',
    position: 'after-rows',
    render: ({ level }) => <PluginRegistrySettings level={level} />,
  });
  slots.registerPage({
    id: 'host:checks',
    on: ['checks.background'],
    position: 'after-rows',
    render: ({ level, form }) => (
      <PagePart name="checks" problem="Couldn’t show the list of checks.">
        <Checks level={level} form={form} />
      </PagePart>
    ),
  });
  slots.registerPage({
    id: 'host:privacy-summary',
    on: [LEVEL_FIELD],
    position: 'before-rows',
    render: ({ form }) => <PrivacySummary form={form} />,
  });
  // The Resource history page keeps the explanation of each setting in a tip, and the page's own in its guide.
  slots.registerPage({
    id: 'host:graph-history',
    on: ['host:recorded-connections'],
    position: 'after-rows',
    helpAs: 'tip',
    render: ({ level }) => (
      <>
        <GraphHistoryConnections level={level} clear={hostClearClient} />
        <GraphHistoryOlderDetails level={level} />
        <GraphHistoryCompaction level={level} />
      </>
    ),
  });
  slots.registerPage({
    id: 'host:graph-history-guide',
    on: ['host:recorded-connections'],
    position: 'title-aside',
    render: () => <GraphHistoryGuide />,
  });
  slots.registerEditor({
    id: 'host:theme-picker',
    concise: true,
    wide: true,
    rollback: true,
    render: ({ field, choose }) => (
      <ThemePicker
        label={field.label}
        value={typeof field.value === 'string' ? field.value : ''}
        scheme={
          field.id === THEME_DARK_FIELD
            ? 'dark'
            : field.id === THEME_LIGHT_FIELD
              ? 'light'
              : undefined
        }
        onChoose={choose}
      />
    ),
  });
  slots.registerPolicy({
    id: 'host:transparency',
    fields: ['appearance.transparency'],
    concise: true,
    helpLine: true,
    rollback: true,
    useRules: useTransparencyRules,
  });
  slots.registerPolicy({
    id: 'host:appearance-live',
    fields: [
      'appearance.density',
      'appearance.textSize',
      'appearance.tabLabels',
      'appearance.motion',
    ],
    rollback: true,
    useRules: () => ({}),
  });
  slots.registerPolicy({
    id: 'host:privacy-level',
    fields: [LEVEL_FIELD],
    useRules: () => usePrivacyRules(),
  });
  slots.registerResolver(createPluginSlotResolver(views));
  slots.registerGroup({
    id: 'general/updates',
    render: ({ form }) => <UpdatesSettings client={updates} form={form} />,
  });
  slots.registerGroup({ id: 'appearance/theme', render: () => <ThemeActions /> });
  return slots;
}

/** The registry the settings views draw from. The default is the host's; a window with plugin views of its own provides one that has them too. */
export const hostSlots = createHostSlots();
export const SettingsSlots = createContext<SlotRegistry>(hostSlots);
