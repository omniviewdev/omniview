import {
  PluginIcon,
  brandMarkOfIconName,
  type DataAttributes,
  type FacetVisual,
  type IconName,
  type KindTileTone,
  type PluginIconSize,
} from '@omniviewdev/kit';
import { createContext, useContext, useMemo, useSyncExternalStore } from 'react';
import type { HostPageProps } from '../../plugins/host/hostPages';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import { DEFAULT_RAIL_ICON, failedOf, railOf } from '../pluginRail';
import { kitGlyphOf } from '../settings/view/glyph';
import type { CredentialsSnapshot } from './store';

// The mark of a plugin on this page: what the window's rail draws for it (`shell/pluginRail.ts`: the plugin's own image where the host serves one, else the glyph and the hue its contribution names), so a plugin
// is found by the same mark in the rail, in the list, in the filter, in the detail and in the pickers. A plugin that ships no image and names no glyph is drawn by a key and not by the host's glyph for a plugin (a package, a cube: it says nothing of what the plugin
// does, and every plugin on this page keeps credentials). The page is given the plugin store (`HostPageProps.plugins`), reads the marks from it and hands them down by context; a part drawn without the page (a test of a cell) has none, and draws the key.

export type PluginMark = {
  readonly icon: IconName;
  readonly tone: KindTileTone;
  readonly image: string | undefined;
  readonly brand?: string | undefined;
};

/** The mark of a plugin that ships no image and names no glyph, of one the window does not list, and of one it lists without an interface (it is loading, or has no page): the key, in the neutral tile. It is also what an image that cannot be loaded falls back to. */
export const NO_MARK: PluginMark = { icon: 'key-round', tone: 'neutral', image: undefined };

/**
 * The mark of every plugin the window lists, as the rail draws it: the entries that contribute, and the ones that did not load; a plugin that is loading has only its icon, which the host serves whether or not the plugin runs. A plugin with no interface
 * has no entry, and is drawn by what its manifest declares (`declared`, from the host's inventory): the image the host serves for it, else the mark of the brand it names where the kit has one, else the glyph it names where the kit has that glyph, else the key.
 */
export function marksOf(
  entries: readonly PluginEntry[],
  declared: CredentialsSnapshot['declaredMarks'] = [],
): ReadonlyMap<string, PluginMark> {
  const marks = new Map<string, PluginMark>();
  for (const { id, icon, iconUrl } of declared) {
    marks.set(id, {
      ...NO_MARK,
      icon: (icon === undefined ? undefined : kitGlyphOf(icon)) ?? NO_MARK.icon,
      image: iconUrl,
      brand: brandMarkOfIconName(icon),
    });
  }

  for (const entry of entries) {
    marks.set(entry.id, { ...NO_MARK, image: entry.iconUrl, brand: entry.brand });
  }

  for (const entry of [...railOf(entries), ...failedOf(entries)]) {
    marks.set(entry.id, {
      icon:
        entry.icon === DEFAULT_RAIL_ICON && entry.accent === undefined ? NO_MARK.icon : entry.icon,
      tone: entry.accent ?? 'neutral',
      image: entry.image,
      brand: entry.brand,
    });
  }

  return marks;
}

const PluginMarks = createContext<ReadonlyMap<string, PluginMark>>(new Map());

/** What the page draws its plugins by: the provider of the marks the page read. */
export const MarksProvider = PluginMarks;

/** The marks of the window's plugins, for a place that draws several (a picker, a filter). */
export function useMarks(): ReadonlyMap<string, PluginMark> {
  return useContext(PluginMarks);
}

/** The mark of one plugin, by its id. */
export function useMark(plugin: string): PluginMark {
  return useContext(PluginMarks).get(plugin) ?? NO_MARK;
}

/** The marks of the window's plugins, read from its plugin store and from what the page read of the plugins' manifests, and kept up to date: the page's, given to `MarksProvider`. */
export function usePluginMarks(
  plugins: HostPageProps['plugins'],
  declared: CredentialsSnapshot['declaredMarks'],
): ReadonlyMap<string, PluginMark> {
  const entries = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot);
  return useMemo(() => marksOf(entries, declared), [entries, declared]);
}

/** What a filter option, a facet or a picker's option draws for the mark: the glyph in its hue, and the plugin's own image where it has one (the kit draws it only for a path on the window's own origin). */
export function visualOf(mark: PluginMark): FacetVisual {
  return {
    icon: mark.icon,
    ...(mark.tone === 'neutral' ? {} : { tone: mark.tone }),
    ...(mark.image === undefined ? {} : { image: mark.image }),
    ...(mark.brand === undefined ? {} : { brand: mark.brand }),
  };
}

type MarkProps = { readonly mark: PluginMark; readonly size: PluginIconSize } & DataAttributes;

/** The mark as the page draws it, in a box of `size`: the plugin's image, or its glyph on a tint of its hue. Decoration: the name of the plugin stands beside it. */
export function PluginMarkIcon({ mark, size, ...rest }: MarkProps) {
  return (
    <PluginIcon
      {...rest}
      src={mark.image}
      fallback={mark.icon}
      brand={mark.brand}
      tone={mark.tone}
      size={size}
      tint
    />
  );
}
