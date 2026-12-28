import { isIconName, type IconName, type StatusRole } from '@omniviewdev/kit';
import type { RailV1, ShellAccent } from '@omniviewdev/runtime/ui/pages/v1';
import { failureWords } from '../plugins/loader/failure';
import type { PluginEntry } from '../plugins/loader/pluginStore';

// The window's rail, as the host decides it: which plugins have an entry, in what order, and which entry is current. Framework-free, like `pluginStore.ts`; `PluginHost` hands the shell what
// this says and the shell draws it (`ui-next/shell/Rail.tsx`). The rail is the way to every plugin that contributes. The order it holds them in is the HOST's (`railLayout.ts`: kept by the Go side, one for every
// window, changed by the person), told to the store as each entry's `place`; a plugin the host has not placed (it has not answered, or it is new to its order) follows the placed ones, in the order the plugins
// declare (`RailV1`), and nothing here depends on how the host happens to list them: a plugin's id, the order its bundles loaded in, and the order the inventory answered in.

/** The glyph of an entry whose contribution names none, or names one the host's kit does not have: the host's own glyph for a plugin (the tab's, before its page says another). */
export const DEFAULT_RAIL_ICON: IconName = 'package';

/**
 * The glyph a plugin's declared category stands for, in the one place the host says it: the manifest's `category` (free text of plugin.yaml, read case and spacing aside) names a kind of tool, and a plugin that has no image, no brand mark and
 * names no glyph of its own is drawn by the glyph of its kind and not by the generic `DEFAULT_RAIL_ICON`. A category that is not here says nothing the host can draw, and the plugin keeps the default.
 */
const CATEGORY_GLYPHS: Readonly<Record<string, IconName>> = {
  cloud: 'cloud',
  container: 'container',
  containers: 'container',
  secret: 'key-round',
  secrets: 'key-round',
  credential: 'key-round',
  credentials: 'key-round',
  database: 'database',
  databases: 'database',
  vcs: 'git-branch',
  'version-control': 'git-branch',
  'source-control': 'git-branch',
  monitoring: 'activity',
  observability: 'activity',
};

/** The glyph of a manifest's `category`, or `undefined` for a category with none (an unknown word, empty, absent). */
export function categoryGlyphOf(category: unknown): IconName | undefined {
  if (typeof category !== 'string') {
    return undefined;
  }

  const key = category.trim().toLowerCase().replaceAll(/[\s_]+/g, '-');
  return Object.hasOwn(CATEGORY_GLYPHS, key) ? CATEGORY_GLYPHS[key] : undefined;
}

/** The glyph that draws a plugin when it names none of its own: its category's, else the host's generic one. */
export const fallbackGlyphOf = (entry: { readonly categoryGlyph?: IconName | undefined }): IconName => entry.categoryGlyph ?? DEFAULT_RAIL_ICON;

export type RailEntry = {
  /** The plugin's id: what is chosen, and what the shell is told. */
  readonly id: string;
  /** The entry's accessible name and tooltip: the contribution's `rail.label`, else the plugin's name. */
  readonly label: string;
  readonly icon: IconName;
  /** The plugin's own icon: where the host serves it (`PluginDescriptor.iconUrl`). It is the entry's mark whenever it is there; `icon` is what draws while it is not, or cannot be loaded. */
  readonly image?: string | undefined;
  /** The brand the plugin is the product of (`PluginDescriptor.brand`): its mark is drawn in place of `icon` while there is no image, or it cannot be loaded. */
  readonly brand?: string | undefined;
  /** The contribution's `rail.order`, if it gave one: where the entry sits among the entries the host has not placed. */
  readonly order: number | undefined;
  /** Where the host's rail puts the plugin (`PluginEntry.place`), if it has placed it. */
  readonly place: number | undefined;
  /** The colour of the plugin's glyphs, for the places the window lists the plugin by a tile (the empty window). The rail itself draws every glyph in the icon colour. */
  readonly accent: ShellAccent | undefined;
  /** What has happened to the plugin, when it is anything but running: the badge on its icon, which is the plugin's own icon and never another in its place (a plugin that did not load is still found by its mark). */
  readonly status?: StatusRole | undefined;
  /** Only for a plugin that did not load: what the host says of it (the cause, in the host's words), which the entry's tip carries. */
  readonly problem?: string | undefined;
};

const entryOf = (entry: PluginEntry & { readonly phase: 'ready' }): RailEntry => {
  const { rail, plugin } = entry.contribution;
  const declared: RailV1 | undefined = typeof rail === 'object' ? rail : undefined;
  return {
    id: entry.id,
    label: declared?.label ?? plugin.name,
    icon: declared !== undefined && isIconName(declared.icon) ? declared.icon : fallbackGlyphOf(entry),
    ...(entry.iconUrl === undefined ? {} : { image: entry.iconUrl }),
    ...(entry.brand === undefined ? {} : { brand: entry.brand }),
    order: declared?.order,
    place: entry.place,
    accent: plugin.accent,
  };
};

const text = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/**
 * The order of the rail: the entries the host has placed, in their places; then those it has not, by the order they declare (those that gave an `order` first, lowest first), and entries that tie are told apart by
 * their name and then their id, compared as plain text so a machine's locale cannot move one. A total order over the entries: the same plugins give the same rail whatever order they are listed or loaded in.
 */
export function compareRail(a: RailEntry, b: RailEntry): number {
  if (a.place !== undefined && b.place !== undefined) {
    return a.place - b.place;
  }

  if ((a.place === undefined) !== (b.place === undefined)) {
    return a.place === undefined ? 1 : -1;
  }

  if (a.order !== undefined && b.order !== undefined && a.order !== b.order) {
    return a.order - b.order;
  }

  if ((a.order === undefined) !== (b.order === undefined)) {
    return a.order === undefined ? 1 : -1;
  }

  return text(a.label.toLowerCase(), b.label.toLowerCase()) || text(a.label, b.label) || text(a.id, b.id);
}

