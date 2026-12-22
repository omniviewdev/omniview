import { brandMarkOfIconName } from '@omniviewdev/kit';
import type { Installed, InventoryEntry } from './types';

// What the page keeps of the host's inventory (`PluginManager.ListPlugins`). The inventory comes over the wire from Go, so a list that is empty may arrive as `null`; the text in it is the plugin's own (its manifest's name,
// description and author), so it is read as text and cut to what a row and a card can hold. The member that holds the text of the last error (`lastError`) is not read at all (`types.ts`).

/** How much of each member a row and a card can hold; a longer text is cut with an ellipsis, a longer list to its first members. */
export const BOUNDS = Object.freeze({ name: 80, version: 40, description: 280, publisher: 80, license: 40, category: 40, address: 300, tag: 32, tags: 12, required: 80, requires: 12, capability: 24, capabilities: 12 });

/** `text` as a trimmed line of at most `max` characters, with an ellipsis where it was cut; empty for what is not text. */
function bounded(text: unknown, max: number): string {
  if (typeof text !== 'string') {
    return '';
  }

  const line = text.trim();
  return line.length <= max ? line : `${line.slice(0, max - 1).trimEnd()}…`;
}

/** The words of a list that are text, bounded, without blanks and repeats, at most `count` of them: a list Go sent as `null` is empty. */
function wordsOf(list: unknown, max: number, count: number): readonly string[] {
  if (!Array.isArray(list)) {
    return [];
  }

  const words: string[] = [];
  for (const item of list as readonly unknown[]) {
    const word = bounded(item, max);
    if (word !== '' && !words.includes(word)) {
      words.push(word);
    }

    if (words.length === count) {
      break;
    }
  }

  return words;
}

/** A public web address from a manifest, or no link. Never turn a relative path or truncated value into a URL. */
export function pluginWebAddress(text: unknown): string {
  if (typeof text !== 'string') {
    return '';
  }

  const address = text.trim();
  if (address.length > BOUNDS.address || /\s/.test(address)) {
    return '';
  }

  const absolute = /^https?:\/\//i.test(address);
  if (!absolute && !/^[a-z0-9-]+(?:\.[a-z0-9-]+)+(?:[/?#]|$)/i.test(address)) {
    return '';
  }

  try {
    const url = new URL(absolute ? address : `https://${address}`);
    return url.username === '' && url.password === '' ? url.href : '';
  } catch {
    return '';
  }
}

/** One inventory entry as the page keeps it. */
export function installedOf(entry: InventoryEntry): Installed {
  const { metadata } = entry;
  const name = bounded(metadata.name, BOUNDS.name);
  const brand = brandMarkOfIconName(metadata.icon);
  const idRefusal = typeof entry.idRefused?.rule === 'string' ? bounded(entry.idRefused.rule, BOUNDS.description) : '';
  return {
    id: entry.id,
    name: name === '' ? entry.id : name,
    version: bounded(metadata.version, BOUNDS.version),
    versionIdentity: metadata.version,
    revision: entry.revision,
    installedAt: entry.installedAt ?? '',
    archiveProvenance: entry.archiveProvenance,
    description: bounded(metadata.description, BOUNDS.description),
    publisher: bounded(metadata.author?.name, BOUNDS.publisher),
    license: bounded(metadata.license, BOUNDS.license),
    category: bounded(metadata.category, BOUNDS.category),
    repository: pluginWebAddress(metadata.repository),
    website: pluginWebAddress(metadata.website),
    tags: wordsOf(metadata.tags, BOUNDS.tag, BOUNDS.tags),
    requires: wordsOf(metadata.requires?.connections?.map((connection) => connection.plugin), BOUNDS.required, BOUNDS.requires),
    capabilities: wordsOf(metadata.capabilities, BOUNDS.capability, BOUNDS.capabilities),
    declarationsKnown: entry.declarationsKnown,
    undeclaredCapabilities: wordsOf(entry.undeclaredCapabilities, BOUNDS.capability, BOUNDS.capabilities),
    ...(idRefusal === '' ? {} : { idRefusal }),
    iconUrl: typeof entry.iconUrl === 'string' ? entry.iconUrl : '',
    ...(brand === undefined ? {} : { brand }),
    hasSettings: entry.capabilities?.includes('settings') === true,
    builtin: entry.origin === 'builtin',
    enabled: entry.enabled,
    devMode: entry.devMode,
    releaseChannel: entry.releaseChannel,
    phase: entry.phase,
  };
}

const text = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** The list's order: by name, compared as plain text so that a machine's locale moves no plugin, and by id when two share a name. The same order as the rail's (`compareRail`). */
export function compareInstalled(a: Installed, b: Installed): number {
  return text(a.name.toLowerCase(), b.name.toLowerCase()) || text(a.name, b.name) || text(a.id, b.id);
}

/** The plugins the host lists, once each (the last it sent says what the plugin is now), in the order the page draws them. What is not a list is no plugins. */
export function listOf(entries: readonly InventoryEntry[]): readonly Installed[] {
  if (!Array.isArray(entries)) {
    return [];
  }

  const byId = new Map<string, Installed>();
  for (const entry of entries) {
    if (typeof entry.id === 'string' && entry.id !== '') {
      byId.set(entry.id, installedOf(entry));
    }
  }

  return [...byId.values()].sort(compareInstalled);
}
