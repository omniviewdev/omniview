import { isPlainObject } from './json';
import { keyFits, member, withinBytes } from './subject';
import type {
  ContextConnection,
  ContextIcon,
  ContextPlugin,
  ContextResource,
  ContextTone,
  TabContext,
} from './types';

// Where a tab belongs (`TabContext`): the plugin, the connection and the resource, as the host's registration says them. The model keeps what it is told, bounded, one line each and frozen, and decides nothing by it but the two things
// it must (which tabs are of one connection, `connectionGroup`; the short label of a tab, in `identity.ts`): what a plugin is called, which connection a key is, what a resource's kind is are the host's, which makes them from what the plugin
// says and what the host's own lists hold. Data from outside (a description, a saved session, a tab another window handed over) goes through `normaliseContext`, so a tab's context is the same shape wherever it came from.

/**
 * The bounds of a context. An id (a plugin's, a connection's key) is cut at 2 KiB of UTF-8, the size the route holds a connection's key in (`CONNECTION_BYTES`), and a key of the window's visual store at 4096 bytes (`SUBJECT_LIMITS.key`). A name
 * (a plugin's, a connection's, a resource's, a kind) is a line of at most 256 characters, cut with an ellipsis: a connection's name is already held to 200 by the host (`NAME_MAX`), and a resource's name is what a provider calls it.
 */
export const CONTEXT_LIMITS = Object.freeze({ id: 2048, name: 256, glyph: 64 });

const TONES: readonly ContextTone[] = Object.freeze([
  'orange',
  'green',
  'blue',
  'purple',
  'pink',
  'red',
  'teal',
]);

/** What a tab has when the host says nothing of where it belongs: one object, so a strip that holds many such tabs holds one. */
export const NO_CONTEXT: TabContext = Object.freeze({});

/** Characters no line of text holds: controls (C0, DEL, C1) and the line and paragraph separators. */
const NOT_IN_A_LINE = /[\p{Cc}\u2028\u2029]/u;

/** A name to draw: a trimmed line, cut at the bound with an ellipsis; empty for what is not text, says nothing, or is not one line. */
function nameOf(value: unknown): string {
  if (typeof value !== 'string') {
    return '';
  }

  const text = value.trim();
  if (text === '' || NOT_IN_A_LINE.test(text)) {
    return '';
  }

  return text.length > CONTEXT_LIMITS.name
    ? `${text.slice(0, CONTEXT_LIMITS.name - 1).trimEnd()}…`
    : text;
}

/** An id: a trimmed, non-empty line within its byte bound, or nothing. */
const idOf = (value: unknown): string | undefined =>
  member(value, (text) => withinBytes(text, CONTEXT_LIMITS.id));

function readIcon(input: unknown): ContextIcon | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const glyph = member(input.glyph, (text) => text.length <= CONTEXT_LIMITS.glyph);
  if (glyph === undefined) {
    return undefined;
  }

  const tone = TONES.find((hue) => hue === input.tone);
  const brand = member(input.brand, (text) => text.length <= CONTEXT_LIMITS.glyph);
  return Object.freeze({
    glyph,
    ...(tone === undefined ? {} : { tone }),
    ...(brand === undefined ? {} : { brand }),
  });
}

function readPlugin(input: unknown): ContextPlugin | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const id = idOf(input.id);
  if (id === undefined) {
    return undefined;
  }

  const icon = readIcon(input.icon);
  return Object.freeze({ id, name: nameOf(input.name), ...(icon === undefined ? {} : { icon }) });
}

function readConnection(input: unknown): ContextConnection | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const id = idOf(input.id);
  if (id === undefined) {
    return undefined;
  }

  const visual = member(input.visual, keyFits);
  return Object.freeze({
    id,
    name: nameOf(input.name),
    ...(visual === undefined ? {} : { visual }),
  });
}

function readResource(input: unknown): ContextResource | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const kind = nameOf(input.kind);
  const name = nameOf(input.name);
  return kind === '' && name === '' ? undefined : Object.freeze({ kind, name });
}

/**
 * A context as the model keeps it: the plugin (its id, name and icon), the connection (its key, name and visual key), the resource (its kind and name) and the keys of the resource's type and of the resource itself, each only when it holds what it needs (a
 * plugin and a connection need an id, a resource a kind or a name, a key a line of at most 4096 bytes), frozen, in that order. A member that is not valid costs the context that member and no more. `undefined` for what is not an object and for a context
 * that holds nothing: the face then has none.
 */
export function normaliseContext(input: unknown): TabContext | undefined {
  if (!isPlainObject(input)) {
    return undefined;
  }

  const plugin = readPlugin(input.plugin);
  const connection = readConnection(input.connection);
  const resource = readResource(input.resource);
  const resourceType = member(input.resourceType, keyFits);
  const resourceKey = member(input.resourceKey, keyFits);
  if (
    plugin === undefined &&
    connection === undefined &&
    resource === undefined &&
    resourceType === undefined &&
    resourceKey === undefined
  ) {
    return undefined;
  }

  return Object.freeze({
    ...(plugin === undefined ? {} : { plugin }),
    ...(connection === undefined ? {} : { connection }),
    ...(resource === undefined ? {} : { resource }),
    ...(resourceType === undefined ? {} : { resourceType }),
    ...(resourceKey === undefined ? {} : { resourceKey }),
  });
}

/** Whether two contexts say the same: a selector that compares them keeps its old answer, so what draws a tab's context renders only when it changed. */
export function sameContext(a: TabContext | undefined, b: TabContext | undefined): boolean {
  return (
    a === b ||
    (a?.plugin?.id === b?.plugin?.id &&
      a?.plugin?.name === b?.plugin?.name &&
      a?.plugin?.icon?.glyph === b?.plugin?.icon?.glyph &&
      a?.plugin?.icon?.tone === b?.plugin?.icon?.tone &&
      a?.plugin?.icon?.brand === b?.plugin?.icon?.brand &&
      a?.connection?.id === b?.connection?.id &&
      a?.connection?.name === b?.connection?.name &&
      a?.connection?.visual === b?.connection?.visual &&
      a?.resource?.kind === b?.resource?.kind &&
      a?.resource?.name === b?.resource?.name &&
      a?.resourceType === b?.resourceType &&
      a?.resourceKey === b?.resourceKey)
  );
}

/**
 * The key tabs of one connection share, or `undefined` for a tab read in none: what grouping or colouring tabs by connection reads. A connection's key is its plugin's own, so two plugins may use one key for two connections:
 * the group is the pair. It is text that holds no id of the window, so it is the same in every window the tabs are in.
 */
export function connectionGroup(context: TabContext): string | undefined {
  const { plugin, connection } = context;
  return plugin === undefined || connection === undefined
    ? undefined
    : JSON.stringify([plugin.id, connection.id]);
}