/**
 * The rail's entries for the plugins that contribute: one for each plugin whose interface is loaded and was admitted, in the order of the rail (`compareRail`). A plugin that is loading has none yet, and one that
 * did not load has an entry of its own kind (`failedOf`, listed with these by `listedOf`): it has nothing to show, but its failure must be found. The host's own entries would lead the list; none has a destination
 * yet (README, "The rail").
 */
export function railOf(entries: readonly PluginEntry[]): readonly RailEntry[] {
  return entries
    .filter((entry): entry is PluginEntry & { readonly phase: 'ready' } => entry.phase === 'ready')
    .map(entryOf)
    .sort(compareRail);
}

/**
 * THE RULE for the order of what plugins contribute, in one place (R2). Whatever the window lists from more than one plugin is listed in the order of the rail: the plugins that contribute first, in the order
 * the rail draws them (`railOf`: the places the host gives them, and what they declare for those it has not placed), and the others after them as they were listed. The tools of the bottom panel are handed to its model in this
 * order (`panelPluginsOf`), the providers of the command palette are registered in it (`syncProviders`) and its pages source lists the plugins in it (`pagesOf`); a list the window makes of the plugins takes
 * its order from here and from nothing else. A plugin that finishes loading late takes the place the rail gives it, whichever plugin finished first, whatever order the plugin store lists them in and
 * however long a load took: nothing is ordered by the moment a plugin arrived (two plugins that finished at nearly the same time gave a bottom panel whose tools changed places from one run to the next).
 *
 * What a kind of contribution says of itself comes before the place of its plugin where the kind has one number for all plugins (a panel tool's `order` is a place among every tool, the host's included: the
 * mock sorts on it first), and after it where it does not (a plugin's own providers, in the order it declares them). Where two plugins' contributions are equal, this order settles it.
 */
export function inRailOrder(entries: readonly PluginEntry[]): readonly PluginEntry[] {
  const places = new Map(railOf(entries).map((entry, index) => [entry.id, index]));
  const placed = entries.filter((entry) => places.has(entry.id)).sort((a, b) => (places.get(a.id) ?? 0) - (places.get(b.id) ?? 0));
  return [...placed, ...entries.filter((entry) => !places.has(entry.id))];
}

/**
 * The plugins that did not load, and the ones that stopped (a crash, a reload: `PluginStore.unload`), one entry each, in the order of the rail (`listedOf` puts them among the ones that contribute): a plugin the window cannot show must
 * still be there to find (a window with nothing saved opens empty, and a failure that only a page names would never be seen). The entry says what happened in its name and carries the cause in its
 * tip; it has no sidebar, so it is never the rail's current entry, and choosing it opens the plugin's page, which names the failure and offers the Retry where asking again can help. It is drawn as the
 * plugin's own icon with a badge on it for what happened, never as another glyph in its place: the error badge is for a fault, and a plugin that is starting again after a reload has the loader's (the
 * mock's starting plugin, ch16 S89: nothing failed). The glyph is the one of the plugin's category, else the host's own (`DEFAULT_RAIL_ICON`), for the plugin that declares no image: its contribution, which names the glyph, is what did not load.
 */
export function failedOf(entries: readonly PluginEntry[]): readonly RailEntry[] {
  return entries
    .filter((entry): entry is PluginEntry & { readonly phase: 'failed' } => entry.phase === 'failed')
    .map((entry): RailEntry => {
      const words = failureWords(entry.failure);
      return {
        id: entry.id,
        label: `${entry.name}, ${words.label}`,
        icon: fallbackGlyphOf(entry),
        ...(entry.iconUrl === undefined ? {} : { image: entry.iconUrl }),
        ...(entry.brand === undefined ? {} : { brand: entry.brand }),
        order: undefined,
        place: entry.place,
        accent: undefined,
        status: words.faulted ? 'error' : 'progress',
        problem: entry.failure.message,
      };
    })
    .sort(compareRail);
}

/**
 * Every entry the rail draws, in the order it draws them: the plugins that contribute and the ones that did not load together, each in the place the host gave it (so a plugin that is being updated, or one that
 * failed, is where the person put it and not at the end). The entries the host has not placed follow those it has, the plugins that contribute first and then the ones that did not load, as `railOf` and `failedOf`
 * list them.
 */
export function listedOf(rail: readonly RailEntry[], failed: readonly RailEntry[]): readonly RailEntry[] {
  const all = [...rail, ...failed];
  if (all.every((entry) => entry.place === undefined)) {
    return all;
  }

  // A stable sort: the entries that have no place keep the order they were given in, after the ones that have.
  return all.sort((a, b) => {
    if (a.place === undefined || b.place === undefined) {
      return a.place === b.place ? 0 : a.place === undefined ? 1 : -1;
    }

    return a.place - b.place;
  });
}

/**
 * The entry whose sidebar shows: the one the user chose, while it still has an entry; else the plugin of the tab on screen; else the first entry of the rail that the person has not taken off it, or the first of all
 * when every one is off. So a window that opens on a plugin's tab shows that plugin's sidebar, and one with no tab shows the first plugin's.
 */
export function currentRail(rail: readonly RailEntry[], chosen: string | undefined, active: string | undefined, hidden?: ReadonlySet<string>): string | undefined {
  const has = (id: string | undefined): id is string => id !== undefined && rail.some((entry) => entry.id === id);
  if (has(chosen)) {
    return chosen;
  }

  return has(active) ? active : (rail.find((entry) => hidden?.has(entry.id) !== true) ?? rail[0])?.id;
}
