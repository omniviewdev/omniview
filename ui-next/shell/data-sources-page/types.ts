// The datasources as the page reads and writes them: the shapes of the host's signals service (`backend/pkg/signals/desktop/`).

export type Target = { readonly plugin: string; readonly connection: string };

export type Provider = {
  readonly pluginId: string;
  readonly name: string;
  readonly connections: ReadonlyArray<{ readonly connection: string; readonly name: string }>;
};

export type SettingField = {
  readonly name: string;
  readonly display: string;
  readonly help: string;
  readonly type: string;
  readonly required: boolean;
  readonly choices: readonly string[];
};

/** A field of the form as one product has it. */
export type SourceField = {
  readonly name: string;
  readonly required: boolean;
  readonly help: string;
  readonly example: string;
};

/** A product that a datasource can be of, in the plugin's words. */
export type SourceType = {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly icon: string;
  readonly kinds: readonly string[];
  readonly fields: readonly SourceField[];
  readonly credentialSlots: readonly string[];
  readonly signInRequired: boolean;
  /** A source of the product can be tried with a sign-in before it is saved. */
  readonly triesSignIn: boolean;
};

export type Form = {
  readonly fields: readonly SettingField[];
  readonly credentialSlots: ReadonlyArray<{
    readonly name: string;
    readonly origins: readonly string[];
  }>;
  /** None from a plugin built before products. */
  readonly types?: readonly SourceType[] | undefined;
};

export type Datasource = {
  readonly id: string;
  readonly name: string;
  readonly credentialSlot: string;
  readonly settings: ReadonlyArray<{ readonly name: string; readonly value: string }>;
  /** The product, by its id: empty where the form has none. */
  readonly type: string;
};

/** A saved sign-in by the id of its credential, or one that is typed now. */
export type SignIn =
  | { readonly credential: string }
  | {
      readonly type: string;
      readonly name: string;
      readonly material: Readonly<Record<string, string>>;
    };

export type Check = {
  readonly step: string;
  readonly result: string;
  readonly reason?: string | undefined;
  readonly milliseconds?: number | undefined;
};

export type TestResult = {
  readonly ok: boolean;
  readonly issues: ReadonlyArray<{ readonly field: string; readonly code: string }>;
  /** The steps of the test (`answered`, `signedIn`, `hasData`) and what became of each. A plugin built before them says none. */
  readonly checks?: readonly Check[] | undefined;
  /** One thing that the source says now, with its last hour. */
  readonly sample?:
    | {
        readonly name: string;
        readonly unit: string;
        readonly value: number;
        readonly points: ReadonlyArray<{ readonly time: number; readonly value: number }>;
      }
    | null
    | undefined;
  /** What the source offers for one field. */
  readonly choices?:
    | {
        readonly field: string;
        readonly choices: ReadonlyArray<{ readonly value: string; readonly name: string }>;
        readonly more: boolean;
      }
    | null
    | undefined;
};

/** A value of an input of a plugin's recipe, as a binding holds it. */
export type BindingValue = { readonly name: string; readonly value: string };

/** A connection of a provider that is bound to the connection asked about, and the datasource of it that was named (empty: all of them). */
export type Binding = {
  readonly provider: { readonly pluginId: string; readonly connection: string };
  readonly datasource: string;
  readonly values: readonly BindingValue[];
};

/** Which source a person chose for a signal of a connection. */
export type Preference = {
  readonly signal: string;
  readonly source: { readonly pluginId: string; readonly connection: string };
  readonly datasource: string;
};

/** One claim on a signal: the provider's connection that answers, and the datasource its data comes from (empty: its own). The source's connection may be left out by a provider, so a choice names the provider's. */
export type Claim = {
  readonly provider: { readonly pluginId: string; readonly connectionId: string };
  readonly source: { readonly datasourceUid: string };
  readonly kind?: string | undefined;
  /** The names of the values that a person supplies for the source to read the signal. */
  readonly inputs?: readonly string[] | null | undefined;
};

/** A signal of a connection with the claim its reads use and every other claim on it, over every kind of subject. */
export type CatalogSignal = Claim & {
  readonly id: string;
  readonly by?: string;
  readonly display: string;
  readonly alternatives: readonly Claim[];
};

/** What the host has heard of one source, from the reads and tests that were made of it. Times are microseconds, 0 for never. */
export type Health = {
  readonly pluginId: string;
  readonly connection: string;
  readonly datasource: string;
  readonly lastGood: number;
  readonly since: number;
  readonly class: string;
  /** The connections whose reads stopped. */
  readonly stopped: ReadonlyArray<{ readonly pluginId: string; readonly connection: string }>;
  readonly unansweredSince: number;
};

type Connection = { readonly pluginId: string; readonly connection: string };
/** Something a connection holds that looks like a data source. `address` is empty where a person has to type it: `inside` then says it is reached only inside the cluster, else it is not known. */
export type FoundSource = {
  readonly type: string;
  readonly name: string;
  readonly where: string;
  readonly address: string;
  readonly inside: boolean;
  /** What its plugin knows it by, and the kind of object it was found as; absent where the plugin says none. */ readonly id?:
    | string
    | undefined;
  readonly objectKind?: string | undefined;
};

