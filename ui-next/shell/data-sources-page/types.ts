// The datasources as the page reads and writes them: the shapes of the host's signals service (`backend/pkg/signals/desktop/config.go`).

export type Target = { readonly plugin: string; readonly connection: string };

export type Provider = { readonly pluginId: string; readonly name: string; readonly connections: ReadonlyArray<{ readonly connection: string; readonly name: string }> };

export type SettingField = { readonly name: string; readonly display: string; readonly help: string; readonly type: string; readonly required: boolean; readonly choices: readonly string[] };

export type Form = { readonly fields: readonly SettingField[]; readonly credentialSlots: ReadonlyArray<{ readonly name: string; readonly origins: readonly string[] }> };

export type Datasource = { readonly id: string; readonly name: string; readonly credentialSlot: string; readonly settings: ReadonlyArray<{ readonly name: string; readonly value: string }> };

export type TestResult = { readonly ok: boolean; readonly issues: ReadonlyArray<{ readonly field: string; readonly code: string }> };

export type DatasourcesClient = {
  readonly providers: () => Promise<readonly Provider[]>;
  readonly settings: (target: Target) => Promise<Form>;
  readonly list: (target: Target) => Promise<{ readonly datasources: readonly Datasource[]; readonly droppedValues: number }>;
  readonly save: (target: Target, datasource: Datasource) => Promise<void>;
  readonly remove: (target: Target, id: string) => Promise<void>;
  readonly test: (target: Target, datasource: Datasource) => Promise<TestResult>;
};
