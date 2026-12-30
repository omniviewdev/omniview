// What the Credentials page knows of the credential broker, and where each fact comes from. The page draws state the host says and nothing it guesses: the store's state from `GetCredentialStoreStatus`, every credential of a plugin from
// `ListCredentials`, the connections that use one from `ListCredentialBindings`, and what moved from the `credential/*` events. The service answers metadata only: no type here has a member that could hold what a credential holds,
// and the readers (`read.ts`) take the members they name and no others, so a member the host did not promise never reaches a screen.

/** The seven roles of a state's glyph: the kit's `StatusRole`, written here because the core imports nothing outside itself. */
export type Role = 'healthy' | 'running' | 'progress' | 'attention' | 'error' | 'stopped' | 'info';

/** A state as a person reads it: the glyph's role and the platform's word. A state is never a colour or a glyph alone. */
export type Face = { readonly role: Role; readonly word: string };

// ---------------------------------------------------------------------------------------------------------------------------
// What the service answers (`credentialservice.ts`, `models.ts`), as far as the page reads it. Structural, so the generated classes satisfy them as they are and a test builds them as objects.

export type WireStatus = {
  readonly usable: boolean;
  readonly reason: string;
  readonly recovery: string;
  readonly advice?: string | undefined;
};
/** The answer of a reset: the status afterwards, and what the host could not revoke before it erased the store, which no other status says. */
export type WireReset = WireStatus & {
  readonly unrevoked?: number | undefined;
  readonly unrevokedUntil?: string | null | undefined;
  readonly unrevocable?: number | undefined;
  readonly unrevocableUntil?: string | null | undefined;
};
export type WireLease = {
  readonly state: string;
  readonly expires?: string | null | undefined;
  readonly failure: string;
  /** The name of the input that `failure` is about, when it is about one. */
  readonly input?: string | undefined;
};
export type WireIssued = {
  readonly issuerPlugin: string;
  readonly issuer: string;
  readonly parameters: { readonly candidate: string; readonly maxLeaseSeconds: number };
  /** The credentials the issuer reads, by the name of the input each fills: ids of credentials of the issuer's plugin. */
  readonly inputs?: Readonly<Record<string, string | undefined>> | null | undefined;
  readonly lease: WireLease;
};
export type WireCredential = {
  readonly id: string;
  readonly type: string;
  readonly label: string;
  readonly created: string;
  readonly updated: string;
  readonly revision: number;
  readonly status: string;
  readonly kind: string;
  readonly issued?: WireIssued | null | undefined;
};
export type WireBinding = {
  readonly connection: string;
  readonly slot: string;
  readonly credential: string;
  readonly exists: boolean;
  readonly status: string;
  readonly damaged: boolean;
};

/**
 * One lease of an issuer that revokes, as `ListCredentialRevocations` answers it: ids, the label the person gave the credential (all there is to name one that was deleted by), fixed words and times. It holds nothing the issuer gave to find the lease by. A time the host
 * knows none of is its zero time.
 */
export type WireRevocation = {
  readonly id: string;
  readonly issuerPlugin: string;
  readonly issuer: string;
  readonly credentialID: string;
  readonly label: string;
  readonly state: string;
  readonly cause: string;
  readonly reason: string;
  readonly attempts: number;
  readonly ended?: string | null | undefined;
  readonly last?: string | null | undefined;
  readonly next?: string | null | undefined;
  readonly settled?: string | null | undefined;
  readonly notAfter?: string | null | undefined;
};

/**
 * A plugin that declares the credential capability, as the inventory says it (`PluginManager.ListPlugins`): its manifest's name, whether its process runs, and what its manifest says of its mark: the glyph it names (`icon`, the SDK's name for it) and the address
 * where the host serves the image it ships (`iconUrl`). A plugin that is only a backend has no entry in the window's plugin store, so this is where the page reads its mark.
 */
export type CredentialPlugin = {
  readonly id: string;
  readonly name: string;
  readonly running: boolean;
  readonly builtin?: boolean | undefined;
  readonly icon?: string | undefined;
  readonly iconUrl?: string | undefined;
};