/** What a connection says it holds: `more` where it holds more than are said, `hidden` how many of them a person hid. */
export type FoundAnswer = {
  readonly sources: readonly FoundSource[];
  readonly more: boolean;
  readonly hidden: number;
  /** The kinds of object that were read for this answer; none says nothing of kinds. */ readonly readKinds?:
    | readonly string[]
    | undefined;
};

/** What a connection answers when it is asked what it holds. `unserved`: its plugin looks for no sources. `unknown`: it could not say yet, which is not that there is none. */
export type Holding = FoundAnswer | 'unserved' | 'unknown';

/** What a person hides of what was found, by what it looks like and where it is. */
export type FoundObject = Pick<FoundSource, 'type' | 'where' | 'id'>;

/** What is saved of every connection: who reads what, and which source was chosen for a signal. `about` is the connection that reads. */
export type Saved = {
  readonly bindings: ReadonlyArray<Binding & { readonly about: Connection }>;
  readonly preferences: ReadonlyArray<Preference & { readonly about: Connection }>;
};
/** What a connection's catalogue says: its signals, the kinds a further source could answer (the recipes of its plugin), and the providers that could not be asked. */
export type Catalogue = {
  readonly signals: readonly CatalogSignal[];
  readonly fills: readonly string[];
  readonly failures: ReadonlyArray<{
    readonly provider: { readonly pluginId: string; readonly connectionId: string };
  }>;
};
/** An installed plugin that serves signals and does not run. */
export type Idle = { readonly plugin: string; readonly name: string };
export type DatasourcesClient = {
  readonly saved: () => Promise<Saved>;
  /** What the connection says it holds that looks like a source; nothing that it names is contacted. */
  readonly found: (target: Target) => Promise<Holding>;
  readonly hideFound: (target: Target, found: readonly FoundObject[]) => Promise<void>;
  /** Brings back what was hidden of a connection. */
  readonly showFound: (target: Target) => Promise<void>;
  /** What a built-in would refuse of a source as typed, and null for nothing: no person is asked and nothing is sent. */
  readonly refusal: (target: Target, datasource: Datasource) => Promise<TestResult | null>;
  readonly bindings: (about: Target) => Promise<readonly Binding[]>;
  /** `front` says that the person's press on the Data sources page is the share, which the page says beside it. */
  readonly addBinding: (
    about: Target,
    provider: Target,
    datasource: string,
    values?: readonly BindingValue[],
    front?: boolean,
  ) => Promise<void>;
  readonly removeBinding: (about: Target, provider: Target, datasource: string) => Promise<void>;
  /** `source` null removes the choice. */
  readonly setPreference: (
    about: Target,
    signal: string,
    source: Target | null,
    datasource: string,
  ) => Promise<void>;
  readonly catalogue: (about: Target) => Promise<Catalogue>;
  readonly providers: () => Promise<readonly Provider[]>;
  /** The installed plugins that serve signals and do not run: `providers` answers only for those that do. */
  readonly notRunning: () => Promise<readonly Idle[]>;
  /** The form of the sources that the connection keeps, and none where its plugin keeps no sources. */
  readonly settings: (target: Target) => Promise<Form | undefined>;
  readonly list: (
    target: Target,
  ) => Promise<{ readonly datasources: readonly Datasource[]; readonly droppedValues: number }>;
  readonly save: (target: Target, datasource: Datasource) => Promise<void>;
  readonly remove: (target: Target, id: string) => Promise<void>;
  readonly test: (
    target: Target,
    datasource: Datasource,
    signal?: AbortSignal,
  ) => Promise<TestResult>;
  /** Tests a source that is not saved, with a saved or a typed sign-in or with none. */
  readonly trySource: (
    target: Target,
    datasource: Datasource,
    signIn: SignIn | null,
    signal?: AbortSignal,
  ) => Promise<TestResult>;
  /** Saves a source, binds its sign-in and shares it with connections: all or none. */
  readonly setUp: (
    target: Target,
    datasource: Datasource,
    signIn: SignIn | null,
    share: ReadonlyArray<{ readonly about: Target; readonly values: readonly BindingValue[] }>,
    signal?: AbortSignal,
  ) => Promise<Datasource>;
  readonly health: () => Promise<readonly Health[]>;
  /** Calls the listener when some plugin of the host changed phase (started, stopped, was switched off); answers what stops it. */
  readonly onPlugins: (listener: () => void) => () => void;
  /** Calls the listener when the health of some source changed; answers what stops it. */
  readonly onHealth: (listener: () => void) => () => void;
  /** Calls the listener when the host puts a question to the person about some change of a datasource, and when it is over; answers what stops it. */
  readonly onQuestion: (listener: (open: boolean) => void) => () => void;
};
