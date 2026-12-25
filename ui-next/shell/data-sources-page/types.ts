// The datasources as the page reads and writes them: the shapes of the host's signals service (`backend/pkg/signals/desktop/config.go`).

export type Target = { readonly plugin: string; readonly connection: string };

export type Provider = { readonly pluginId: string; readonly name: string; readonly connections: ReadonlyArray<{ readonly connection: string; readonly name: string }> };

export type SettingField = { readonly name: string; readonly display: string; readonly help: string; readonly type: string; readonly required: boolean; readonly choices: readonly string[] };

export type Form = { readonly fields: readonly SettingField[]; readonly credentialSlots: ReadonlyArray<{ readonly name: string; readonly origins: readonly string[] }> };

export type Datasource = { readonly id: string; readonly name: string; readonly credentialSlot: string; readonly settings: ReadonlyArray<{ readonly name: string; readonly value: string }> };

export type TestResult = {
  readonly ok: boolean;
  readonly issues: ReadonlyArray<{ readonly field: string; readonly code: string }>;
  /** The steps of the test (`answered`, `signedIn`, `hasData`) and what became of each. A plugin built before them says none. */
  readonly checks?: ReadonlyArray<{ readonly step: string; readonly result: string; readonly reason?: string }>;
};

/** A connection of a provider that is bound to the connection asked about, and the datasource of it that was named (empty: none). */
export type Binding = { readonly provider: { readonly pluginId: string; readonly connection: string }; readonly datasource: string; readonly values: ReadonlyArray<{ readonly name: string; readonly value: string }> };

/** Which source a person chose for a signal of a connection. */
export type Preference = { readonly signal: string; readonly source: { readonly pluginId: string; readonly connection: string }; readonly datasource: string };

/** One claim on a signal: the provider's connection that answers, and the datasource its data comes from (empty: its own). The source's connection may be left out by a provider, so a choice names the provider's. */
export type Claim = { readonly provider: { readonly pluginId: string; readonly connectionId: string }; readonly source: { readonly datasourceUid: string } };

/** A signal of a connection with the claim its reads use and every other claim on it, over every kind of subject. */
export type CatalogSignal = Claim & { readonly id: string; readonly display: string; readonly alternatives: readonly Claim[] };

export type DatasourcesClient = {
  readonly bindings: (about: Target) => Promise<readonly Binding[]>;
  readonly addBinding: (about: Target, provider: Target, datasource: string) => Promise<void>;
  readonly removeBinding: (about: Target, provider: Target, datasource: string) => Promise<void>;
  readonly preferences: (about: Target) => Promise<readonly Preference[]>;
  /** `source` null removes the choice. */
  readonly setPreference: (about: Target, signal: string, source: Target | null, datasource: string) => Promise<void>;
  readonly signals: (about: Target) => Promise<readonly CatalogSignal[]>;
  readonly providers: () => Promise<readonly Provider[]>;
  /** The names of the installed plugins that serve signals and do not run: `providers` answers only for those that do. */
  readonly notRunning: () => Promise<readonly string[]>;
  readonly settings: (target: Target) => Promise<Form>;
  readonly list: (target: Target) => Promise<{ readonly datasources: readonly Datasource[]; readonly droppedValues: number }>;
  readonly save: (target: Target, datasource: Datasource) => Promise<void>;
  readonly remove: (target: Target, id: string) => Promise<void>;
  readonly test: (target: Target, datasource: Datasource) => Promise<TestResult>;
};
