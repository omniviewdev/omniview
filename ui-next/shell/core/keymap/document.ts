import { isOwnersChord, isReservedChord, parseChord, resolveChord } from '../chords';
import { overlaps, type ActionBinding, type Context } from './keymap';

// The person's choices as the settings category `keymap` holds them (`internal/settings/keymap.go`): one JSON document, `{ version, revision, bindings }`. A binding is either a host command and its chord
// (`null` for a command left without one) or an action the person accepted a chord for, which keeps the identity P4 gave it: plugin id, action id, scope and resource type. Plain data and pure functions:
// the window's store (`../../chords/bindings.ts`) reads and writes it through the host document client.

export type CommandEntry = { readonly kind: 'command'; readonly command: string; readonly chord: string | null };

export type ActionScope = 'instance' | 'type' | 'connection' | 'plugin';

/** What identifies an action for a chord: never the target or its evidence, which are not saved. */
export type ActionIdentity = {
  readonly pluginID: string;
  readonly action: string;
  readonly scope: ActionScope;
  readonly resourceType?: string | undefined;
};

/** Every rebind of an action gets a fresh `revision`, even if its chord matches an earlier one: an editor that read an older one is told that it changed. */
export type ActionEntry = ActionIdentity & { readonly kind: 'action'; readonly chord: string; readonly revision: string };

export type KeymapEntry = CommandEntry | ActionEntry;

export type KeymapDocument = {
  readonly version: 1;
  readonly revision: number;
  readonly bindings: readonly KeymapEntry[];
};

export const EMPTY_DOCUMENT: KeymapDocument = Object.freeze({ version: 1, revision: 0, bindings: Object.freeze([]) });

/** The most the host takes of the document. */
export const DOCUMENT_LIMIT = 256 << 10;

/** The command a binding of an action carries in the keymap: the row id of the action. */
export const actionCommand = ({ pluginID, action, scope, resourceType }: ActionIdentity): string => `action:${JSON.stringify([pluginID, action, scope, resourceType])}`;

export const isActionCommand = (command: string): boolean => command.startsWith('action:');

/** Where an action runs: an instance action from a row or a detail page, a type action from a list, and the others from anywhere. */
export function actionContexts(scope: ActionScope): readonly Context[] {
  switch (scope) {
    case 'instance': return ['list', 'detail'];
    case 'type': return ['list'];
    case 'connection':
    case 'plugin': return ['global'];
  }
}

export function sameAction(left: ActionIdentity, right: ActionIdentity): boolean {
  return left.pluginID === right.pluginID && left.action === right.action && left.scope === right.scope && left.resourceType === right.resourceType;
}

function validIdentity(key: ActionIdentity): boolean {
  if (typeof key.pluginID !== 'string' || key.pluginID === '' || typeof key.action !== 'string' || key.action === '') {
    return false;
  }

  if (key.scope === 'instance' || key.scope === 'type') {
    return typeof key.resourceType === 'string' && key.resourceType !== '';
  }

  return (key.scope === 'plugin' || key.scope === 'connection') && key.resourceType === undefined;
}

const MAX_COMMAND = 128;

function entryOf(raw: unknown): KeymapEntry | undefined {
  if (raw === null || typeof raw !== 'object') {
    return undefined;
  }

  const entry = raw as Record<string, unknown>;
  if (entry.kind === 'command') {
    const { command, chord } = entry;
    if (typeof command !== 'string' || command === '' || command.length > MAX_COMMAND || isActionCommand(command)) {
      return undefined;
    }

    if (chord === null) {
      return Object.freeze({ kind: 'command', command, chord: null });
    }

    // Held to either platform's owners' keys at once: a chord the host keeps on both is refused wherever it was read, and one that is a person's on a Mac and a browser's elsewhere was chosen on a Mac.
    return typeof chord === 'string' && parseChord(chord) !== undefined && !(isOwnersChord(chord, 'mac') && isOwnersChord(chord, 'other')) ? Object.freeze({ kind: 'command', command, chord }) : undefined;
  }

  if (entry.kind === 'action') {
    const { pluginID, action, scope, resourceType, chord, revision } = entry as { [key: string]: never };
    const identity = { pluginID, action, scope, resourceType } as ActionIdentity;
    if (!validIdentity(identity) || typeof chord !== 'string' || typeof revision !== 'string' || revision === '' || isReservedChord(chord) || parseChord(chord) === undefined) {
      return undefined;
    }

    return Object.freeze({ kind: 'action', pluginID, action, scope, ...(resourceType === undefined ? {} : { resourceType }), chord, revision });
  }

  return undefined;
}

const idOf = (entry: KeymapEntry): string => (entry.kind === 'command' ? `command:${entry.command}` : actionCommand(entry));