/** What the host tells the window, one value for each `credential/*` event, read from the payload by the seam's adapter. */
export type CredentialEvent =
  | { readonly kind: 'changed'; readonly credential: string; readonly change: string }
  | { readonly kind: 'lease'; readonly plugin: string; readonly credential: string }
  | {
      readonly kind: 'binding';
      readonly plugin: string;
      readonly connection: string;
      readonly slot: string;
      readonly change: string;
    }
  | { readonly kind: 'status'; readonly status: WireStatus }
  | { readonly kind: 'revocation'; readonly id: string }
  | { readonly kind: 'reset' };

/** A value a person may pick for a field, and the name a form shows for it (`credential.presentation.v1`). */
export type WireChoice = { readonly value: string; readonly label: string };

/**
 * One field of a type, as `GetCredentialDeclarations` answers it. `label` to `choices` are the field's presentation (`credential.presentation.v1`): the words of the type's owner (the SDK's for a canonical type, the plugin's for the rest), each empty when the owner states none.
 * They are optional here so that an answer that has none (a host that does not tell it) is read as no words, and the page falls back to its own.
 */
export type WireField = {
  readonly name: string;
  readonly secret: boolean;
  readonly required: boolean;
  readonly format: string;
  readonly multiline: boolean;
  readonly maxBytes: number;
  readonly label?: string | undefined;
  readonly help?: string | undefined;
  readonly placeholder?: string | undefined;
  readonly group?: string | undefined;
  readonly default?: string | undefined;
  readonly order?: number | undefined;
  readonly choices?: readonly WireChoice[] | null | undefined;
};

/** One type a person may enter: its fields, and its own presentation (`title`, `description`, the sections of its form) with whose words they are (`origin`: `core` for the SDK's, `plugin` for the plugin's own, which `owner` names by its id). */
export type WireType = {
  readonly id: string;
  readonly fields: readonly WireField[];
  readonly origin?: string | undefined;
  readonly owner?: string | undefined;
  readonly title?: string | undefined;
  readonly description?: string | undefined;
  readonly category?: string | undefined;
  readonly icon?: string | undefined;
  readonly groups?:
    | ReadonlyArray<{ readonly name: string; readonly title: string; readonly collapsed: boolean }>
    | null
    | undefined;
};

/** What `GetCredentialDeclarations` answers of a plugin: the plugin, the types a person may enter, each with its fields and the words a form shows for them, the slots of its connections, each with the ids of the types it takes and the title and line its plugin declares for it, and the longest label the host keeps, in bytes. `reason` says why there are no types while the plugin is not loaded. */
export type WireDeclarations = {
  readonly plugin?: string | undefined;
  readonly reason: string;
  readonly maxLabelBytes: number;
  readonly types: readonly WireType[];
  readonly slots?:
    | ReadonlyArray<{
        readonly name: string;
        readonly accepts: readonly string[] | null;
        readonly title?: string | undefined;
        readonly description?: string | undefined;
      }>
    | null
    | undefined;
};

/** When a change of a binding reaches a connection that runs: at its next start, or now, which stops it and starts it again (`BindingApplyMode`). */
export type ApplyMode = 'next-start' | 'now';

/** What `SetCredentialBinding` and `ClearCredentialBinding` answer when the host accepted the change: what became of the connection (`unchanged`, `next-start`, `restarted`), whether it stopped before the restart it was asked for, and, when that restart failed, the host's own error (its class, code and sentence: the binding is saved all the same). */
export type WireBindingResult = {
  readonly result: string;
  readonly stoppedMeanwhile: boolean;
  readonly restart?: unknown;
};

/**
 * An issuer a running plugin declares (`ListCredentialIssuers`): the type it makes, whether the host serves it and why not, the typed parameters it declares and the credentials it reads (its inputs), with the words its plugin declares for each (`credential.presentation.v1`:
 * a title and a line for the issuer and each input, a label, a line, an example, a default, an order and the values it offers for each parameter). All of it is the plugin's own text; each is empty where the plugin states none.
 */
