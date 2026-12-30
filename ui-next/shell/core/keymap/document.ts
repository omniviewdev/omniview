import { isOwnersChord, isReservedChord, parseChord, resolveChord } from '../chords';
import { CONTEXTS, overlaps, type ActionBinding, type Context } from './keymap';
import {
  BUILTIN_SCHEMES,
  builtinScheme,
  chainFrom,
  isBuiltin,
  ROOT_SCHEME,
  type ResolvedChoice,
} from './schemes';

// The person's choices as the settings category `keymap` holds them (`internal/settings/keymap.go`, `internal/keymap/document.go`): one JSON document, version 2,
//
//   { version: 2, revision, active, schemes: [{ id, title, parent, bindings: [{ command, chords, contexts? }], actions: [accepted action chords] }] }
//
// `active` is a built-in scheme (`./schemes.ts`) or one of `schemes`; a user scheme is based on (`parent`) a built-in scheme or another user scheme. An entry of `bindings` is what the scheme chose for a host command
// over what its parent gives, and an entry with no `chords` leaves the command unbound. `actions` are the actions the person accepted a chord for, which keep the identity P4 gave them: plugin id, action id, scope and
// resource type. Plain data and pure functions: the window's store (`../../chords/bindings.ts`) reads and writes it through the host document client (`../../settings/hostDocument.ts`), which owns the `revision` and so
// is no member of what is held here.
//
// An edit while a built-in scheme is active makes a copy of it (`<title> copy`, based on it), makes the copy active and edits that: a built-in scheme is never written.

export type ActionScope = 'instance' | 'type' | 'connection' | 'plugin';

/** What identifies an action for a chord: never the target or its evidence, which are not saved. */
export type ActionIdentity = {
  readonly pluginID: string;
  readonly action: string;
  readonly scope: ActionScope;
  readonly resourceType?: string | undefined;
};

/** Every rebind of an action gets a fresh `revision`, even if its chord matches an earlier one: an editor that read an older one is told that it changed. */
export type ActionEntry = ActionIdentity & {
  readonly kind: 'action';
  readonly chord: string;
  readonly revision: string;
};

/** What a scheme chose for a host command. */
export type SchemeBinding = {
  readonly command: string;
  /** Every chord that runs the command. Empty: the command has none. */
  readonly chords: readonly string[];
  /** Where the chords run. Absent: where the command's defaults do. */
  readonly contexts?: readonly Context[];
};

export type UserScheme = {
  readonly id: string;
  readonly title: string;
  /** What it is based on: a built-in scheme or another user scheme. */
  readonly parent: string;
  readonly bindings: readonly SchemeBinding[];
  readonly actions: readonly ActionEntry[];
};

export type KeymapDocument = {
  readonly version: 2;
  /** The scheme in use: a built-in scheme's id or a user scheme's. */
  readonly active: string;
  readonly schemes: readonly UserScheme[];
};

export const EMPTY_DOCUMENT: KeymapDocument = Object.freeze({
  version: 2,
  active: ROOT_SCHEME,
  schemes: Object.freeze([]),
});

/** The command a binding of an action carries in the keymap: the row id of the action. */
export const actionCommand = ({ pluginID, action, scope, resourceType }: ActionIdentity): string =>
  `action:${JSON.stringify([pluginID, action, scope, resourceType])}`;

export const isActionCommand = (command: string): boolean => command.startsWith('action:');

/** Where an action runs: an instance action from a row or a detail page, a type action from a list, and the others from anywhere. */
export function actionContexts(scope: ActionScope): readonly Context[] {
  switch (scope) {
    case 'instance':
      return ['list', 'detail'];
    case 'type':
      return ['list'];
    case 'connection':
    case 'plugin':
      return ['global'];
  }
}

export function sameAction(left: ActionIdentity, right: ActionIdentity): boolean {
  return (
    left.pluginID === right.pluginID &&
    left.action === right.action &&
    left.scope === right.scope &&
    left.resourceType === right.resourceType
  );
}

const SCOPES: readonly string[] = ['instance', 'type', 'connection', 'plugin'];

const isScope = (value: unknown): value is ActionScope =>
  typeof value === 'string' && SCOPES.includes(value);

/** Whether an identity names an action: its plugin and id, and the resource type that an instance or a type action is of and that a connection or a plugin action has none of. */
function validIdentity(key: ActionIdentity): boolean {
  if (key.pluginID === '' || key.action === '') {
    return false;
  }

  if (key.scope === 'instance' || key.scope === 'type') {
    return key.resourceType !== undefined && key.resourceType !== '';
  }

  return key.resourceType === undefined;
}

