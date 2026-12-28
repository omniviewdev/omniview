/** The part of an element the host needs to move the focus to it: any `HTMLElement` is one. */
export type SettingsFocusTarget = {
  tabIndex: number;
  focus(options?: { preventScroll?: boolean }): void;
};

/** A React component as this entry may name it without importing React: a function component, or an exotic one (`memo`, `lazy`, `forwardRef`), which React marks with `$$typeof`. */
export type SettingsViewComponent<P> =
  | ((props: P) => unknown)
  | { readonly $$typeof: symbol; readonly __props?: P };

// What a plugin may contribute to the Settings window (placements `settings-editor` and `settings-page`): a control for one of its own settings, or a page for one of its own categories. The plugin never receives the host's settings, another
// plugin's, or the client of the settings service: a view is given the one object of its props, and every write goes through the host's own commit (validation, apply on change, restart flags, revert baseline).

/** The `extensionRegistrations` entry a plugin's bundle exports a settings editor at. The values are the host's (`@omniviewdev/runtime/internal/extensions-v2`); an author writes the string, which `@omniviewdev/runtime/ui/extensions/v2` has no runtime export for. */
export const SETTINGS_EDITOR_V2_POINT_ID = 'omniview/settings/editor@2';
/** The `extensionRegistrations` entry a plugin's bundle exports a settings page at. */
export const SETTINGS_PAGE_V1_POINT_ID = 'omniview/settings/page@1';

/** What a plugin editor is told of the setting it draws. Never the stored value or the default of a secret; for any setting, never a default. */
export type SettingsEditorMetadataV2 = {
  readonly id: string;
  readonly label: string;
  readonly description: string;
  readonly kind: string;
  readonly options: ReadonlyArray<{
    readonly value: string | number | boolean;
    readonly label: string;
  }>;
  /** A secret: `value` is always `undefined`, and the editor may only propose a new one. */
  readonly sensitive: boolean;
  readonly requiresRestart: boolean;
};

/** The host owns the label, the help, the validation message lane, the reset marker and the focus order; the editor draws the control in the row's control column. */
export type SettingsEditorPropsV2 = {
  readonly settingId: string;
  readonly setting: SettingsEditorMetadataV2;
  /** The draft. `undefined` for a secret. */
  readonly value: unknown;
  readonly disabled: boolean;
  readonly validation?: { readonly valid: boolean; readonly message: string };
  readonly inputId: string;
  readonly labelledBy: string;
  readonly describedBy: string;
  /** Proposes a value. The host validates it and commits it (apply on change); a refusal shows in the host's message lane and the value is reverted. */
  onChange(value: unknown): void;
  /** Attach to the editable control; detach with null when it unmounts. */
  registerFocusTarget(element: SettingsFocusTarget | null): void;
};

/** A setting as a page of a plugin reads it: the value, or for a secret only whether one is stored. */
export type ScopedSettingReadV1 =
  | { readonly id: string; readonly secret: false; readonly value: unknown }
  | { readonly id: string; readonly secret: true; readonly present: boolean };

/** How a write went: the host's own commit answered. `refused` is a value the form would not take (read-only, locked, unknown kind); `invalid` the host's validation; `failed` the commit. */
export type ScopedSetResultV1 = {
  readonly status: 'applied' | 'unchanged' | 'refused' | 'invalid' | 'failed' | 'stale';
  readonly message?: string;
};

/**
 * The only settings object a plugin page is given. It is bound to the plugin and to the page's own declared settings: an id the page does not declare is refused, so no other plugin's settings and none of the host's can be read or written through it.
 * After the plugin reloads or stops every method throws `ScopedSettingsStaleError`.
 */
export type ScopedSettingsV1 = {
  readonly pluginId: string;
  /** The ids of the settings the page declares. */
  readonly ids: () => readonly string[];
  readonly get: (id: string) => ScopedSettingReadV1;
  /** Proposes a value: the host validates and commits it. For a secret this may write a new one; nothing ever reads it back. */
  readonly set: (id: string, value: unknown) => Promise<ScopedSetResultV1>;
  /** Asks the host whether a value would be accepted, without committing it. */
  readonly validate: (
    id: string,
    value: unknown,
  ) => Promise<{ readonly valid: boolean; readonly message: string }>;
  /** Calls `listener` (with nothing) after any of the page's settings changed. Returns the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
};

export type SettingsPagePropsV1 = { readonly pageId: string; readonly settings: ScopedSettingsV1 };

/** A control for the setting that declares `editor: "plugin:<id>"`. */
export type SettingsEditorV2 = {
  readonly schemaVersion: 2;
  readonly id: string;
  readonly editor: SettingsViewComponent<SettingsEditorPropsV2>;
};

/** A page for the category that declares `page: "plugin:<id>"`. The category must still declare its settings, unless it has none. */
export type SettingsPageV1 = {
  readonly schemaVersion: 1;
  readonly id: string;
  readonly page: SettingsViewComponent<SettingsPagePropsV1>;
};