export type WireIssuer = {
  readonly plugin: string;
  readonly issuer: string;
  readonly produces: string;
  readonly serving: boolean;
  readonly reason: string;
  readonly title?: string | undefined;
  readonly description?: string | undefined;
  readonly category?: string | undefined;
  readonly icon?: string | undefined;
  readonly parameters?:
    | ReadonlyArray<{
        readonly name: string;
        readonly required: boolean;
        readonly format: string;
        readonly label?: string | undefined;
        readonly help?: string | undefined;
        readonly placeholder?: string | undefined;
        readonly default?: string | undefined;
        readonly order?: number | undefined;
        readonly choices?: readonly WireChoice[] | null | undefined;
      }>
    | null
    | undefined;
  readonly inputs?:
    | ReadonlyArray<{
        readonly name: string;
        readonly accepts: readonly string[] | null;
        readonly title?: string | undefined;
        readonly description?: string | undefined;
      }>
    | null
    | undefined;
};

/** One thing an issuer offers to make a credential of (`ListCredentialCandidates`), as the issuer describes it: text of the plugin's, held to printable text by the SDK. It holds no material. */
export type WireCandidate = {
  readonly key: string;
  readonly type: string;
  readonly identityLabel: string;
  readonly provenance: string;
  readonly privilegeTier?: { readonly scale: string; readonly ordinal: number } | null | undefined;
  readonly targetClaims?:
    | ReadonlyArray<{ readonly kind: string; readonly value: string }>
    | null
    | undefined;
};

/** What a person chose to have a credential issued for a plugin's connections (`CreateIssuedCredentialRequest`). */
export type WireIssuedRequest = {
  readonly issuerPlugin: string;
  readonly issuer: string;
  readonly parameters: { readonly candidate: string; readonly maxLeaseSeconds: number };
  /** The values of the typed parameters the issuer declares, by name. */
  readonly issuerParameters: Readonly<Record<string, string>>;
  /** The credentials that fill the issuer's inputs, by the name of the input: ids of credentials of the issuer's plugin. */
  readonly inputs: Readonly<Record<string, string>>;
  readonly label: string;
};

/** One way the host suggests to fill a slot (`CredentialSuggestion`): ids, fixed words and settings, and no material. */
export type WireSuggestion = {
  readonly action: string;
  readonly reason: string;
  /** The credential to bind, and empty where one is to be made. */
  readonly credential: string;
  readonly issuerPlugin: string;
  readonly issuer: string;
  readonly candidate: string;
  readonly parameters?: Readonly<Record<string, string | undefined>> | null;
  readonly holderPlugin: string;
  readonly holderConnection: string;
};

/** The ways the host suggests for one slot that nothing is bound to, and how many more fit it (`CredentialSlotSuggestions`). */
export type WireSlotSuggestions = {
  readonly slot: string;
  readonly ways?: readonly WireSuggestion[] | null;
  readonly leftOut: number;
  readonly unanswered?: boolean | undefined;
};

/**
 * The credential service as the page needs it: a seam, so that a test and the probe's fixture answer from memory (`testing.ts`). The production one is `service.ts`.
 * Every read takes the signal that ends it: a read may wait on the keychain's prompt for as long as the person takes (the host holds the store's lock meanwhile), so a person must be able to give up on one.
 */