const MAX_COMMAND = 128;
const MAX_CHORDS = 8;
const MAX_ID = 64;
const MAX_TITLE = 80;

/** Held to either platform's owners' keys at once: a chord the host keeps on both is refused wherever it was read, and one that is a person's on a Mac and a browser's elsewhere was chosen on a Mac. */
const usableChord = (chord: unknown): chord is string =>
  typeof chord === 'string' &&
  parseChord(chord) !== undefined &&
  !(isOwnersChord(chord, 'mac') && isOwnersChord(chord, 'other'));

const isContext = (value: unknown): value is Context =>
  typeof value === 'string' && (CONTEXTS as readonly string[]).includes(value);

function bindingOf(raw: unknown): SchemeBinding | undefined {
  if (raw === null || typeof raw !== 'object') {
    return undefined;
  }

  const { command, chords, contexts } = raw as Record<string, unknown>;
  if (
    typeof command !== 'string' ||
    command === '' ||
    command.length > MAX_COMMAND ||
    isActionCommand(command) ||
    !Array.isArray(chords) ||
    chords.length > MAX_CHORDS ||
    !chords.every(usableChord)
  ) {
    return undefined;
  }

  const unique = [...new Set(chords)];
  if (contexts === undefined || (Array.isArray(contexts) && contexts.length === 0)) {
    return Object.freeze({ command, chords: Object.freeze(unique) });
  }

  return Array.isArray(contexts) && contexts.every(isContext)
    ? Object.freeze({
        command,
        chords: Object.freeze(unique),
        contexts: Object.freeze([...new Set(contexts)]),
      })
    : undefined;
}

function actionOf(entry: Record<string, unknown>): ActionEntry | undefined {
  const { pluginID, action, scope, resourceType, chord, revision } = entry;
  if (
    typeof pluginID !== 'string' ||
    typeof action !== 'string' ||
    !isScope(scope) ||
    (resourceType !== undefined && typeof resourceType !== 'string')
  ) {
    return undefined;
  }

  const identity: ActionIdentity = { pluginID, action, scope, resourceType };
  if (
    !validIdentity(identity) ||
    typeof chord !== 'string' ||
    typeof revision !== 'string' ||
    revision === '' ||
    isReservedChord(chord) ||
    parseChord(chord) === undefined
  ) {
    return undefined;
  }

  return Object.freeze({
    kind: 'action',
    pluginID,
    action,
    scope,
    ...(resourceType === undefined ? {} : { resourceType }),
    chord,
    revision,
  });
}

/** The entries of a list that read, minus every one of an identity the list holds twice. */
function readList<T>(
  raw: unknown,
  read: (entry: unknown) => T | undefined,
  idOf: (entry: T) => string,
): readonly T[] {
  if (!Array.isArray(raw)) {
    return Object.freeze([]);
  }

  const kept: T[] = [];
  const held = new Map<string, number>();
  for (const item of raw as unknown[]) {
    const entry = read(item);
    if (entry !== undefined) {
      kept.push(entry);
      held.set(idOf(entry), (held.get(idOf(entry)) ?? 0) + 1);
    }
  }

  return Object.freeze(kept.filter((entry) => held.get(idOf(entry)) === 1));
}

const readBindings = (raw: unknown): readonly SchemeBinding[] =>
  readList(raw, bindingOf, (entry) => entry.command);

const readActions = (raw: unknown): readonly ActionEntry[] =>
  readList(
    raw,
    (item) =>
      item !== null &&
      typeof item === 'object' &&
      (item as Record<string, unknown>).kind === 'action'
        ? actionOf(item as Record<string, unknown>)
        : undefined,
    actionCommand,
  );

function schemeOf(raw: unknown): UserScheme | undefined {
  if (raw === null || typeof raw !== 'object') {
    return undefined;
  }

  const { id, title, parent, bindings, actions } = raw as Record<string, unknown>;
  if (
    typeof id !== 'string' ||
    id === '' ||
    id.length > MAX_ID ||
    isBuiltin(id) ||
    typeof title !== 'string' ||
    title.trim() === '' ||
    typeof parent !== 'string' ||
    !Array.isArray(bindings)
  ) {
    return undefined;
  }

  return Object.freeze({
    id,
    title,
    parent,
    bindings: readBindings(bindings),
    actions: readActions(actions),
  });
}

