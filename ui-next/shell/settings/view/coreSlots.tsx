import { Button, Notice, Pending, Stack } from '@omniviewdev/kit';
import { createContext, useState, useSyncExternalStore, type ReactNode } from 'react';
import { useAppearanceCapabilities } from '../../../appearance';
import { deferredPart } from '../../../plugins/host/pages/deferredPart';
import { lazyPart, readAhead } from '../../../plugins/host/pages/lazyPart';
import type { FormStore } from '../../core/fields';
import { THEME_DARK_FIELD, THEME_LIGHT_FIELD } from '../model/adapter';
import {
  GLASS_STYLE,
  MATERIAL_FIELDS,
  materialResetBlock,
  WINDOW_MATERIAL,
} from '../model/material';
import type { ScopeSession } from '../model/session';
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
import { PluginSlotBoundary } from '../plugins/PluginSlotBoundary';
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
  problem,
  rest,
  children,
}: {
  readonly problem: string;
  readonly rest?: ReactNode;
  readonly children: ReactNode;
}) {
  const [tried, setTried] = useState(0);
  const retry = (
    <Button
      size="row"
      onClick={() => {
        setTried((count) => count + 1);
      }}
    >
      Retry
    </Button>
  );
  return (
    <PluginSlotBoundary
      key={tried}
      onCrash={() => undefined}
      fallback={
        <Stack gap={12}>
          <Notice tone="error" live="alert" actions={retry}>
            {problem}
          </Notice>
          {rest}
        </Stack>
      }
    >
      {children}
    </PluginSlotBoundary>
  );
}

/** The connections with the agent server around them. Where the server's code cannot be read, the connections are drawn under a line that says so, and Retry reads it again. */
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
    <PagePart problem="Couldn’t load the agent server’s settings." rest={connections}>
      <AgentServer level={level} client={server}>
        {connections}
      </AgentServer>
    </PagePart>
  );
}

function ResetMaterial({
  form,
  session,
}: {
  readonly form: FormStore;
  readonly session: ScopeSession;
}) {
  const blocked = useSyncExternalStore(form.subscribe, () => materialResetBlock(form));
  const [failed, setFailed] = useState(false);
  return (
    <div className={styles.action}>
      <Button
        size="row"
        icon="rotate-ccw"
        data-settings-part="reset-material"
        disabledReason={blocked}
        onClick={async () => {
          setFailed(false);
          setFailed(!(await session.resetMaterial()));
        }}
      >
        Reset material settings
      </Button>
      {failed ? <span role="alert">Couldn’t reset material settings.</span> : null}
    </div>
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

/** Capabilities lock controls; they never rewrite a saved preference. */
function useMaterialRules(fieldId: string): RowRules {
  const { glass, translucent, forcedOpaque } = useAppearanceCapabilities();
  const solid = forcedOpaque || !translucent ? 'Transparency unavailable.' : undefined;
  if (fieldId === WINDOW_MATERIAL) {
    return {
      unavailableOption: (value) =>
        (value === 'glass' && !glass) || (value === 'translucent' && !translucent),
    };
  }

  if (fieldId === GLASS_STYLE) {
    return { disabledReason: glass ? solid : 'Liquid Glass unavailable.' };
  }

  return { disabledReason: solid };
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
      <PagePart problem="Couldn’t load the keyboard shortcuts.">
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
    render: () => <ResourceVisualSettings />,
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
      <PagePart problem="Couldn’t load the list of checks.">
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
  // Each of these says in a line what surface it paints, beside the sketch of it behind the info button; the rows stay concise otherwise.
  slots.registerPolicy({
    id: 'host:material',
    fields: MATERIAL_FIELDS,
    concise: true,
    helpLine: true,
    rollback: true,
    useRules: (fieldId) => useMaterialRules(fieldId),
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
  slots.registerGroup({
    id: 'appearance/opacity',
    render: ({ form, session, fields }) =>
      MATERIAL_FIELDS.every((id) => fields.includes(id)) ? (
        <ResetMaterial form={form} session={session} />
      ) : null,
  });
  return slots;
}

/** The registry the settings views draw from. The default is the host's; a window with plugin views of its own provides one that has them too. */
export const hostSlots = createHostSlots();
export const SettingsSlots = createContext<SlotRegistry>(hostSlots);