export type CredentialsClient = {
  /** `GetCredentialStoreStatus`. Never prompts, and creates no file. */
  readonly status: (signal: AbortSignal) => Promise<WireStatus>;
  /** `ListCredentials`: the host's credentials, stored and issued, that the plugin's page shows (the types that its slots and its issuers' inputs take, and the ones it declares), oldest first. MAY raise the keychain prompt. */
  readonly credentials: (
    plugin: string,
    signal: AbortSignal,
  ) => Promise<readonly WireCredential[] | null>;
  /** `ListCredentials`: every credential of the host in one call, each record once, whatever plugin shows it. What the rail's badge counts from: the page asks for the lists of a plugin (`credentials`). MAY raise the keychain prompt. */
  readonly allCredentials: (signal: AbortSignal) => Promise<readonly WireCredential[] | null>;
  /** The bindings of every plugin that declares the capability, in one call of the client (one `ListCredentialBindings` for each plugin), each with the plugin it is of. What the rail's badge counts the dangling and damaged ones from. MAY raise the keychain prompt. */
  readonly allBindings: (
    signal: AbortSignal,
  ) => Promise<ReadonlyArray<WireBinding & { readonly plugin: string }> | null>;
  /** `ListCredentialBindings`: the bindings of one plugin, or of one of its connections when `connection` is not empty. MAY raise the keychain prompt. */
  readonly bindings: (
    plugin: string,
    connection: string,
    signal: AbortSignal,
  ) => Promise<readonly WireBinding[] | null>;
  /** `ListCredentialRevocations`: the leases of the issuers that revoke, newest first, where each stands in the host's journal. Reads no secret; answers the store's error where the store cannot be read. */
  readonly revocations: (signal: AbortSignal) => Promise<readonly WireRevocation[] | null>;
  /** The plugins that declare the capability: the manifest's list, from the inventory. */
  readonly plugins: (signal: AbortSignal) => Promise<readonly CredentialPlugin[] | null>;
  /** Calls `listener` for each `credential/*` event. Answers the function that stops it. */
  readonly onEvent: (listener: (event: CredentialEvent) => void) => () => void;
  /** Calls `listener` when the inventory of plugins may have changed. Answers the function that stops it. */
  readonly onInventoryChanged: (listener: () => void) => () => void;
  /** `ResetCredentialStore`: erases every stored credential and binding of every plugin on this installation, and answers the status afterwards. It sends the one value the host accepts. A failed reset rejects with the error alone: the status is read afterwards. */
  readonly reset: () => Promise<WireReset>;
  /** `DeleteCredential`: removes one credential of a plugin, one the host cannot read and an issued one included. A connection bound to it is refused its next start until its slot is bound to another credential or cleared. Rejects with the host's error. */
  readonly remove: (plugin: string, id: string) => Promise<void>;
  /** `GetCredentialDeclarations`: what the plugin lets a person enter, by type, with the fields of each; none, and the reason, while the plugin is not loaded or declares nothing. */
  readonly declarations: (plugin: string, signal: AbortSignal) => Promise<WireDeclarations | null>;
  /** `GetCredentialPlainFields`: the values, by name, of the fields of one stored credential that its type declares no secret, read from its record (a list reads none) for the form that replaces its material. Rejects with the host's error. */
  readonly plainFields: (
    plugin: string,
    id: string,
    signal: AbortSignal,
  ) => Promise<Readonly<Record<string, string | undefined>>>;
  /** `CreateCredential`: keeps a credential a person entered for the plugin; the material is the text of the fields of the type, and goes nowhere else. Rejects with the host's error. */
  readonly create: (
    plugin: string,
    request: {
      readonly type: string;
      readonly label: string;
      readonly material: Readonly<Record<string, string>>;
    },
  ) => Promise<void>;
  /** `ReplaceCredentialMaterial`: replaces everything a stored credential holds, checked against its type as a new credential's is. Rejects with the host's error. */
  readonly replace: (
    plugin: string,
    id: string,
    material: Readonly<Record<string, string>>,
  ) => Promise<void>;
  /** `RenameCredential`: gives a credential another label. Rejects with the host's error. */
  readonly rename: (plugin: string, id: string, label: string) => Promise<void>;
  /** `SetCredentialBinding`: binds a slot of a plugin's connection to a credential of the plugin, in place of the one it was bound to; `apply` says when a connection that runs takes it. Answers what became of the connection; rejects with the host's error. */
  readonly bind: (
    plugin: string,
    connection: string,
    slot: string,
    credential: string,
    apply: ApplyMode,
    signal?: AbortSignal,
  ) => Promise<WireBindingResult>;
  /** `ClearCredentialBinding`: binds the slot to nothing (a damaged record of the connection's bindings is removed by it, whatever slot is given). Answers and rejects as `bind` does. */
  readonly unbind: (
    plugin: string,
    connection: string,
    slot: string,
    apply: ApplyMode,
  ) => Promise<WireBindingResult>;
  /** `ListCredentialIssuers`: the issuers the plugins that run declare, and whether the host serves each. */
  readonly issuers: (signal: AbortSignal) => Promise<readonly WireIssuer[] | null>;
  /** `ListCredentialCandidates`: what an issuer offers to make a credential of. It asks the issuer (a deadline of ten seconds is the host's), so it may fail in the issuer's own ways, told by the host's fixed codes. */
  readonly candidates: (
    issuerPlugin: string,
    issuer: string,
    signal: AbortSignal,
  ) => Promise<readonly WireCandidate[] | null>;
  /** `CreateIssuedCredential`: keeps a recipe of a credential the issuer makes for the plugin, and answers its id. Nothing is issued by it. Rejects with the host's error. */
  readonly createIssued: (plugin: string, request: WireIssuedRequest) => Promise<string>;
  /** `ResetIssuedCredential`: makes the host ask the issuer again for a credential it stopped asking for. Answers whether it had stopped; rejects with the host's error. */
  readonly resetRecipe: (plugin: string, id: string) => Promise<{ readonly reset: boolean }>;
  /** `SuggestCredentials`: ways to fill the unbound slots of one connection. It asks issuers what they offer, changes nothing and never prompts. */
  readonly suggestions: (
    plugin: string,
    connection: string,
    signal: AbortSignal,
  ) => Promise<readonly WireSlotSuggestions[] | null>;
  /** Calls `listener` when the page's events connection came back after it dropped (server mode: nothing told while it was down is replayed). Absent where there is no such connection. */
  readonly onReconnect?: ((listener: () => void) => () => void) | undefined;
};