/**
 * Reads the document the client holds (what the host's setting says, parsed). `undefined` is a value that is no document of this version: another version, schemes that derive from one that does not exist or from
 * themselves, or an `active` that names no scheme. A scheme that is damaged is the document's damage; an entry of one that is, is left out, and so is every entry of an identity that is held twice.
 */
export function decodeDocument(value: unknown): KeymapDocument | undefined {
  if (value === null || typeof value !== 'object') {
    return undefined;
  }

  const {
    version,
    active,
    schemes: raw,
  } = value as { version?: unknown; active?: unknown; schemes?: unknown };
  if (version !== 2 || typeof active !== 'string' || !Array.isArray(raw)) {
    return undefined;
  }

  const schemes: UserScheme[] = [];
  for (const item of raw as unknown[]) {
    const scheme = schemeOf(item);
    if (scheme === undefined || schemes.some((held) => held.id === scheme.id)) {
      return undefined;
    }

    schemes.push(scheme);
  }

  const document: KeymapDocument = { version: 2, active, schemes };
  const exists = (id: string): boolean =>
    isBuiltin(id) || schemes.some((scheme) => scheme.id === id);
  if (
    !exists(active) ||
    !schemes.every((scheme) => exists(scheme.parent) && !derivesFromItself(document, scheme))
  ) {
    return undefined;
  }

  return Object.freeze(document);
}

function derivesFromItself(document: KeymapDocument, scheme: UserScheme): boolean {
  const seen = new Set<string>();
  for (
    let next: UserScheme | undefined = scheme;
    next !== undefined;
    next = document.schemes.find((candidate) => candidate.id === next?.parent)
  ) {
    if (seen.has(next.id)) {
      return true;
    }

    seen.add(next.id);
  }

  return false;
}

/** An entry of what the active scheme resolves to, for the check that no two of them take one key. */
export type Held =
  | (ResolvedChoice & { readonly kind: 'command'; readonly command: string })
  | ActionEntry;

const chordsOfHeld = (entry: Held): readonly string[] =>
  entry.kind === 'command' ? entry.chords : [entry.chord];

/**
 * What a damaged or hand-edited document never does is give a chord to whichever entry came first: entries whose chords collide (on either platform, in contexts that overlap) are all left out.
 * `contexts` says where each entry runs; the grouping by resolved chord keeps this one pass over the entries.
 */
export function withoutCollisions<E extends Held>(
  entries: readonly E[],
  contexts: (entry: E) => readonly Context[],
): readonly E[] {
  const groups = new Map<string, Array<{ readonly entry: E; readonly chord: string }>>();
  for (const entry of entries) {
    for (const chord of chordsOfHeld(entry)) {
      for (const platform of ['mac', 'other'] as const) {
        const key = `${platform}:${resolveChord(chord, platform) ?? ''}`;
        const group = groups.get(key);
        if (group === undefined) {
          groups.set(key, [{ entry, chord }]);
        } else {
          group.push({ entry, chord });
        }
      }
    }
  }

  const colliding = new Set<E>();
  for (const group of groups.values()) {
    for (let i = 0; i < group.length; i += 1) {
      for (let j = i + 1; j < group.length; j += 1) {
        const [left, right] = [group[i], group[j]];
        if (
          left.entry !== right.entry &&
          contexts(left.entry).some((a) =>
            contexts(right.entry).some((b) => overlaps(a, b, left.chord)),
          )
        ) {
          colliding.add(left.entry);
          colliding.add(right.entry);
        }
      }
    }
  }

  return colliding.size === 0 ? entries : entries.filter((entry) => !colliding.has(entry));
}

/** The chords of the accepted actions, as bindings of the keymap. */
export const actionBindingsOf = (entries: readonly Held[]): readonly ActionBinding[] =>
  entries.flatMap((entry) =>
    entry.kind === 'action'
      ? [
          {
            command: actionCommand(entry),
            chord: entry.chord,
            contexts: actionContexts(entry.scope),
          },
        ]
      : [],
  );

// The edits. Each is the document with one change, or the document itself when there is nothing to change (callers compare by identity to skip a write). A refused edit answers `undefined`.

/** A scheme id the document does not hold yet: `user-1`, `user-2`, … */
function freshId(document: KeymapDocument): string {
  for (let n = 1; ; n += 1) {
    const id = `user-${String(n)}`;
    if (!document.schemes.some((scheme) => scheme.id === id)) {
      return id;
    }
  }
}

const titleOfScheme = (document: KeymapDocument, id: string): string | undefined =>
  builtinScheme(id)?.title ?? document.schemes.find((scheme) => scheme.id === id)?.title;

