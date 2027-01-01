import {
  LIMITS,
  readValue,
  type Condition,
  type Constraints,
  type FieldKind,
  type FieldSpec,
  type FormSchema,
  type Json,
  type Option,
  type RemoteValidation,
  type SectionSpec,
} from '../../core/fields';
import {
  HOST_SCOPE,
  type HostCategory,
  type HostCondition,
  type HostGroup,
  type HostSetting,
  type HostSnapshot,
  type SettingsScope,
} from './types';

// The adapter: what the host's settings service declares (its snapshot: categories of typed settings) written as the form model's schema, so that Settings draws each field by its kind from DECLARED data and no
// field is a hand-written form. Plain TypeScript, no React, no DOM, no host call. It is also where Settings says what it does not draw: a setting a part cannot draw is left out with its reason, never drawn as something it is
// not, and a page left with nothing to draw is not offered (a nav entry that leads to an empty page is a dead end).

/** The one host editor a generic row carries: the appearance page draws the theme choice in place. */
export const THEME_PICKER = 'host:theme-picker';
export const THEME_MODE_FIELD = 'appearance.themeMode';
export const THEME_DARK_FIELD = 'appearance.themeDark';
export const THEME_LIGHT_FIELD = 'appearance.themeLight';
/** How promptly the history is written: two choices drawn as one segmented control, whose words are tips. */
export const PROMPTNESS_FIELD = 'graphHistory.promptness';

/** A `host:` editor is drawn by the page that owns it (a slot), so the generic rows leave it out; the theme picker is drawn in its row. */
const isSlotEditor = (editor: string | undefined): boolean =>
  editor !== undefined && editor.startsWith('host:') && editor !== THEME_PICKER;

/** The id of the section a group of a page is drawn in. The page's own section (settings with no group) has the page's id. */
export const sectionId = (page: string, group: string): string => `${page}/${group}`;

export type NotDrawnReason = 'elsewhere' | 'developer' | 'type' | 'presence' | 'deprecated';

export type NotDrawn = { readonly id: string; readonly reason: NotDrawnReason };

/** One page of Settings: a category of the host, with the ids of the fields it draws, in order. */
export type SettingsPage = {
  readonly id: string;
  /** The id of the page this one is nested under: a non-empty `parent` the host declares. */
  readonly parent?: string | undefined;
  readonly order: number;
  readonly title: string;
  readonly description: string;
  readonly keywords: readonly string[];
  /** A custom page by name (`plugin:<id>` or a host slot); the rows draw below it unless `pageOnly`. */
  readonly page?: string | undefined;
  readonly pageOnly: boolean;
  /** The `host:` editors the page owns, in declared order: settings the generic rows leave out because a view of the host draws them. Absent for none. */
  readonly editors?: readonly string[] | undefined;
  /** The SDK's glyph name for the category (`LuSettings2`). The view draws it when the kit has that glyph. */
  readonly icon: string;
  readonly fields: readonly string[];
};

export type SettingsModel = {
  readonly schema: FormSchema;
  readonly pages: readonly SettingsPage[];
  /** The values the host holds, by field id: what the form starts from. A secret has none. */
  readonly initial: Readonly<Record<string, Json>>;
  /** For each secret that is drawn: whether the host holds a value. The host's fact (`Snapshot.Stored`), never inferred. */
  readonly presence: Readonly<Record<string, boolean>>;
  /** The fields whose saved change waits for a restart of the app. */
  readonly pendingRestart: readonly string[];
  readonly notDrawn: readonly NotDrawn[];
  /** Only keys the form model cannot take verbatim need a local id. Never send that local id to the provider. */
  readonly wireKeys: Readonly<Record<string, string>>;
  /** The lists that take a file or a folder from the window's dialog. */
  readonly browsable: readonly string[];
};

/** Sorts by declared order, then by label. */
const byOrder =
  <T extends { readonly order?: number | undefined }>(label: (item: T) => string) =>
  (a: T, b: T): number =>
    (a.order ?? 0) - (b.order ?? 0) || label(a).localeCompare(label(b), 'en');

/** The options of a setting as the model reads them: only a text, a number or a switch can be a value. */
function optionsOf(setting: HostSetting): readonly Option[] {
  const options: Option[] = [];
  for (const option of setting.options ?? []) {
    const { value } = option;
    if (
      typeof value === 'string' ||
      typeof value === 'boolean' ||
      (typeof value === 'number' && Number.isFinite(value))
    ) {
      options.push({
        value,
        label: option.label,
        description: option.description ?? '',
        ...(option.disabled === true ? { disabled: true } : {}),
        ...(option.group ? { group: option.group } : {}),
      });
    }
  }

  return options;
}