// ---------------------------------------------------------------------------------------------------------------------------
// What the page keeps: the wire facts, read (`read.ts`): every text bounded and cleaned, every word one of the host's or `unknown`.

/** `none` while the store is usable; `unknown` for a word of a newer host. */
export type Recovery = 'none' | 'retry' | 'user' | 'unknown';
export type StoreStatus = {
  readonly usable: boolean;
  readonly reason: string;
  readonly recovery: Recovery;
  readonly advice?: string | undefined;
};
/** What a reset could not revoke before it erased the journal that recorded it: how many leases of the issuers that revoke, and the latest instant that one of them can be valid (`undefined` where none is known). The answer of the reset alone says it, and says apart from it the leases that could never be revoked. */
export type ResetLoss = {
  readonly count: number;
  readonly until: number | undefined;
  /** The leases that could never be revoked (the issuer cannot revoke them, or the host gave up on them), which the host does not count as lost, and the latest instant that one of them can be valid. */
  readonly unrevocable: number;
  readonly unrevocableUntil: number | undefined;
};

export type LeaseState =
  | 'idle'
  | 'issuing'
  | 'active'
  | 'renewing'
  | 'expired'
  | 'needs-attention'
  | 'issuer-unavailable';
/** How the last attempt failed, or why the host stopped asking: the first three it tries again after a wait, the rest it stopped for (`input-sign-in` it keeps trying, until a person acts). */
export type LeaseFailure =
  | 'unavailable'
  | 'access-required'
  | 'not-configured'
  | 'sign-in'
  | 'refused'
  | 'rejected'
  | 'input-gone'
  | 'input-sign-in';
/** `input` is the name of the input a failure is about (`input-gone`, `input-sign-in`), and is empty for any other. */
export type LeaseFacts = {
  readonly state: LeaseState | 'unknown';
  readonly expires: number | undefined;
  readonly failure: LeaseFailure | 'none' | 'unknown';
  readonly input: string;
};
/** A credential an issued credential reads: the name its issuer declares the input by, and the id of the credential that fills it, which the issuer's plugin holds. */
export type InputFacts = { readonly name: string; readonly credential: string };
export type IssuedFacts = {
  readonly issuerPlugin: string;
  readonly issuer: string;
  readonly candidate: string;
  readonly maxLeaseSeconds: number;
  readonly inputs: readonly InputFacts[];
  readonly lease: LeaseFacts;
};

export type CredentialStatus = 'ready' | 'needs-attention' | 'unreadable' | 'damaged' | 'unknown';
/** `none` is the empty kind of a record nothing is known of (unreadable, damaged). */
export type CredentialKind = 'stored' | 'issued' | 'none' | 'unknown';

export type CredentialFacts = {
  readonly id: string;
  readonly type: string;
  readonly label: string;
  readonly created: number | undefined;
  readonly updated: number | undefined;
  readonly revision: number;
  readonly status: CredentialStatus;
  readonly kind: CredentialKind;
  readonly issued: IssuedFacts | undefined;
};

export type BindingFacts = {
  readonly connection: string;
  readonly slot: string;
  readonly credential: string;
  readonly exists: boolean;
  readonly damaged: boolean;
};