const titleTaken = (document: KeymapDocument, title: string, except?: string): boolean => {
  const wanted = title.trim().toLowerCase();
  return [...BUILTIN_SCHEMES, ...document.schemes.filter((scheme) => scheme.id !== except)].some(
    (held) => held.title.trim().toLowerCase() === wanted,
  );
};

/** `wanted`, or `wanted 2`, `wanted 3`, … when another scheme has the title. */
function freshTitle(document: KeymapDocument, wanted: string): string {
  const base = wanted.trim().slice(0, MAX_TITLE);
  let title = base;
  for (let n = 2; titleTaken(document, title); n += 1) {
    title = `${base} ${String(n)}`;
  }

  return title;
}

const withScheme = (document: KeymapDocument, scheme: UserScheme): KeymapDocument => ({
  ...document,
  schemes: document.schemes.map((held) => (held.id === scheme.id ? scheme : held)),
});

/** A copy of a scheme, made the active one. A built-in scheme is copied as an empty scheme based on it; a user scheme with what it chose, and the same parent. `undefined` for an id that is no scheme. */
export function duplicateScheme(document: KeymapDocument, id: string): KeymapDocument | undefined {
  const title = titleOfScheme(document, id);
  if (title === undefined) {
    return undefined;
  }

  const source = document.schemes.find((scheme) => scheme.id === id);
  const copy: UserScheme = Object.freeze({
    id: freshId(document),
    title: freshTitle(document, `${title} copy`),
    parent: source === undefined ? id : source.parent,
    bindings: source?.bindings ?? [],
    actions: source?.actions ?? [],
  });
  return { ...document, active: copy.id, schemes: [...document.schemes, copy] };
}

/** The document in which an edit can be made: while a built-in scheme is active, a copy of it. */
export const deriveOnEdit = (document: KeymapDocument): KeymapDocument =>
  isBuiltin(document.active) ? (duplicateScheme(document, document.active) ?? document) : document;

const activeOf = (document: KeymapDocument): UserScheme =>
  document.schemes.find((scheme) => scheme.id === document.active)!;

/** Makes a scheme the active one. `undefined` for an id that is no scheme. */
export function withActive(document: KeymapDocument, id: string): KeymapDocument | undefined {
  if (id === document.active) {
    return document;
  }

  return isBuiltin(id) || document.schemes.some((scheme) => scheme.id === id)
    ? { ...document, active: id }
    : undefined;
}

/** What the active scheme chooses for a command: every chord that runs it (none leaves it unbound), and where. */
export function withChords(
  document: KeymapDocument,
  command: string,
  chords: readonly string[],
  contexts?: readonly Context[],
): KeymapDocument {
  const editable = deriveOnEdit(document);
  const scheme = activeOf(editable);
  const entry: SchemeBinding =
    contexts === undefined || contexts.length === 0
      ? { command, chords }
      : { command, chords, contexts };
  return withScheme(editable, {
    ...scheme,
    bindings: [...scheme.bindings.filter((held) => held.command !== command), entry],
  });
}

/** One chord for a command, or `null` for none. */
export const withCommand = (
  document: KeymapDocument,
  command: string,
  chord: string | null,
): KeymapDocument => withChords(document, command, chord === null ? [] : [chord]);

/** Takes the active scheme's choice for a command away: the scheme it is based on decides again. */
export function withoutCommand(document: KeymapDocument, command: string): KeymapDocument {
  if (isBuiltin(document.active)) {
    return document;
  }

  const scheme = activeOf(document);
  return scheme.bindings.some((held) => held.command === command)
    ? withScheme(document, {
        ...scheme,
        bindings: scheme.bindings.filter((held) => held.command !== command),
      })
    : document;
}

/** The active scheme's own choices and accepted actions, all of them: it gives what the scheme it is based on gives. */
export function withoutChoices(document: KeymapDocument): KeymapDocument {
  if (isBuiltin(document.active)) {
    return document;
  }

  const scheme = activeOf(document);
  return scheme.bindings.length === 0 && scheme.actions.length === 0
    ? document
    : withScheme(document, { ...scheme, bindings: [], actions: [] });
}