type Drawn = { readonly kind: FieldKind; readonly options?: readonly Option[] };

/** What kind a setting is drawn as, or `undefined` when no part of this slice can draw it. */
function drawnAs(setting: HostSetting): Drawn | undefined {
  // Check classification before reading any value-bearing metadata, including the shape of a value.
  if (setting.type === 'password') {
    return { kind: 'secret' };
  }

  if (setting.sensitive) {
    return setting.type === 'text' || setting.type === 'select' ? { kind: 'secret' } : undefined;
  }

  if (setting.type === 'multiselect') {
    // A multiple choice is drawn only with the options it chooses from, and only while its values are the options' kind of value.
    const options = optionsOf(setting);
    const scalars = (value: unknown): boolean =>
      value == null ||
      (Array.isArray(value) &&
        value.length <= LIMITS.items &&
        value.every((item: unknown) => scalar(item) !== undefined));
    return options.length > 0 && scalars(setting.value) && scalars(setting.default)
      ? { kind: 'multiselect', options }
      : undefined;
  }

  const arrayValue = Array.isArray(setting.value) || Array.isArray(setting.default);
  if (arrayValue || (setting.fileSelection?.enabled && setting.fileSelection.multiple)) {
    // The SDK's text type also carries string arrays. A path list is not one path, even when empty.
    if (setting.type !== 'text' || setting.options?.length) {
      return undefined;
    }

    for (const value of [setting.value, setting.default]) {
      if (
        value != null &&
        (!Array.isArray(value) ||
          value.length > LIMITS.items ||
          !value.every((item: unknown) => typeof item === 'string' && item.length <= LIMITS.value))
      ) {
        return undefined;
      }
    }

    return { kind: 'list' };
  }

  switch (setting.type) {
    case 'toggle':
      return { kind: 'boolean' };
    case 'color':
      return { kind: 'color' };
    case 'integer':
    case 'float':
      // The choices of a number on a slider are the named places of its scale.
      return setting.display === 'slider'
        ? { kind: 'number', options: optionsOf(setting) }
        : { kind: 'number' };
    case 'text':
    case 'select': {
      const options = optionsOf(setting);
      if (options.length > 0) {
        return { kind: 'select', options };
      }

      return setting.fileSelection?.enabled === true ? { kind: 'path' } : { kind: 'text' };
    }

    default:
      return undefined;
  }
}

const scalar = (value: unknown): string | number | boolean | undefined =>
  typeof value === 'string' ||
  typeof value === 'boolean' ||
  (typeof value === 'number' && Number.isFinite(value))
    ? value
    : undefined;

type Ref = {
  readonly id: string;
  readonly kind: FieldKind;
  /** The values a select chooses from, to tell which of them are truthy. */ readonly options?: readonly Option[];
};

/**
 * A declared condition as the form model's condition, over local ids. A leaf names a sibling setting; one that is not drawn, is a secret, or compares a value that is not a text, a number or a switch cannot be
 * evaluated, so the whole condition is left out (`undefined`) rather than guessed.
 */
function conditionOf(
  raw: HostCondition | null | undefined,
  refs: ReadonlyMap<string, Ref>,
): Condition | undefined {
  if (raw === null || raw === undefined) {
    return undefined;
  }

  for (const [key, make] of [
    ['all', (list: Condition[]) => ({ all: list })],
    ['any', (list: Condition[]) => ({ any: list })],
  ] as const) {
    const children = raw[key];
    if (children !== undefined && children.length > 0) {
      const mapped = children.map((child) => conditionOf(child, refs));
      return mapped.every((child): child is Condition => child !== undefined)
        ? make(mapped)
        : undefined;
    }
  }

  const ref = raw.setting === undefined ? undefined : refs.get(raw.setting);
  if (ref === undefined || ref.kind === 'secret') {
    return undefined;
  }

  const field = ref.id;
  if (raw.equals !== undefined && raw.equals !== null) {
    const value = scalar(raw.equals);
    return value === undefined ? undefined : { field, equals: value };
  }

  if (raw.notEquals !== undefined && raw.notEquals !== null) {
    const value = scalar(raw.notEquals);
    return value === undefined ? undefined : { field, notEquals: value };
  }

  if (raw.in !== undefined && raw.in !== null && raw.in.length > 0) {
    const values = raw.in.map(scalar);
    return values.every((value) => value !== undefined) ? { field, in: values } : undefined;
  }

  const wanted = raw.truthy !== false;
  if (ref.kind === 'boolean') {
    return { field, equals: wanted };
  }

  // A select that offers `false`, `0` or an empty text has a value that is not empty and still not truthy: it is judged by the options it offers.
  if (ref.kind === 'select' && ref.options?.some((option) => !option.value) === true) {
    const values = ref.options
      .map((option) => option.value)
      .filter((value) => Boolean(value) === wanted);
    return values.length > 0 ? { field, in: values } : !wanted;
  }

  return { field, empty: !wanted };
}

