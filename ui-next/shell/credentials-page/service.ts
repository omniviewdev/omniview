import { PluginManager } from '@omniviewdev/runtime/api';
import { PluginCapability } from '@omniviewdev/runtime/models';
import { Call, Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import * as CredentialService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice';
import {
  BindingApplyMode,
  CredentialStoreErasure,
  DeclarationsReason,
} from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';
import type { CredentialInfo } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/models';
import { readStateChanged, STATE_CHANGE_EVENT } from '../../plugins/loader/lifecycle';
import { eventOf, EVENTS } from './core/read';
import type { ApplyMode, CredentialsClient, WireSlotSuggestions } from './core/types';

// The credential service as the page uses it: the generated binding, over the seam the page is written against (`CredentialsClient`). The reads, and the one call that changes the store: the reset, which a person confirms in a dialog. Plugin code runs in this realm and imports
// `@omniviewdev/runtime` and its entries, so a binding exported from any of them is one every plugin can call: this one is not exported from them, and is imported from here, as the host's other private bindings are (`plugins/host/resource-visuals-page/service.ts`). That keeps
// the calls out of the shared modules; it is NOT an access check, and the credential service cannot tell the host's page from a plugin's code. The audit gate keeps denying the methods that change a credential, the reset among them, to a remote view-only browser; the reads are allowed.

/** A call of the generated binding: a promise that can be cancelled. */
type Cancellable<T> = Promise<T> & { readonly cancel: () => Promise<void> };

/** Gives a started call up when the signal says: the call is cancelled (the host's context ends, and a read that waits on the keychain's prompt stops waiting), and what it rejects with is the cancellation. */
async function abortable<T>(call: Cancellable<T>, signal: AbortSignal): Promise<T> {
  const cancel = (): void => {
    void call.cancel().catch(() => undefined);
  };

  signal.addEventListener('abort', cancel, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', cancel);
  }
}

/**
 * The plugin that declares a type, as the type's ID says it: the whole of the ID's prefix before the last dot, and none for a canonical type (`core.`). A plugin's declared types carry its own ID as their prefix, which is what shows the credentials of a plugin that does not run, whose
 * declarations are not known.
 */
const declarerOf = (type: string): string | undefined => {
  const dot = type.lastIndexOf('.');
  return type.startsWith('core.') || dot <= 0 ? undefined : type.slice(0, dot);
};

/**
 * The credentials a plugin's page shows: the host's, which belong to no plugin, of the types that the plugin's slots take, that its issuers take for their inputs and that it declares, and the records whose type is not known (a damaged one, or one that cannot be read),
 * which any page shows so that it can be deleted.
 */
const shownBy = (
  plugin: string,
  credentials: readonly CredentialInfo[],
  accepted: ReadonlySet<string>,
): readonly CredentialInfo[] =>
  credentials.filter(
    ({ type }) => type === '' || accepted.has(type) || declarerOf(type) === plugin,
  );

/** The host's word for when a change of a binding reaches a connection that runs: at its next start (the default of the page), or now, which stops it and starts it again. */
const applied = (apply: ApplyMode): BindingApplyMode =>
  apply === 'now'
    ? BindingApplyMode.BindingApplyModeNow
    : BindingApplyMode.BindingApplyModeNextStart;

/** The events that say the inventory of installed plugins may have changed: the ones the window's own inventory reads again after (`useInstalledPlugins`, Settings' list of plugins), and a plugin that began to run. */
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
  'plugin/crash',
  'plugin/crash_recovery_failed',
] as const;