export function withAction(
  document: KeymapDocument,
  identity: ActionIdentity,
  chord: string,
  revision: string,
): KeymapDocument {
  const editable = deriveOnEdit(document);
  const scheme = activeOf(editable);
  const { pluginID, action, scope, resourceType } = identity;
  const entry: ActionEntry = {
    kind: 'action',
    pluginID,
    action,
    scope,
    ...(resourceType === undefined ? {} : { resourceType }),
    chord,
    revision,
  };
  return withScheme(editable, {
    ...scheme,
    actions: [...scheme.actions.filter((held) => !sameAction(held, identity)), entry],
  });
}

/** Takes an action's chord away wherever the active scheme's chain holds it, so that no scheme of the chain gives it back. */
export function withoutAction(document: KeymapDocument, identity: ActionIdentity): KeymapDocument {
  const { chain } = chainFrom(document, document.active);
  const holders = chain.filter((scheme) =>
    scheme.actions.some((held) => sameAction(held, identity)),
  );
  return holders.length === 0
    ? document
    : {
        ...document,
        schemes: document.schemes.map((scheme) =>
          holders.includes(scheme)
            ? { ...scheme, actions: scheme.actions.filter((held) => !sameAction(held, identity)) }
            : scheme,
        ),
      };
}

/** A new title for a user scheme. `undefined` when it is blank or another scheme has it. */
export function renameScheme(
  document: KeymapDocument,
  id: string,
  title: string,
): KeymapDocument | undefined {
  const scheme = document.schemes.find((held) => held.id === id);
  const trimmed = title.trim();
  if (
    scheme === undefined ||
    trimmed === '' ||
    trimmed.length > MAX_TITLE ||
    titleTaken(document, trimmed, id)
  ) {
    return undefined;
  }

  return trimmed === scheme.title ? document : withScheme(document, { ...scheme, title: trimmed });
}

/**
 * Deletes a user scheme. The schemes based on it are based on what it was based on, and keep what it gave them: its choices and actions go to each of them, below their own. The scheme in use falls back to its parent.
 * `undefined` for a built-in scheme or an id that is none.
 */
export function deleteScheme(document: KeymapDocument, id: string): KeymapDocument | undefined {
  const gone = document.schemes.find((scheme) => scheme.id === id);
  if (gone === undefined) {
    return undefined;
  }

  const schemes = document.schemes
    .filter((scheme) => scheme.id !== id)
    .map((scheme): UserScheme => {
      if (scheme.parent !== id) {
        return scheme;
      }

      return {
        ...scheme,
        parent: gone.parent,
        bindings: [
          ...scheme.bindings,
          ...gone.bindings.filter(
            (held) => !scheme.bindings.some((own) => own.command === held.command),
          ),
        ],
        actions: [
          ...scheme.actions,
          ...gone.actions.filter((held) => !scheme.actions.some((own) => sameAction(own, held))),
        ],
      };
    });
  return { ...document, active: document.active === id ? gone.parent : document.active, schemes };
}

const FORMAT = 'omniview-keymap-scheme';

/** A scheme as a file, for another machine: what it chooses over the built-in scheme it comes to, flat, and no accepted actions (those belong to the plugins installed here). `undefined` for an id that is no scheme. */
export function exportScheme(document: KeymapDocument, id: string): string | undefined {
  const title = titleOfScheme(document, id);
  if (title === undefined) {
    return undefined;
  }

  const { base, chain } = chainFrom({ ...document, active: id }, id);
  const choices = new Map<string, SchemeBinding>();
  for (const scheme of chain) {
    for (const binding of scheme.bindings) {
      if (!choices.has(binding.command)) {
        choices.set(binding.command, binding);
      }
    }
  }

  return JSON.stringify({
    format: FORMAT,
    version: 2,
    title,
    parent: base,
    bindings: [...choices.values()],
  });
}

/** Adds a scheme that `exportScheme` wrote and makes it the active one. `undefined` for a text that is no such file. */
export function importScheme(document: KeymapDocument, text: string): KeymapDocument | undefined {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return undefined;
  }

  if (parsed === null || typeof parsed !== 'object') {
    return undefined;
  }

  const { format, version, title, parent, bindings } = parsed as Record<string, unknown>;
  if (
    format !== FORMAT ||
    version !== 2 ||
    typeof title !== 'string' ||
    title.trim() === '' ||
    typeof parent !== 'string' ||
    !isBuiltin(parent) ||
    !Array.isArray(bindings)
  ) {
    return undefined;
  }

  const scheme: UserScheme = Object.freeze({
    id: freshId(document),
    title: freshTitle(document, title),
    parent,
    bindings: readBindings(bindings),
    actions: Object.freeze([]),
  });
  return { ...document, active: scheme.id, schemes: [...document.schemes, scheme] };
}
