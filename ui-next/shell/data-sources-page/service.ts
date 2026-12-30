import { PluginManager } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { PluginCapability } from '@omniviewdev/runtime/models';
import { STATE_CHANGE_EVENT } from '../../plugins/loader/lifecycle';
import * as SignalService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import type { Datasource, DatasourcesClient, Target, TestResult } from './types';

// The datasource calls of the signals service as the page uses them. Plugin code runs in this realm and imports `@omniviewdev/runtime`, so a binding exported from there is one every plugin can call: these calls are not exported from it, and are imported
// from here alone, as the host's other private bindings are. That keeps them out of the shared modules; it is NOT an access check. The host asks a person before it saves, deletes or tests.

const named = (target: Target) => ({ pluginId: target.plugin, connection: target.connection });
const request = (target: Target, more?: Readonly<Record<string, unknown>>): string =>
  JSON.stringify({ ...named(target), ...more });
// The call is the press of a button of the page's own form. The host takes it as the person's yes where the window is the focused one and no sign-in goes anywhere new; else it asks.
const pressed = (target: Target, more: Readonly<Record<string, unknown>>): string =>
  request(target, { ...more, front: true });
const about = (target: Target, more?: Readonly<Record<string, unknown>>): string =>
  JSON.stringify({ about: named(target), ...more });

const NO_ANSWER: TestResult = { ok: false, issues: [] };

/** A call of the host that the signal gives up: the host then ends what it does for it. */
async function givenUp<T>(call: Promise<T>, signal: AbortSignal | undefined): Promise<T> {
  signal?.addEventListener(
    'abort',
    () => {
      void (call as Promise<T> & { cancel?: () => unknown }).cancel?.();
    },
    { once: true },
  );
  return call;
}

export const datasourcesClient: DatasourcesClient = {
  saved: async () => (await SignalService.ListSaved()) ?? { bindings: [], preferences: [] },
  found: async (target) => {
    const answer = await SignalService.FoundSources(request(target));
    if (answer?.served !== true) {
      return 'unserved';
    }

    return answer.known ? answer : 'unknown';
  },
  hideFound: async (target, found) => {
    await SignalService.HideFound(request(target, { found }));
  },
  showFound: async (target) => {
    await SignalService.ShowFound(request(target));
  },
  refusal: async (target, datasource) => SignalService.Refusal(request(target, { datasource })),
  bindings: async (target) => (await SignalService.ListBindings(about(target)))?.bindings ?? [],
  addBinding: async (target, provider, datasource, values, front) => {
    await SignalService.AddBinding(
      about(target, {
        provider: named(provider),
        datasource,
        ...(values === undefined ? {} : { values }),
        ...(front === true ? { front } : {}),
      }),
    );
  },
  removeBinding: async (target, provider, datasource) => {
    await SignalService.RemoveBinding(about(target, { provider: named(provider), datasource }));
  },
  setPreference: async (target, signal, source, datasource) => {
    await SignalService.SetPreference(
      about(target, { signal, source: source === null ? null : named(source), datasource }),
    );
  },
  catalogue: async (target) => {
    const answer = await SignalService.ConnectionCatalog(request(target));
    return {
      signals: answer?.signals ?? [],
      fills: answer?.fills ?? [],
      failures: answer?.failures ?? [],
    };
  },
  providers: async () => (await SignalService.Providers())?.providers ?? [],
  // One that is switched off is announced before it is stopped, while its phase still says that it runs.
  notRunning: async () =>
    ((await PluginManager.ListPlugins()) ?? [])
      .filter(
        ({ phase, enabled, metadata }) =>
          (phase !== 'Running' || !enabled) &&
          (metadata.capabilities as readonly string[] | null | undefined)?.includes(
            PluginCapability.Signals,
          ) === true,
      )
      .map(({ id, metadata }) => ({ plugin: id, name: metadata.name })),
  settings: async (target) => {
    const answer = await SignalService.Settings(request(target));
    return answer?.takesSources === true ? answer : undefined;
  },
  list: async (target) =>
    (await SignalService.ListDatasources(request(target))) ?? { datasources: [], droppedValues: 0 },
  save: async (target, datasource: Datasource) => {
    await SignalService.SaveDatasource(pressed(target, { datasource }));
  },
  remove: async (target, id) => {
    await SignalService.DeleteDatasource(request(target, { id }));
  },
  test: async (target, datasource, signal) =>
    (await givenUp(SignalService.TestDatasource(pressed(target, { datasource })), signal)) ??
    NO_ANSWER,
  trySource: async (target, datasource, signIn, signal) =>
    (await givenUp(SignalService.TrySource(pressed(target, { datasource, signIn })), signal)) ??
    NO_ANSWER,
  setUp: async (target, datasource, signIn, share, signal) => {
    const made = await givenUp(
      SignalService.SetUpSource(
        pressed(target, {
          datasource,
          signIn,
          share: share.map((each) => ({ about: named(each.about), values: each.values })),
        }),
      ),
      signal,
    );
    return made?.datasource ?? datasource;
  },
  health: async () => (await SignalService.SourceHealth())?.sources ?? [],
  onPlugins: (listener) =>
    Events.On(STATE_CHANGE_EVENT, () => {
      listener();
    }),
  onHealth: (listener) =>
    Events.On('signals/health', () => {
      listener();
    }),
  onQuestion: (listener) =>
    Events.On('signals/asking', (event) => {
      listener(event.data === 'true');
    }),
};
