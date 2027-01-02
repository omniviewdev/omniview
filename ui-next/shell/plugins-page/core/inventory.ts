import { readIncompatibility } from '../../../plugins/loader/failure';
import { brandMarkOfIconName } from '@omniviewdev/kit';
import type { Installed, InventoryEntry } from './types';
import { readsSentence, sharesNames, sharesSentence, type TypePair } from './words';
import { compareText } from '../../core/values';

// What the page keeps of the host's inventory (`PluginManager.ListPlugins`). The inventory comes over the wire from Go, so a list that is empty may arrive as `null`; the text in it is the plugin's own (its manifest's name,
// description and author), so it is read as text and cut to what a row and a card can hold. The member that holds the text of the last error (`lastError`) is not read at all (`types.ts`).

/** How much of each member a row and a card can hold; a longer text is cut with an ellipsis, a longer list to its first members. */
export const BOUNDS = Object.freeze({
  name: 80,
  version: 40,
  description: 280,
  publisher: 80,
  license: 40,
  category: 40,
  address: 300,
  tag: 32,
  tags: 12,
  required: 80,
  capability: 24,
  capabilities: 12,
  type: 80,
  types: 12,
  asked: 1000,
  path: 1024,
});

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

/** The pairs as the host sends them, every one and whole: a sentence cuts the word it makes of a type, never the type or the list. */
function pairsOf(
  pairs:
    | ReadonlyArray<{
        readonly operation: string;
        readonly type: string;
        readonly partly?: boolean | undefined;
      }>
    | null
    | undefined,
): readonly TypePair[] {
  return (pairs ?? []).map(({ operation, type, partly }) => ({ operation, type, partly }));
}

/** What an entry reads through other plugins, each named as the inventory names it: what the host says is given, never worked out from the manifest. */
function readsOf(entry: InventoryEntry, nameOf: (id: string) => string): string {
  // Every owner is said, those that give something first: none goes unnamed for standing late in a manifest.
  const refusal = (id: string) => entry.refusedRequirements?.find((one) => one.plugin === id);
  const gives = ({
    plugin,
    pairs,
  }: {
    readonly plugin: string;
    readonly pairs: readonly unknown[] | null;
  }): number =>
    Number((pairs?.length ?? 0) > 0 && (refusal(plugin)?.code ?? 'NOT_OFFERED') === 'NOT_OFFERED');
  return [...(entry.connectionAccess ?? [])]
    .sort((a, b) => gives(b) - gives(a))
    .map(({ plugin, pairs }) => {
      const owner = bounded(plugin, BOUNDS.required);
      const refused = refusal(plugin);
      return owner === ''
        ? ''
        : readsSentence(
            nameOf(plugin),
            pairsOf(pairs),
            refused === undefined
              ? undefined
              : { code: refused.code, missing: pairsOf(refused.missing) },
          );
    })
    .filter((sentence) => sentence !== '')
    .join(' ');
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
export function installedOf(
  entry: InventoryEntry,
  nameOf: (id: string) => string = (id) => bounded(id, BOUNDS.name),
): Installed {
  const { metadata } = entry;
  const reads = readsOf(entry, nameOf);
  // Every lent type is counted and compared whole: two that begin alike are two types. Only the words that are shown are cut.
  const lends = entry.lends ?? [];
  const lent = lends.map(({ type }) => type);
  const changeable = lends.filter(({ changes }) => changes === true).map(({ type }) => type);
  const shares = lent.length === 0 ? '' : sharesSentence(lent, changeable);
  const sharesTypes = lent.length === 0 ? undefined : sharesNames(lent, changeable);
  const name = bounded(metadata.name, BOUNDS.name);
  const brand = brandMarkOfIconName(metadata.icon);
  const incompatible = readIncompatibility(entry.incompatible, entry.unfit);
  const idRefusal =
    typeof entry.idRefused?.rule === 'string'
      ? bounded(entry.idRefused.rule, BOUNDS.description)
      : '';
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
    requires: wordsOf(
      metadata.requires?.connections?.map((connection) => connection.plugin),
      BOUNDS.required,
      BOUNDS.asked,
    ),
    ...(reads === '' ? {} : { reads }),
    ...(shares === '' ? {} : { shares }),
    ...(sharesTypes === undefined ? {} : { sharesTypes }),
    capabilities: wordsOf(metadata.capabilities, BOUNDS.capability, BOUNDS.capabilities),
    declarationsKnown: entry.declarationsKnown,
    undeclaredCapabilities: wordsOf(
      entry.undeclaredCapabilities,
      BOUNDS.capability,
      BOUNDS.capabilities,
    ),
    unservedCapabilities: wordsOf(
      entry.unservedCapabilities,
      BOUNDS.capability,
      BOUNDS.capabilities,
    ),
    ...(idRefusal === '' ? {} : { idRefusal }),
    ...(incompatible === undefined ? {} : { incompatible }),
    ...(entry.fits === true ? { fits: true as const } : {}),
    ...(entry.interrupted ? { interrupted: entry.interrupted } : {}),
    ...(entry.interruptedProcess
      ? {
          interruptedProcess: {
            pid: entry.interruptedProcess.pid ?? 0,
            path: bounded(entry.interruptedProcess.path, BOUNDS.path),
          },
        }
      : {}),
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

/** The list's order: by name, compared as plain text so that a machine's locale moves no plugin, and by id when two share a name. The same order as the rail's (`compareRail`). */
export function compareInstalled(a: Installed, b: Installed): number {
  return (
    compareText(a.name.toLowerCase(), b.name.toLowerCase()) ||
    compareText(a.name, b.name) ||
    compareText(a.id, b.id)
  );
}

/** The plugins the host lists, once each (the last it sent says what the plugin is now), in the order the page draws them. What is not a list is no plugins. */
export function listOf(entries: readonly InventoryEntry[]): readonly Installed[] {
  if (!Array.isArray(entries)) {
    return [];
  }

  // An entry with no name is left out, so that it is called by its id.
  const names = new Map(
    entries.flatMap((entry) => {
      const name = bounded(entry.metadata?.name, BOUNDS.name);
      return name === '' ? [] : [[entry.id, name] as const];
    }),
  );
  const nameOf = (id: string): string => names.get(id) ?? bounded(id, BOUNDS.name);
  const byId = new Map<string, Installed>();
  for (const entry of entries) {
    if (typeof entry.id === 'string' && entry.id !== '') {
      byId.set(entry.id, installedOf(entry, nameOf));
    }
  }

  return [...byId.values()].sort(compareInstalled);
}
