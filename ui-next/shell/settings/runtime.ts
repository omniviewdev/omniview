import { PluginManager, SettingsService, WindowClient } from '@omniviewdev/runtime/api';
import { PluginCapability } from '@omniviewdev/runtime/models';
import { Events, onEventsReconnect, Window } from '@omniviewdev/runtime/runtime';
import { readRunning, STATE_CHANGE_EVENT } from '../../plugins/loader/lifecycle';
import { isNativeWindow } from '../core/native';
import { draftHold } from '../core/drafts';
import { MAIN_WINDOW } from '../session/window';
import { changeOf, SETTINGS_CHANGED } from './changes';
import { pageClock } from './clock';
import {
  createLiveStatusStore,
  type LiveStatusClient,
  type LiveStatusStore,
} from './model/liveStatus';
import {
  createRecordedStore,
  type RecordedClient,
  type RecordedStore,
} from './model/recordedConnections';
import { createSettingsSession, type SettingsSession } from './model/session';
import type {
  PickOutcome,
  SettingsClient,
  SettingsRequest,
  SettingsWindowClient,
} from './model/types';
import { OPEN_WORKSPACE_PAGE_EVENT } from './workspacePages';

// PluginInfo.capabilities comes from the backend handshake; metadata.capabilities is only the manifest.
const INVENTORY_EVENTS = [
  'plugin/init_complete',
  'plugin/inventory_changed',
  'plugin/enablement_changed',
  'plugin/install_finished',
  'plugin/update_complete',
  'plugin/dev_install_complete',
  'plugin/dev_reload_complete',
  'plugin/recovered',
  'plugin/unloaded',
] as const;

const OUTCOMES: readonly PickOutcome[] = [
  'added',
  'saved',
  'there',
  'cancelled',
  'failed',
  'busy',
  'unavailable',
];
const outcomeOf = (word: string): PickOutcome =>
  OUTCOMES.find((known) => known === word) ?? 'failed';

export function runtimeClient(): SettingsClient {
  return {
    snapshot: async (scope) => SettingsService.GetSnapshot(scope),
    validate: async (scope, id, value) => SettingsService.Validate(scope, id, value),
    commit: async (scope, values) => SettingsService.Commit(scope, values),
    browse: !isNativeWindow()
      ? undefined
      : async (scope, id) => outcomeOf(await SettingsService.BrowsePath(scope, id)),
    inventory: async () =>
      ((await PluginManager.ListPlugins()) ?? [])
        .filter(({ capabilities }) => capabilities?.includes(PluginCapability.Settings))
        .map(({ id, metadata, iconUrl, revision, phase, extension }) => ({
          id,
          name: metadata.name,
          description: metadata.description,
          icon: metadata.icon,
          iconUrl,
          // The host issues `extension.generation` on every load of the plugin; the revision and version cover a plugin that declares no extension manifest, and the phase a stop.
          generation: [extension?.generation ?? '', revision, metadata.version, phase].join('|'),
        })),
    onInventoryChanged: (listener) => {
      const stops = INVENTORY_EVENTS.map((name) => Events.On(name, listener));
      // A normal reload completes with this transition, not a dev-install or inventory event.
      stops.push(
        Events.On(STATE_CHANGE_EVENT, ({ data }) => {
          if (readRunning(data) !== undefined) {
            listener();
          }
        }),
      );
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    onReconnect: (listener) => onEventsReconnect(listener),
    onChanged: (listener) =>
      Events.On(SETTINGS_CHANGED, ({ data }) => {
        const change = changeOf(data);
        if (change !== undefined) {
          listener(change);
        }
      }),
  };
}

/** The client the window's own stores read the host's settings through: made on first use. */
let windowClient: SettingsClient | undefined;
const recorded = new WeakMap<RecordedClient, RecordedStore>();
const liveStatusStores = new WeakMap<LiveStatusClient, LiveStatusStore>();

/** All visible graphs in a window share one subscription to the host's live status setting. */
export function liveStatus(client?: LiveStatusClient): LiveStatusStore {
  const over = client ?? (windowClient ??= runtimeClient());
  let store = liveStatusStores.get(over);
  if (store === undefined) {
    store = createLiveStatusStore(over);
    liveStatusStores.set(over, store);
  }

  return store;
}

/**
 * The store of the connections whose history is recorded: ONE for the window, made on first use over the host's settings, which the Graph page, the history handles of a plugin's pages and the Settings list of connections read, so that what a person turns on or off in one is what the others show.
 * Given a client (a test's, a fixture's) it is the one store of that client.
 */
export function recordedConnections(client?: RecordedClient): RecordedStore {
  const over = client ?? (windowClient ??= runtimeClient());
  let store = recorded.get(over);
  if (store === undefined) {
    store = createRecordedStore(over);
    recorded.set(over, store);
  }

  return store;
}

/** The session of one opening or of the Settings window's life: over the client the host passed (a fixture's, in a probe) or the runtime's. */
export function createSession(client: SettingsClient | undefined): SettingsSession {
  return createSettingsSession({
    client: client ?? runtimeClient(),
    scheduler: pageClock,
    draftHold,
  });
}

function isRequest(value: unknown): value is SettingsRequest {
  return (
    typeof value === 'object' &&
    value !== null &&
    'requestId' in value &&
    typeof value.requestId === 'number' &&
    'target' in value &&
    typeof value.target === 'string' &&
    'visible' in value &&
    typeof value.visible === 'boolean'
  );
}

/** The window service as the Settings window reads it: `GetSettingsState`, the `settings/state` event, `SettingsRendered` and `HideSettings` (`backend/window/settings.go`). */
export function runtimeWindowClient(): SettingsWindowClient {
  return {
    state: async () => WindowClient.GetSettingsState(),
    onState: (listener) =>
      Events.On('settings/state', (event) => {
        const state: unknown = event.data;
        if (isRequest(state)) {
          listener(state);
        }
      }),
    hide: async () => WindowClient.HideSettings(),
    unsaved: !isNativeWindow()
      ? undefined
      : async (drafts) => WindowClient.SetUnsaved(await Window.Name(), [...drafts]),
    // Only a native window is held back for it; a browser's page is no window the host shows.
    rendered: !isNativeWindow()
      ? undefined
      : async (requestId) => WindowClient.SettingsRendered(requestId),
    openPage: !isNativeWindow()
      ? undefined
      : (page) => {
          void Events.Emit(OPEN_WORKSPACE_PAGE_EVENT, page)
            .then(async () => WindowClient.Focus(MAIN_WINDOW))
            .catch((error: unknown) => {
              console.error('[settings] could not open a page of the workspace', error);
            });
        },
  };
}