export const credentialsClient: CredentialsClient = {
  // A signal that has ended starts no call: the check comes before the call, which begins as it is made.
  status: async (signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.GetCredentialStoreStatus(), signal);
  },
  // A credential is the host's and the host lists them all: the page shows each plugin the ones that plugin takes, from what it declares and what its issuers take for their inputs.
  credentials: async (plugin, signal) => {
    signal.throwIfAborted();
    const [credentials, declarations, issuers] = await Promise.all([
      abortable(CredentialService.ListCredentials(), signal),
      abortable(CredentialService.GetCredentialDeclarations(plugin), signal),
      abortable(CredentialService.ListCredentialIssuers(), signal),
    ]);
    const accepted = new Set<string>([
      ...(declarations.slots ?? []).flatMap((slot) => slot.accepts ?? []),
      ...(issuers ?? [])
        .filter((issuer) => issuer.plugin === plugin)
        .flatMap((issuer) => (issuer.inputs ?? []).flatMap((input) => input.accepts ?? [])),
    ]);
    return shownBy(plugin, credentials ?? [], accepted);
  },
  allBindings: async (signal) => {
    const plugins = await credentialsClient.plugins(signal);
    const lists = await Promise.all(
      (plugins ?? []).map(async ({ id }) => credentialsClient.bindings(id, '', signal)),
    );
    return (plugins ?? []).flatMap(({ id }, at) =>
      (lists[at] ?? []).map((binding) => ({ ...binding, plugin: id })),
    );
  },
  allCredentials: async (signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.ListCredentials(), signal);
  },
  // The calls that keep a credential name no plugin: a credential is the host's, and the plugin that the page makes the call from is the page's own bookkeeping.
  // The deletion a person confirmed in the dialog: it asks the host to remove the credential, and a failed one rejects with the host's error alone.
  remove: async (_plugin, id) => CredentialService.DeleteCredential(id),
  declarations: async (plugin, signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.GetCredentialDeclarations(plugin), signal);
  },
  plainFields: async (_plugin, id, signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.GetCredentialPlainFields(id), signal);
  },
  // What a person entered goes to the host in the one call that keeps it, and nowhere else: this seam holds none of it once the call is made.
  create: async (_plugin, request) => {
    await CredentialService.CreateCredential(request);
  },
  replace: async (_plugin, id, material) => {
    await CredentialService.ReplaceCredentialMaterial(id, material);
  },
  rename: async (_plugin, id, label) => {
    await CredentialService.RenameCredential(id, label);
  },
  // The change of a binding a person confirmed in the sheet. The host binds the slot of the plugin's connection (or clears it) and says what became of the connection; a refusal rejects with the host's error. The mode is one of the two the host knows: when a connection that runs takes it.
  bind: async (plugin, connection, slot, credential, apply, signal) =>
    abortable(
      CredentialService.SetCredentialBinding(plugin, connection, slot, credential, applied(apply)),
      signal ?? new AbortController().signal,
    ),
  unbind: async (plugin, connection, slot, apply) =>
    CredentialService.ClearCredentialBinding(plugin, connection, slot, applied(apply)),
  // The issuers the plugins that run declare, what one offers, the recipe a person made of a candidate (the host keeps it; nothing is issued by it) and the order to ask an issuer again for one it stopped asking for.
  // By its name and not through the generated binding, whose classes of the answer would be in the first load: the page reads the answer itself (`core/suggestions.ts`).
  suggestions: async (plugin, connection, signal) =>
    abortable(
      Call.ByName(
        'github.com/omniviewdev/omniview/backend/pkg/plugin.CredentialService.SuggestCredentials',
        plugin,
        connection,
      ) as Cancellable<readonly WireSlotSuggestions[] | null>,
      signal,
    ),
  issuers: async (signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.ListCredentialIssuers(), signal);
  },
  candidates: async (issuerPlugin, issuer, signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.ListCredentialCandidates(issuerPlugin, issuer), signal);
  },
  createIssued: async (_plugin, request) =>
    String((await CredentialService.CreateIssuedCredential(request)).id),
  resetRecipe: async (_plugin, id) => CredentialService.ResetIssuedCredential(id),
  bindings: async (plugin, connection, signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.ListCredentialBindings(plugin, connection), signal);
  },
  // The reset sends the one value the host accepts (anything else erases nothing). A failed reset rejects with the error alone, so the page reads the status afterwards.
  reset: async () =>
    CredentialService.ResetCredentialStore(CredentialStoreErasure.CredentialStoreEraseEverything),
  // The leases of the issuers that revoke, from the host's journal (newest first): ids, the label the person gave the credential, fixed words and times, and nothing the issuer gave to find a lease by.
  revocations: async (signal) => {
    signal.throwIfAborted();
    return abortable(CredentialService.ListCredentialRevocations(), signal);
  },
  // For an installed plugin the manifest is the source of truth for the capability (`declaresCredential`, `credential_bind.go`): what a running process advertises cannot widen what the plugin was declared to do. A built-in declares no capability, and the host says whether it takes a credential: only a built-in that takes none is answered as declaring nothing.
  plugins: async (signal) => {
    signal.throwIfAborted();
    const listed = (await PluginManager.ListPlugins()) ?? [];
    // A list Go sent as `null` is empty.
    const takes = await Promise.all(
      listed.map(async ({ id, origin, metadata }) =>
        origin === 'builtin'
          ? (await abortable(CredentialService.GetCredentialDeclarations(id), signal)).reason !==
            DeclarationsReason.DeclarationsNone
          : (metadata.capabilities as readonly string[] | null | undefined)?.includes(
              PluginCapability.Credential,
            ) === true,
      ),
    );
    return listed
      .filter((_, at) => takes[at])
      .map(({ id, origin, metadata, enabled, phase, iconUrl }) => ({
        id,
        name: metadata.name,
        running: enabled && phase === 'Running',
        builtin: origin === 'builtin',
        icon: metadata.icon,
        iconUrl,
      }));
  },
  onEvent: (listener) => {
    const stops = Object.values(EVENTS).map((name) =>
      Events.On(name, ({ data }) => {
        const event = eventOf(name, data);
        if (event !== undefined) {
          listener(event);
        }
      }),
    );
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
  onInventoryChanged: (listener) => {
    const stops = INVENTORY_EVENTS.map((name) => Events.On(name, listener));
    // A normal reload completes with the transition to Running, not with a dev-install or inventory event, and a plugin that stops is a state change to another phase and nothing else: where an issued credential stands (`Issuer unavailable`) depends on whether its issuer runs.
    stops.push(
      Events.On(STATE_CHANGE_EVENT, ({ data }) => {
        if (readStateChanged(data) !== undefined) {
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
};
