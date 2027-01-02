import type { Fit, Incompatibility } from '../../../plugins/loader/failure';
// What the Plugins page knows of an installed plugin, and where each fact comes from. The page draws state the host says and nothing it guesses (decision: a fact the host or the page would have to guess is a gap in
// what the producer says, never worked around): the manifest facts and the phase come from the host's inventory (`PluginManager.ListPlugins`), the interface half from the
// window's plugin store (the same entries the rail reads), the moves between phases from the host's events, and the work in flight from this page's own calls.

import type { RequiredConnection } from '../../../plugins/loader/requirement';

/** The members of a person or a group a manifest names. */
export type InventoryAuthor = { readonly name: string };

/** Issued by the host for the installed archive, never inferred from a listing or manifest. */
export type ArchiveProvenance = {
  readonly kind: string;
  readonly registryID?: string;
  readonly registryName?: string;
  readonly registryURL?: string;
  readonly verifiedSHA256?: string;
};

/**
 * The members of an inventory entry (`PluginInfo`, `backend/pkg/plugin/types/plugin_record.go`) that the page reads. NOT read: `lastError`, the text of the last error the host held for the plugin, which is raw (file paths,
 * the process's own first line, recovery directories) and which no gate has cleaned; the page says why a plugin failed in the host's own words and from the causes the host's events carry (`ui-next/plugins/loader/failure.ts`).
 */
export type InventoryEntry = {
  readonly id: string;
  /** `builtin` (the product's own plugin: it cannot be uninstalled) or `external`; an empty word is `external`. */
  readonly origin: string;
  readonly enabled: boolean;
  readonly phase: string;
  readonly devMode: boolean;
  readonly releaseChannel: string;
  readonly revision: string;
  readonly installedAt?: string | undefined;
  readonly archiveProvenance?: ArchiveProvenance | undefined;
  readonly declarationsKnown: boolean;
  /** Set when the host refused the plugin because its id breaks the plugin id rule (`PluginInfo.idRefused`): the sentence of the rule it breaks, which holds no text of the id. */
  readonly idRefused?: { readonly rule?: unknown } | null | undefined;
  /** Set when an installation of the plugin was cut off and the start could not end it (`PluginInfo.interrupted`): a person does. `restore` says that the version before is there to put back, `remove` that the plugin can only be removed. */
  readonly interrupted?: string | undefined;
  /** A process of the held plugin may still run, so nothing of it was moved (`PluginInfo.interruptedProcess`): which, where the host could read it. */
  readonly interruptedProcess?:
    | { readonly pid?: number | undefined; readonly path?: string | undefined }
    | null
    | undefined;
  /** Where the host serves the plugin's own icon: an address on the window's origin that the host made from the image the manifest names. Absent: the plugin declares none, or its file cannot serve as one. The member that holds the manifest's own text of it (`metadata.icon_url`) is not read. */
  readonly iconUrl?: string | undefined;
  readonly capabilities?: readonly string[] | null | undefined;
  /** The capabilities the running process reports and its manifest does not declare (`PluginInfo.undeclaredCapabilities`): names from the host's own list, which the host does not activate. Absent when there are none. */
  readonly undeclaredCapabilities?: readonly string[] | null | undefined;
  /** The capabilities the plugin declares and its process reports, and the host serves nothing for (`PluginInfo.unservedCapabilities`). Absent when there are none. */
  readonly unservedCapabilities?: readonly string[] | null | undefined;
  /** What each connection requirement gives (`PluginInfo.connectionAccess`), made by the host's grant. */
  readonly connectionAccess?:
    | ReadonlyArray<{
        readonly plugin: string;
        readonly pairs: ReadonlyArray<{
          readonly operation: string;
          readonly type: string;
          readonly partly?: boolean | undefined;
        }> | null;
      }>
    | null
    | undefined;
  /** The connection requirements that give less than they ask (`PluginInfo.refusedRequirements`): the owner's id, the host's own code, and the asked pairs that the owner does not offer. */
  readonly refusedRequirements?:
    | ReadonlyArray<{
        readonly plugin: string;
        readonly code: string;
        readonly missing?:
          | ReadonlyArray<{
              readonly operation: string;
              readonly type: string;
              readonly partly?: boolean | undefined;
            }>
          | null
          | undefined;
      }>
    | null
    | undefined;
  /** Why the host refused the plugin, which way its `contract.json` does not fit, and that it was judged and fits (`PluginInfo`). */
  readonly incompatible?: unknown;
  readonly unfit?: unknown;
  readonly fits?: boolean | undefined;
  /** The types of its connections that it lends, as the host reads its exports (`PluginInfo.lends`). */
  readonly lends?:
    | ReadonlyArray<{ readonly type: string; readonly changes?: boolean | undefined }>
    | null
    | undefined;
  readonly metadata: {
    readonly name: string;
    readonly version: string;
    readonly description: string;
    /** The icon the manifest names (`icon:`): a React Icons name, drawn only where the kit has a brand mark for it. */
    readonly icon?: string | undefined;
    readonly category: string;
    readonly license: string;
    readonly author?: InventoryAuthor | null | undefined;
    readonly repository: string;
    readonly website: string;
    readonly tags: readonly string[];
    /** The connections of other plugins the manifest requires (`requires.connections`): each names its owner plugin. Go sends a missing list as null. */
    readonly requires?:
      | { readonly connections?: readonly RequiredConnection[] | null }
      | null
      | undefined;
    /** The capability kinds the plugin DECLARES (`resource`, `exec`, `log`...): what surfaces it offers, not what it may access. The top-level `capabilities` of the entry is what a live process detected, and is empty for a plugin that is not running. */
    readonly capabilities: readonly string[] | null;
  };
};

