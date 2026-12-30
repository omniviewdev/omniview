import {
  PLACEMENTS,
  SETTINGS_EDITOR_V2_POINT_ID,
  SETTINGS_PAGE_V1_POINT_ID,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type { SettingsEditorV2, SettingsPageV1 } from '@omniviewdev/runtime/ui/extensions/v2';

// What a plugin's bundle may export for the Settings window (placements `settings-editor` and `settings-page`): the host reads the bundle's `extensionRegistrations`, keeps the entries of the two settings points that are well formed and within the placement's
// cap, and says what it left out. Nothing here runs a registered component: the host draws it only when a person opens the row or the page it is declared for.

/** The id a plugin gives a view: one segment, no separator of the host's slot keys. */
export const SETTINGS_VIEW_ID = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;

export type SettingsViewRegistrations = {
  readonly editors: ReadonlyMap<string, SettingsEditorV2>;
  readonly pages: ReadonlyMap<string, SettingsPageV1>;
  /** One sentence for each entry that was left out, for the plugin's author. Never a value of the entry. */
  readonly problems: readonly string[];
};

const isComponent = (value: unknown): boolean =>
  typeof value === 'function' ||
  (typeof value === 'object' &&
    value !== null &&
    typeof Reflect.get(value, '$$typeof') === 'symbol');

type Kind = 'editor' | 'page';

function readValue(registration: unknown): unknown {
  if (typeof registration !== 'object' || registration === null) {
    return undefined;
  }

  return Reflect.get(registration, 'value');
}

/** Reads the settings views of a bundle's exports. A bundle with none (the usual one) answers empty maps. */
export function admitSettingsViews(exports: unknown): SettingsViewRegistrations {
  const editors = new Map<string, SettingsEditorV2>();
  const pages = new Map<string, SettingsPageV1>();
  const problems: string[] = [];
  const empty = { editors, pages, problems };
  let list: unknown;
  try {
    list =
      typeof exports === 'object' && exports !== null
        ? Reflect.get(exports, 'extensionRegistrations')
        : undefined;
  } catch {
    return { ...empty, problems: ['extensionRegistrations could not be read.'] };
  }

  if (list === undefined) {
    return empty;
  }

  if (!Array.isArray(list)) {
    return { ...empty, problems: ['extensionRegistrations is not a list.'] };
  }

  const duplicated = new Set<string>();
  const caps: Record<Kind, number> = {
    editor: PLACEMENTS['settings-editor'].caps.contributor,
    page: PLACEMENTS['settings-page'].caps.contributor,
  };
  const seen: Record<Kind, number> = { editor: 0, page: 0 };
  for (const entry of list as unknown[]) {
    const point =
      typeof entry === 'object' && entry !== null
        ? Reflect.get(entry, 'extensionPointId')
        : undefined;
    const kind: Kind | undefined =
      point === SETTINGS_EDITOR_V2_POINT_ID
        ? 'editor'
        : point === SETTINGS_PAGE_V1_POINT_ID
          ? 'page'
          : undefined;
    if (kind === undefined) {
      continue;
    }

    const value: unknown = readValue(Reflect.get(entry as Record<string, unknown>, 'registration'));
    const version = kind === 'editor' ? 2 : 1;
    const id: unknown =
      typeof value === 'object' && value !== null ? Reflect.get(value, 'id') : undefined;
    const component: unknown =
      typeof value === 'object' && value !== null ? Reflect.get(value, kind) : undefined;
    if (
      typeof value !== 'object' ||
      value === null ||
      Reflect.get(value, 'schemaVersion') !== version
    ) {
      problems.push(
        `A settings ${kind} was left out: its schemaVersion is not ${String(version)}.`,
      );
      continue;
    }

    if (typeof id !== 'string' || !SETTINGS_VIEW_ID.test(id)) {
      problems.push(
        `A settings ${kind} was left out: its id is not a name of letters, digits, dots, dashes and underscores.`,
      );
      continue;
    }

    if (!isComponent(component)) {
      problems.push(`The settings ${kind} "${id}" was left out: it has no component.`);
      continue;
    }

    // A second registration of an id is judged before the cap: the cap is for distinct views, and two views under one id are both left out.
    const table: Map<string, unknown> = kind === 'editor' ? editors : pages;
    const key = `${kind}:${id}`;
    if (duplicated.has(key)) {
      continue;
    }

    if (table.has(id)) {
      // Two views under one id are ambiguous: neither is drawn.
      table.delete(id);
      duplicated.add(key);
      problems.push(`The settings ${kind} "${id}" was registered twice, so it was left out.`);
      continue;
    }

    seen[kind] += 1;
    if (seen[kind] > caps[kind]) {
      problems.push(
        `The settings ${kind} "${id}" was left out: a plugin may register at most ${String(caps[kind])}.`,
      );
      continue;
    }

    table.set(id, value);
  }

  return { editors, pages, problems };
}