/** Why the lists of a plugin could not be read: the store (its words are the host's), a deadline, or anything else. Never a text of the plugin's. */
export type Problem = { readonly kind: 'store' | 'timeout' | 'other'; readonly text: string };

/** What the page holds of one credential-capable plugin. A list that was never read is `undefined`. */
export type PluginFacts = {
  readonly id: string;
  readonly name: string;
  readonly running: boolean;
  readonly builtin?: boolean | undefined;
  /** What the plugin's manifest says of its mark (`CredentialPlugin`). */
  readonly icon?: string | undefined;
  readonly iconUrl?: string | undefined;
  readonly credentials: readonly CredentialFacts[] | undefined;
  readonly bindings: readonly BindingFacts[] | undefined;
  /** The connections whose record of bindings fails authentication: the all-connections list cannot name one, so the page lists each connection of the plugin when it shows a damaged record. */
  readonly damaged: readonly string[];
  readonly problem: Problem | undefined;
};

// ---------------------------------------------------------------------------------------------------------------------------
// What the page draws.

/** A connection as the window knows it, by plugin and key: the name a person reads and where it stands (and whether it runs: a change that applies now restarts one that does), and the host's code for why its start failed when it classified one (`HostConnection.code`). The key is never drawn. */
export type ConnectionName = {
  readonly name: string;
  readonly face: Face;
  readonly connected: boolean;
  readonly code?: string | undefined;
};
/** A connection a person may choose: its key, which is what a binding is made by and is never drawn, the name, and whether it runs. */
export type ConnectionChoice = {
  readonly key: string;
  readonly name: string;
  readonly connected: boolean;
};
export type ConnectionNames = {
  /** The window has read its connections at least once: before that, no name is known, which is not the same as a connection that is gone. */
  readonly loaded: boolean;
  readonly find: (plugin: string, key: string) => ConnectionName | undefined;
  /** The connections the window lists for a plugin, by name. */
  readonly of: (plugin: string) => readonly ConnectionChoice[];
};

/** A connection that uses a credential, by a slot of its plugin. `listed`: the window lists it (name and face); `unlisted`: it does not; `unread`: the window has not read its connections yet. */
export type UsedBy = {
  readonly connection: string;
  readonly slot: string;
  /** What a person calls the slot: its plugin's title for it, else its name; empty for a damaged record of a connection's bindings, which has none. */
  readonly slotTitle: string;
  readonly known: 'listed' | 'unlisted' | 'unread';
  readonly name: string;
  readonly face: Face | undefined;
  /** Whether the window says the connection runs: only then does a change that applies now restart anything. */
  readonly connected: boolean;
  /** Why the host refused to start the connection on this credential, in the page's words, when it said so by a code the page has words for. */
  readonly refusal: FailureWords | undefined;
  /** The host refused to start the connection because the server it reports is not the one that was approved: binding this credential again approves it (`credential_binding.go`). */
  readonly approvable: boolean;
  /** Where the lease of the issued credential stands where it does not back the connection now (none is held, or it ended with none made yet), in the host's meaning of the state. It is said beside the connection's own state, which is the window's, and never combined with it. */
  readonly lease?: string | undefined;
};

/** A credential that an issued credential reads, as the page can say it: `listed` (the issuer's plugin lists it: its label, state and row), `missing` (that plugin's list was read and the credential is not in it) or `unread` (that list was not read, so nothing is known of it). */
export type InputUse = {
  /** The name the issuer declares the input by. */
  readonly name: string;
  /** What a person calls the input: its issuer's title for it, else its name. */
  readonly title: string;
  readonly known: 'listed' | 'missing' | 'unread';
  /** The key of the credential's row, when it is listed; empty otherwise. */
  readonly key: string;
  /** What a person calls it: the credential's label when it is listed, else the input's name. */
  readonly label: string;
  readonly face: Face | undefined;
  /** The service the credential is for rejected it (its status says it needs attention): a failure of the input is then about that, and replacing it is the fix. False for one that is not listed. */
  readonly rejected: boolean;
};

/** An issued credential that reads a credential through one of its inputs: a row of its own (`key`). `inputTitle` is what a person calls the input: its issuer's title for it, else its name. */
export type ReadBy = {
  readonly key: string;
  readonly credential: string;
  readonly label: string;
  readonly input: string;
  readonly inputTitle: string;
  readonly face: Face;
};