/** One plugin as the inventory says it, its strings bounded (`inventory.ts`). */
export type Installed = {
  readonly id: string;
  readonly name: string;
  readonly version: string;
  /** The unabridged release identity. Only `version` is for display. */
  readonly versionIdentity: string;
  readonly revision: string;
  readonly installedAt: string;
  readonly archiveProvenance?: ArchiveProvenance | undefined;
  readonly description: string;
  readonly publisher: string;
  readonly license: string;
  readonly category: string;
  readonly repository: string;
  readonly website: string;
  readonly tags: readonly string[];
  /** The ids of the plugins whose connections the manifest requires, once each, bounded. */
  readonly requires: readonly string[];
  /** What it reads through other plugins and why an optional part gives nothing, and what it lends, as sentences; absent for none. */
  readonly reads?: string | undefined;
  readonly shares?: string | undefined;
  /** The types that `shares` only counts, by their words; absent where each is named. */
  readonly sharesTypes?: string | undefined;
  readonly capabilities: readonly string[];
  readonly declarationsKnown: boolean;
  /** The capabilities the process reports and the manifest does not declare, which the host does not activate; empty for a plugin whose process and manifest agree. */
  readonly undeclaredCapabilities: readonly string[];
  /** The capabilities it provides that the host serves nothing for. */
  readonly unservedCapabilities: readonly string[];
  /** The rule the host says the plugin's id breaks, when it refused the plugin for its id: the host's sentence of the rule, bounded. The page words the refusal from it and offers no Retry. */
  readonly idRefusal?: string | undefined;
  /** Why the host refused it for another version of Omniview (`readIncompatibility`). */
  readonly incompatible?: Incompatibility | undefined;
  /** Its `contract.json` was judged and everything it uses is here. */
  readonly fits?: true | undefined;
  /** The host holds the plugin back on an installation that was cut off (`InventoryEntry.interrupted`). */
  readonly interrupted?: string | undefined;
  /** `InventoryEntry.interruptedProcess`; a `pid` of 0 where the host could not read which process. */
  readonly interruptedProcess?: { readonly pid: number; readonly path: string } | undefined;
  /** Where the host serves the plugin's own icon (`InventoryEntry.iconUrl`); empty for a plugin that has none. */
  readonly iconUrl: string;
  /** The brand the manifest's `icon` names, where the kit has a mark for it: the plugin's mark while it has no image. Absent for the rest. */
  readonly brand?: string | undefined;
  readonly hasSettings: boolean;
  readonly builtin: boolean;
  readonly enabled: boolean;
  readonly devMode: boolean;
  readonly releaseChannel: string;
  /** The phase the host holds the plugin in, as the host says it (`lifecycle.PluginPhase`). */
  readonly phase: string;
};

