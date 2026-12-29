// What the host's settings service answers, as far as Settings reads it (`backend/pkg/settings/service.go`: `GetSnapshot`, `Validate`, `Commit`; the SDK's `settings` package: `Category`, `Setting`). Structural
// types, not the generated classes: the model below is plain TypeScript over plain data, so a test builds a snapshot as an object and the generated classes satisfy these as they are.

/** The SDK's setting types (`settings.SettingType`), as the wire says them: `text`, `select`, `multiselect`, `integer`, `float`, `toggle`, `color`, `datetime`, `password`. A type this build does not know is read as it is. */
export type HostSettingType = string;

export type HostOption = {
  readonly value: unknown;
  readonly label: string;
  readonly description?: string | undefined;
  /** Shown but not choosable. */
  readonly disabled?: boolean | undefined;
  /** An optgroup label. */
  readonly group?: string | undefined;
};

/** A predicate over sibling setting values (`settings.Condition`): a leaf (`setting` and at most one operator) or a combinator (`all`, `any`). A leaf with no operator tests that the setting is truthy. The host drops any condition that names a secret setting. */
export type HostCondition = {
  readonly setting?: string | undefined;
  readonly equals?: unknown;
  readonly notEquals?: unknown;
  readonly in?: readonly unknown[] | undefined;
  readonly truthy?: boolean | null | undefined;
  readonly all?: readonly HostCondition[] | undefined;
  readonly any?: readonly HostCondition[] | undefined;
};

/** A titled section of a page (`settings.Group`), in declared order. */
export type HostGroup = {
  readonly id: string;
  readonly label: string;
  readonly description?: string | undefined;
  /** An enclosing group of the same page (nesting depth is at most 2). */
  readonly parent?: string | undefined;
  readonly collapsed?: boolean | undefined;
  readonly order?: number | undefined;
  readonly visibleWhen?: HostCondition | null | undefined;
};

export type HostFileSelection = {
  readonly enabled: boolean;
  readonly allowFolders: boolean;
  readonly extensions?: readonly string[] | null | undefined;
  readonly multiple: boolean;
  readonly relative: boolean;
};

export type HostSetting = {
  readonly id: string;
  readonly label: string;
  readonly description: string;
  readonly type: HostSettingType;
  /** The value in effect. Sensitive values are redacted; the adapter must not read them. */
  readonly value?: unknown;
  /** Also redacted for a sensitive setting. */
  readonly default?: unknown;
  readonly options?: readonly HostOption[] | null | undefined;
  readonly fileSelection?: HostFileSelection | null | undefined;
  readonly sensitive?: boolean | undefined;
  readonly devOnly?: boolean | undefined;
  readonly requiresRestart?: boolean | undefined;
  readonly pendingRestart?: boolean | undefined;
  readonly connectionOverridable?: boolean | undefined;
  /** The subsystems that react when this setting changes. */
  readonly effects?: readonly string[] | null | undefined;
  /** The id of a group of the same category; absent places the setting at the page top. */
  readonly group?: string | undefined;
  /** Ascending within its group; ties sort by label. */
  readonly order?: number | undefined;
  /** A rendering hint: `segmented`, `slider`, `radio`, `textarea`, `list`, `color`, `mono`. One this build does not know is read as it is. */
  readonly display?: string | undefined;
  /** A custom editor: `plugin:<id>` or a host slot name. */
  readonly editor?: string | undefined;
  readonly placeholder?: string | undefined;
  readonly unit?: string | undefined;
  readonly min?: number | null | undefined;
  readonly max?: number | null | undefined;
  readonly step?: number | null | undefined;
  readonly keywords?: readonly string[] | null | undefined;
  readonly visibleWhen?: HostCondition | null | undefined;
  readonly enabledWhen?: HostCondition | null | undefined;
  readonly disabledReason?: string | undefined;
  readonly advanced?: boolean | undefined;
  /** A message; the row is hidden unless the value differs from the default. */
  readonly deprecated?: string | undefined;
};

export type HostCategory = {
  readonly id: string;
  readonly label: string;
  readonly description: string;
  /** A glyph name of the SDK (`LuSettings2`): the view draws it when the kit has the glyph, and none when it has not. */
  readonly icon: string;
  readonly settings: Readonly<Record<string, HostSetting | undefined>>;
  /** The id of the parent page: a non-empty value makes this a child page. Sorting is the reader's: pages sort by `order`, then label. */
  readonly parent?: string | undefined;
  readonly order?: number | undefined;
  readonly keywords?: readonly string[] | null | undefined;
  /** The titled sections of the page, in declared order. */
  readonly groups?: readonly HostGroup[] | null | undefined;
  /** A custom page (`plugin:<id>` or a host slot name); the rows draw below it unless `pageOnly`. */
  readonly page?: string | undefined;
  readonly pageOnly?: boolean | undefined;
};

/** A plugin's setting keys belong to that provider, not to a host category. */
export type SettingsScope =
  | { readonly kind: 'host' }
  | { readonly kind: 'plugin'; readonly pluginId: string };