/** How the last attempt to make a lease failed, or why the host stopped asking: a word, and one line of what is at fault and what helps. */
export type FailureWords = { readonly label: string; readonly line: string };

/** What a row is: a credential that can be read, a record the host cannot read, one that fails authentication, a binding whose credential is gone, a connection's damaged record of bindings, or a plugin whose credentials could not be read. */
export type RowForm = 'credential' | 'unreadable' | 'damaged' | 'missing' | 'record' | 'problem';

export type Row = {
  readonly key: string;
  readonly form: RowForm;
  readonly plugin: string;
  readonly pluginName: string;
  readonly pluginRunning: boolean;
  /** The credential's id: a record the host cannot read has nothing else. Empty for a damaged record of bindings. */
  readonly id: string;
  /** What a person calls it: the label the credential was given, or the words of a row that has none. */
  readonly label: string;
  /** The type's id, as the plugin declares it, and the host's word for a canonical one (`words.ts`): empty where the row has no type. */
  readonly type: string;
  readonly typeWord: string;
  readonly kind: CredentialKind;
  readonly kindWord: string;
  readonly face: Face;
  /** One short line for a state that has something to explain, or empty. */
  readonly note: string;
  readonly attention: boolean;
  readonly usedBy: readonly UsedBy[];
  /** The credentials an issued credential reads, by input; none for any other row. */
  readonly inputs: readonly InputUse[];
  /** The issued credentials that read this credential. */
  readonly readBy: readonly ReadBy[];
  /** How the last attempt to make a lease failed, or why the host stopped asking, naming the input it is about; none when it did not fail. */
  readonly failure: FailureWords | undefined;
  readonly created: number | undefined;
  readonly updated: number | undefined;
  readonly revision: number;
  readonly issued: IssuedFacts | undefined;
  /** The plugin whose issuer makes an issued credential, by the name its manifest gives (the id where it is not a plugin the page lists). Empty for a credential that is not issued. */
  readonly issuerName: string;
  /** What a person calls the issuer of an issued credential: its plugin's title for it, else its id. Empty for a credential that is not issued. */
  readonly issuerTitle: string;
};

export type PanelTone = 'info' | 'warning' | 'error';

/** The store's state when it cannot be used, in a title and one short line, and whether it clears by itself. */
export type StorePanel = {
  readonly tone: PanelTone;
  readonly title: string;
  readonly line: string;
  /** `clears`: the host says trying again can help; `person`: it says only a person ends it; `build`: only another build does; `unknown`: the host said a word this page does not know. */
  readonly recovery: 'clears' | 'person' | 'build' | 'unknown';
  readonly reason: string;
  /** Only a reset ends it: the page offers one. */
  readonly resettable: boolean;
};

/** What a failure of a read says, and what the page does about it: nothing, for a read that was cancelled. */
export type Failure =
  | { readonly kind: 'cancelled' }
  | { readonly kind: 'store'; readonly reason: string | undefined; readonly text: string }
  | { readonly kind: 'timeout'; readonly text: string }
  | { readonly kind: 'other'; readonly text: string };

/** What a failed read of one plugin's lists says. */
export type PluginProblem = {
  readonly plugin: string;
  readonly pluginName: string;
  readonly problem: Problem;
};

/** What the host answered when it accepted a change of a binding, as the page reads it (`read.ts`): `restart` is the host's own error when the start the change asked for failed, which the store decodes. A word the page has no entry for is `unknown`. */
export type BindAnswer = {
  readonly result: 'unchanged' | 'next-start' | 'restarted' | 'unknown';
  readonly stopped: boolean;
  readonly restart: unknown;
};

/** How serious what a change came to is: the shell's own four words for a notice (`success`: it was done; `info`: nothing was changed or it is under way; `warning`: it was done, with something the person should know; `error`: it was refused). */
export type OutcomeSeverity = 'success' | 'info' | 'warning' | 'error';

/** What a change that the host answered came to, in a title and one short line: the window says it in a short confirmation (a toast) while the list and the header stay as they were. A refusal that has a sheet to say it in is said there, in the host's own words. */
export type ChangeOutcome = {
  readonly severity: OutcomeSeverity;
  readonly title: string;
  readonly line: string;
};