/** Reads the setting's text. `undefined` is a text that is no document of this version. An entry that is damaged is left out, and so is every entry of an identity that is held twice. */
export function decodeDocument(text: unknown): KeymapDocument | undefined {
  if (typeof text !== 'string') {
    return undefined;
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch (error) {
    if (error instanceof SyntaxError) {
      return undefined;
    }

    throw error;
  }

  if (value === null || typeof value !== 'object') {
    return undefined;
  }

  const { version, revision, bindings } = value as { version?: unknown; revision?: unknown; bindings?: unknown };
  if (version !== 1 || typeof revision !== 'number' || !Number.isSafeInteger(revision) || revision < 0 || !Array.isArray(bindings)) {
    return undefined;
  }

  const kept: KeymapEntry[] = [];
  const held = new Map<string, number>();
  for (const raw of bindings as unknown[]) {
    const entry = entryOf(raw);
    if (entry !== undefined) {
      kept.push(entry);
      held.set(idOf(entry), (held.get(idOf(entry)) ?? 0) + 1);
    }
  }

  return Object.freeze({ version: 1, revision, bindings: Object.freeze(kept.filter((entry) => held.get(idOf(entry)) === 1)) });
}

export function encodeDocument(document: KeymapDocument): string {
  return JSON.stringify({ version: 1, revision: document.revision, bindings: document.bindings });
}

/**
 * What a damaged or hand-edited document never does is give a chord to whichever entry came first: entries whose chords collide (on either platform, in contexts that overlap) are all left out.
 * `contexts` says where each entry runs; the grouping by resolved chord keeps this one pass over the entries.
 */
export function withoutCollisions(entries: readonly KeymapEntry[], contexts: (entry: KeymapEntry) => readonly Context[]): readonly KeymapEntry[] {
  const groups = new Map<string, KeymapEntry[]>();
  for (const entry of entries) {
    if (entry.chord === null) {
      continue;
    }

    for (const platform of ['mac', 'other'] as const) {
      const key = `${platform}:${resolveChord(entry.chord, platform) ?? ''}`;
      const group = groups.get(key);
      if (group === undefined) {
        groups.set(key, [entry]);
      } else {
        group.push(entry);
      }
    }
  }

  const colliding = new Set<KeymapEntry>();
  for (const group of groups.values()) {
    for (let i = 0; i < group.length; i += 1) {
      for (let j = i + 1; j < group.length; j += 1) {
        const [left, right] = [group[i]!, group[j]!];
        if (contexts(left).some((a) => contexts(right).some((b) => overlaps(a, b, left.chord ?? '')))) {
          colliding.add(left);
          colliding.add(right);
        }
      }
    }
  }

  return colliding.size === 0 ? entries : entries.filter((entry) => !colliding.has(entry));
}

/** The chords of the accepted actions, as bindings of the keymap. */
export const actionBindingsOf = (entries: readonly KeymapEntry[]): readonly ActionBinding[] =>
  entries.flatMap((entry) => (entry.kind === 'action' ? [{ command: actionCommand(entry), chord: entry.chord, contexts: actionContexts(entry.scope) }] : []));

/** What a person chose for host commands, as the keymap takes it. */
export const commandChoicesOf = (entries: readonly KeymapEntry[]): ReadonlyMap<string, string | null> =>
  new Map(entries.flatMap((entry): Array<[string, string | null]> => (entry.kind === 'command' ? [[entry.command, entry.chord]] : [])));

export function withCommand(document: KeymapDocument, command: string, chord: string | null): KeymapDocument {
  const rest = document.bindings.filter((entry) => !(entry.kind === 'command' && entry.command === command));
  return { ...document, bindings: [...rest, { kind: 'command', command, chord }] };
}

export const withoutCommand = (document: KeymapDocument, command: string): KeymapDocument =>
  ({ ...document, bindings: document.bindings.filter((entry) => !(entry.kind === 'command' && entry.command === command)) });

export function withAction(document: KeymapDocument, identity: ActionIdentity, chord: string, revision: string): KeymapDocument {
  const rest = document.bindings.filter((entry) => !(entry.kind === 'action' && sameAction(entry, identity)));
  const { pluginID, action, scope, resourceType } = identity;
  return { ...document, bindings: [...rest, { kind: 'action', pluginID, action, scope, ...(resourceType === undefined ? {} : { resourceType }), chord, revision }] };
}

export const withoutAction = (document: KeymapDocument, identity: ActionIdentity): KeymapDocument =>
  ({ ...document, bindings: document.bindings.filter((entry) => !(entry.kind === 'action' && sameAction(entry, identity))) });