export type LocalPluginPick = 'archive' | 'folder';
export type LocalPluginPreview = {
  readonly token: string;
  readonly id: string;
  readonly name: string;
  readonly version: string;
  readonly description: string;
  readonly path: string;
};

/** The work this page started on a plugin and has not seen the end of. */
/** The folders that hold what recoveries of one plugin's interrupted installations set aside (`PluginManager.ListKeptPluginFiles`). */
export type KeptFiles = {
  readonly pluginID: string;
  /** The plugin's name as a package that was kept says it. */
  readonly name?: string | undefined;
  readonly folders: readonly string[] | null;
  /** Those of `folders` that the uninstall under way leaves: an uninstall deletes the others. */
  readonly stays?: readonly string[] | undefined;
};

export type Operation =
  | 'reload'
  | 'retry'
  | 'enable'
  | 'disable'
  | 'uninstall'
  | 'restore'
  | 'remove';

export const OPERATIONS: readonly Operation[] = [
  'reload',
  'retry',
  'enable',
  'disable',
  'uninstall',
  'restore',
  'remove',
];

/** What a person is told of a plugin's state: one word, its tone, and the sentences of the status lane. `incompatible` is a plugin the host refused for the protocol it speaks (S4): it is a fault like `failed`, and asking again cannot help, so no Retry is drawn for it. */
export type StateKind =
  | 'running'
  | 'starting'
  | 'stopping'
  | 'degraded'
  | 'disabled'
  | 'stopped'
  | 'failed'
  | 'incompatible'
  | 'removing'
  | 'unknown';

export type Tone = 'neutral' | 'success' | 'info' | 'warning' | 'error';

/**
 * Why a plugin is not serving: the host's causes (`UnloadCause`, `incompatible` included: a plugin the host refused for its protocol, S4),
 * the interface that did not load, and a development build that failed.
 */
export type Cause =
  | 'crashed'
  | 'reloaded'
  | 'failed'
  | 'timeout'
  | 'incompatible'
  | 'interface'
  | 'build'
  | 'id-refused'
  | 'interrupted';

export type State = {
  readonly kind: StateKind;
  /** The word of the chip. Empty for a plugin that is running: a healthy plugin has no state to say. */
  readonly word: string;
  readonly tone: Tone;
  /** Work is going on: the plugin is starting, stopping or being removed. */
  readonly busy: boolean;
  readonly cause: Cause | undefined;
  /** The status lane's headline, with the plugin's name. */
  readonly title: string;
  /** The id of the plugin this one waits for, where that one needs an update. */
  readonly waitsFor?: string | undefined;
  /** The host refused it because it needs a newer Omniview: no update of the plugin is offered for that. */
  readonly needsOmniview?: true | undefined;
  /** Which way its own `contract.json` does not fit: what the box and its buttons both go by. */
  readonly fit?: Fit | undefined;
  /** The one it waits for uses something this Omniview does not have. */
  readonly ownerLacks?: true | undefined;
  /** The status lane's sentence, in the host's words. For a failure it is the sentence the rail's tip says. */
  readonly sentence: string;
  /** Whether the state is a fault (the error glyph) and not a plugin on its way. */
  readonly faulted: boolean;
};