/** The condition with the sentence a disabled field says when it fails. */
const withReason = (
  condition: Condition | undefined,
  reason: string | undefined,
): Condition | undefined =>
  condition === undefined || typeof condition === 'boolean' || reason === undefined || reason === ''
    ? condition
    : { ...condition, reason };

type Spec = {
  readonly spec: FieldSpec;
  readonly group: string;
  readonly order: number;
  readonly advanced: boolean;
};

function specOf(
  id: string,
  key: string,
  setting: HostSetting,
  drawn: Drawn,
  refs: ReadonlyMap<string, Ref>,
  host: boolean,
): FieldSpec {
  const { kind } = drawn;
  const secret = kind === 'secret';
  const fallback = secret ? undefined : readValue(kind, setting.default, false);
  const editor = setting.editor === undefined || setting.editor === '' ? undefined : setting.editor;
  const paths = kind === 'path' || (kind === 'list' && setting.fileSelection?.enabled === true);
  const bounds: Constraints =
    kind === 'number'
      ? {
          ...(typeof setting.min === 'number' ? { min: setting.min } : {}),
          ...(typeof setting.max === 'number' ? { max: setting.max } : {}),
          ...(typeof setting.step === 'number' ? { step: setting.step } : {}),
        }
      : {};
  const constraints: Constraints | undefined = paths
    ? {
        pathKind: setting.fileSelection?.allowFolders ? 'directory' : 'file',
        ...(kind === 'list' ? { item: 'path' } : {}),
      }
    : kind === 'number'
      ? setting.type === 'integer'
        ? { integer: true, ...bounds }
        : Object.keys(bounds).length > 0
          ? bounds
          : undefined
      : undefined;
  // A typed value is checked by the host. A chosen one (slider, picker, other editor) is not.
  const validate: RemoteValidation | undefined =
    (kind === 'text' && editor === undefined) ||
    kind === 'path' ||
    kind === 'list' ||
    (kind === 'number' && setting.display !== 'slider')
      ? { remote: 'host' }
      : undefined;
  const visibleWhen = conditionOf(setting.visibleWhen, refs);
  const enabledWhen = withReason(conditionOf(setting.enabledWhen, refs), setting.disabledReason);
  const keywords = (setting.keywords ?? []).filter((word) => word !== '');
  const deprecated =
    setting.deprecated === undefined || setting.deprecated === '' ? undefined : setting.deprecated;

  return {
    id,
    kind,
    label: setting.label || key,
    ...(setting.description === '' ? {} : { help: setting.description }),
    ...(setting.placeholder ? { placeholder: setting.placeholder } : {}),
    ...(setting.unit ? { unit: setting.unit } : {}),
    ...(secret ? { sensitive: true } : {}),
    ...(fallback?.ok === true && fallback.value !== undefined ? { default: fallback.value } : {}),
    ...(drawn.options === undefined ? {} : { options: drawn.options }),
    ...(setting.requiresRestart === true ? { restart: host ? true : ('plugin' as const) } : {}),
    ...(validate === undefined ? {} : { validate }),
    ...(constraints === undefined ? {} : { constraints }),
    ...(visibleWhen === undefined ? {} : { visibleWhen }),
    ...(enabledWhen === undefined ? {} : { enabledWhen }),
    ...(setting.disabledReason ? { disabledReason: setting.disabledReason } : {}),
    ...(keywords.length === 0 ? {} : { keywords }),
    ...(deprecated === undefined
      ? {}
      : { notes: [{ when: true, kind: 'warning' as const, text: deprecated }] }),
    ...(setting.advanced === true ? { advanced: true } : {}),
    ...(editor === undefined ? {} : { editor }),
    ...(setting.display ? { display: setting.display } : {}),
    ...(paths || setting.display === 'mono' ? { mono: true } : {}),
  };
}