export const HOST_SCOPE = { kind: 'host' } as const;

/**
 * What the host says when settings changed (the event `settings/changed`, `backend/pkg/settings` `Change`): a commit of the host's settings, with the ids of the categories it wrote to, or a change of one plugin's settings, which are
 * no host category's and name none. A change of a connection's settings is not a setting of the window's and is left out. A reader follows the categories it reads and no others (`touches`).
 */
export type SettingsChange =
  | { readonly kind: 'host'; readonly categories: readonly string[] }
  | { readonly kind: 'plugin'; readonly pluginId: string };

/** Whether a change is a commit of the host's settings that wrote to one of `categories`. */
export function touches(change: SettingsChange, ...categories: readonly string[]): boolean {
  return change.kind === 'host' && categories.some((id) => change.categories.includes(id));
}

/** Display metadata for an installed plugin whose backend has a settings provider: `icon` is the SDK's glyph name, `iconUrl` where the host serves the image the plugin ships (absent when it ships none). */
export type SettingsPlugin = {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly icon: string;
  readonly iconUrl?: string | undefined;
  /** Names this load of the plugin: the host's per-load token, the installed revision and version. A view of the plugin is valid only for the load it was imported from, so a changed value is a reload, an update or a stop and start (epoch fencing). */
  readonly generation?: string | undefined;
};

export type HostSnapshot = {
  readonly categories: Readonly<Record<string, HostCategory | undefined>>;
  /** Presence facts keyed by commit id. The plugin controller currently supplies none. */
  readonly stored?: Readonly<Record<string, boolean | undefined>> | undefined;
};

/** What the host answers to a check of one value (`settings.ValidationResult`): `message` is "safe to show in settings forms". */
export type HostValidation = {
  readonly valid: boolean;
  readonly code?: string | undefined;
  readonly message?: string | undefined;
};

/** What the host answers to a commit (`CommitResult`): the snapshot after it, and whether the live effect took (`applied`, `uncertain`). */
export type HostCommit = {
  readonly snapshot: HostSnapshot;
  readonly applied: boolean;
  readonly uncertain: boolean;
  readonly message: string;
};

/** The host's settings service as Settings needs it: a seam, so that a test and the probe's fixture answer from memory. The production one is `runtime.ts`. */
/** What came of asking the person for a path of a list setting (`backend/pkg/settings/pick.go`: `PickOutcome`). */
export type PickOutcome =
  | 'added'
  | 'saved'
  | 'there'
  | 'cancelled'
  | 'failed'
  | 'busy'
  | 'unavailable';

export type SettingsClient = {
  /** Adds a file or a folder that the person chooses in the window's native dialog to a list setting. Absent: the window has no such dialog. */
  readonly browse?: ((scope: SettingsScope, id: string) => Promise<PickOutcome>) | undefined;
  readonly snapshot: (scope: SettingsScope) => Promise<HostSnapshot>;
  readonly validate: (scope: SettingsScope, id: string, value: unknown) => Promise<HostValidation>;
  readonly commit: (
    scope: SettingsScope,
    values: Readonly<Record<string, unknown>>,
  ) => Promise<HostCommit>;
  readonly inventory: () => Promise<readonly SettingsPlugin[]>;
  readonly onInventoryChanged: (listener: () => void) => () => void;
  readonly onChanged: (listener: (change: SettingsChange) => void) => () => void;
  /** Listens for the page's events connection coming back after it dropped (server mode: nothing that was told while it was down is replayed). Absent where there is no such connection. Answers the function that stops it. */
  readonly onReconnect?: ((listener: () => void) => () => void) | undefined;
};

/** What the host's window service says of the Settings window (`backend/window/types.go`: `SettingsState`): the request to show it (a new `requestId` for each new target) and whether it is shown. */
export type SettingsRequest = {
  readonly requestId: number;
  readonly target: string;
  readonly visible: boolean;
};

/** The host's window service as the Settings window uses it: what it was last asked, the event of each request and each show or hide, saying that a request is drawn, and hiding it (the window is kept, `HideSettings`). */
export type SettingsWindowClient = {
  readonly state: () => Promise<SettingsRequest>;
  readonly onState: (listener: (request: SettingsRequest) => void) => () => void;
  readonly hide: () => Promise<void>;
  /**
   * Says that the page has drawn the request `requestId` (`SettingsRendered`). The host shows its window only then, or when a short grace has passed, so that the window never shows the page it held before. Absent where no
   * window waits for it: a browser.
   */
  readonly rendered?: ((requestId: number) => Promise<void>) | undefined;
  /** Asks the main window to open a page of the workspace. */
  readonly openPage?: ((page: 'themes' | 'resource-visuals') => void) | undefined;
  /** Tells the host what the window holds unsaved (`SetUnsaved`): it asks before a quit loses it. Absent: a browser, where nothing asks. */
  readonly unsaved?:
    | ((
        drafts: ReadonlyArray<{
          readonly id: string;
          readonly title: string;
          readonly plugin: string;
        }>,
      ) => Promise<unknown>)
    | undefined;
};