/** The sections of one page: its own (settings with no declared group) first, then each group in `order`, a nested group after its parent. A group none of whose rows is drawn is not offered. */
function sectionsOf(
  page: string,
  title: string,
  description: string,
  groups: readonly HostGroup[],
  placed: ReadonlyMap<string, readonly Spec[]>,
  refs: ReadonlyMap<string, Ref>,
): readonly SectionSpec[] {
  const known = new Map(groups.map((group) => [group.id, group] as const));
  // A group whose parent is missing, cyclic or too deep is drawn one level up rather than lost.
  const parentOf = (group: HostGroup): HostGroup | undefined => {
    const up = group.parent ? known.get(group.parent) : undefined;
    if (up === undefined || up.id === group.id) {
      return undefined;
    }

    const cyclic = (() => {
      const seen = new Set([group.id]);
      for (
        let at: HostGroup | undefined = up;
        at !== undefined;
        at = at.parent ? known.get(at.parent) : undefined
      ) {
        if (seen.has(at.id)) {
          return true;
        }

        seen.add(at.id);
      }

      return false;
    })();
    return cyclic ? undefined : up;
  };

  const out: SectionSpec[] = [];
  const own = placed.get('') ?? [];
  const specsOf = (items: readonly Spec[]): readonly FieldSpec[] =>
    items
      .toSorted(byOrder<Spec>((item) => item.spec.label ?? item.spec.id))
      .map((item) => ({ ...item.spec }));
  if (own.length > 0) {
    out.push({
      id: page,
      label: title,
      ...(description === '' ? {} : { help: description }),
      order: 0,
      depth: 0,
      fields: specsOf(own),
    });
  }

  const children = new Map<string, HostGroup[]>();
  for (const group of groups) {
    const parent = parentOf(group)?.id ?? '';
    children.set(parent, [...(children.get(parent) ?? []), group]);
  }

  const emit = (group: HostGroup, depth: 1 | 2, parent: string | undefined): boolean => {
    const items = placed.get(group.id) ?? [];
    const id = sectionId(page, group.id);
    const slot = out.length;
    out.push({ id, fields: [] });
    let any = items.length > 0;
    for (const child of (children.get(group.id) ?? []).toSorted(
      byOrder<HostGroup>((item) => item.label),
    )) {
      any = emit(child, 2, id) || any;
    }

    if (!any) {
      out.splice(slot, 1);
      return false;
    }

    const visibleWhen = conditionOf(group.visibleWhen, refs);
    out[slot] = {
      id,
      label: group.label,
      ...(group.description ? { help: group.description } : {}),
      ...(group.collapsed === true || (items.length > 0 && items.every((item) => item.advanced))
        ? { collapsed: true }
        : {}),
      ...(visibleWhen === undefined ? {} : { visibleWhen }),
      ...(parent === undefined ? {} : { parent }),
      order: group.order ?? 0,
      depth,
      fields: specsOf(items).map((field) => ({ ...field, group: group.id })),
    };
    return true;
  };

  for (const group of (children.get('') ?? []).toSorted(byOrder<HostGroup>((item) => item.label))) {
    emit(group, 1, undefined);
  }

  return out;
}

/** Host commits address category.setting. Plugin commits address the original map key, including dots. */
export function modelOf(snapshot: HostSnapshot, scope: SettingsScope = HOST_SCOPE): SettingsModel {
  const pages: SettingsPage[] = [];
  const sections: SectionSpec[] = [];
  const initial: Record<string, Json> = {};
  const presence: Record<string, boolean> = {};
  const pendingRestart: string[] = [];
  const notDrawn: NotDrawn[] = [];
  const stored = snapshot.stored;
  const host = scope.kind === 'host';
  const wireKeys: Record<string, string> = {};
  const browsable: string[] = [];
  let escaped = 0;

  const categories = Object.values(snapshot.categories).filter(
    (entry): entry is HostCategory => entry !== undefined,
  );
  for (const entry of categories.toSorted(byOrder<HostCategory>((item) => item.label || item.id))) {
    type Drawable = {
      readonly key: string;
      readonly id: string;
      readonly setting: HostSetting;
      readonly drawn: Drawn;
    };
    const drawable: Drawable[] = [];
    const owners: string[] = [];
    for (const key of Object.keys(entry.settings)) {
      const setting = entry.settings[key];
      if (setting === undefined) {
        continue;
      }

      const wireKey = host ? `${entry.id}.${key}` : key;
      if (isSlotEditor(setting.editor)) {
        notDrawn.push({ id: wireKey, reason: 'elsewhere' });
        if (setting.editor !== undefined && !owners.includes(setting.editor)) {
          owners.push(setting.editor);
        }

        continue;
      }

      if (setting.devOnly === true) {
        notDrawn.push({ id: wireKey, reason: 'developer' });
        continue;
      }

      const drawn = drawnAs(setting);
      if (drawn === undefined) {
        notDrawn.push({ id: wireKey, reason: 'type' });
        continue;
      }

      // The plugin service redacts secrets without a presence fact. Never turn that into “unset”.
      const held = stored && Object.hasOwn(stored, wireKey) ? stored[wireKey] : undefined;
      if (drawn.kind === 'secret' && typeof held !== 'boolean') {
        notDrawn.push({ id: wireKey, reason: 'presence' });
        continue;
      }

      // A deprecated setting is offered only while it is not at its default.
      if (setting.deprecated && drawn.kind !== 'secret' && sameDefault(drawn.kind, setting)) {
        notDrawn.push({ id: wireKey, reason: 'deprecated' });
        continue;
      }

      let id = wireKey;
      if (
        !host &&
        (id === '' ||
          id.startsWith('~') ||
          id.length > LIMITS.id ||
          /\p{Cc}/u.test(id) ||
          id === 'prototype' ||
          Object.hasOwn(Object.prototype, id))
      ) {
        id = `~${++escaped}`;
        wireKeys[id] = wireKey;
      }

      if (
        drawn.kind === 'list' &&
        setting.fileSelection?.enabled === true &&
        setting.fileSelection.multiple &&
        !setting.fileSelection.relative
      ) {
        browsable.push(id);
      }

      if (drawn.kind === 'secret') {
        presence[id] = held === true;
      } else {
        const value = readValue(drawn.kind, setting.value, false);
        if (value.ok && value.value !== undefined) {
          initial[id] = value.value;
        }
      }

      if (setting.pendingRestart === true) {
        pendingRestart.push(id);
      }

      drawable.push({ key, id, setting, drawn });
    }

    // Conditions name sibling settings by the id the setting has in its category.
    const refs = new Map<string, Ref>();
    for (const item of drawable) {
      const ref: Ref = {
        id: item.id,
        kind: item.drawn.kind,
        ...(item.drawn.options === undefined ? {} : { options: item.drawn.options }),
      };
      refs.set(item.key, ref);
      refs.set(item.setting.id, ref);
    }

    const placed = new Map<string, Spec[]>();
    const declared = new Set((entry.groups ?? []).map((group) => group.id));
    for (const item of drawable) {
      const group =
        item.setting.group !== undefined && declared.has(item.setting.group)
          ? item.setting.group
          : '';
      placed.set(group, [
        ...(placed.get(group) ?? []),
        {
          spec: specOf(item.id, item.key, item.setting, item.drawn, refs, host),
          group,
          order: item.setting.order ?? 0,
          advanced: item.setting.advanced === true,
        },
      ]);
    }

    const customPage = entry.page === undefined || entry.page === '' ? undefined : entry.page;
    // A page with nothing to draw is still offered when other pages nest under it: it is their group's landing page.
    if (
      drawable.length === 0 &&
      owners.length === 0 &&
      customPage === undefined &&
      !categories.some((other) => other.parent === entry.id)
    ) {
      continue;
    }

    const { description } = entry;
    const title = entry.label || entry.id;
    const made = sectionsOf(entry.id, title, description, entry.groups ?? [], placed, refs);
    const fields = made.flatMap((section) => section.fields.map((field) => field.id));
    pages.push({
      id: entry.id,
      ...(entry.parent ? { parent: entry.parent } : {}),
      order: entry.order ?? 0,
      title,
      description,
      keywords: (entry.keywords ?? []).filter((word) => word !== ''),
      ...(customPage === undefined ? {} : { page: customPage }),
      pageOnly: entry.pageOnly === true,
      ...(owners.length === 0 ? {} : { editors: owners }),
      icon: entry.icon,
      fields,
    });
    sections.push(...made);
  }

  return Object.freeze({
    schema: { id: host ? 'host-settings' : `plugin-settings/${scope.pluginId}`, sections },
    wireKeys: Object.freeze(wireKeys),
    browsable: Object.freeze(browsable),
    pages: Object.freeze(pages),
    initial: Object.freeze(initial),
    presence: Object.freeze(presence),
    pendingRestart: Object.freeze(pendingRestart),
    notDrawn: Object.freeze(notDrawn),
  });
}

function sameDefault(kind: FieldKind, setting: HostSetting): boolean {
  const value = readValue(kind, setting.value, false);
  const fallback = readValue(kind, setting.default, false);
  return value.ok && fallback.ok && JSON.stringify(value.value) === JSON.stringify(fallback.value);
}
