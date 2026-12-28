import jetbrains from '../../../../internal/keymap/schemes/jetbrains.json';
import macos from '../../../../internal/keymap/schemes/macos.json';
import omniview from '../../../../internal/keymap/schemes/omniview.json';
import vscode from '../../../../internal/keymap/schemes/vscode.json';
import type { Platform } from '../chords';
import type { ActionEntry, KeymapDocument, UserScheme } from './document';
import type { Context, DefaultRow } from './keymap';

// The schemes of the keymap. A BUILT-IN scheme is a file, `internal/keymap/schemes/<id>.json`, that Go embeds for the native menu and the window imports here: the root (`omniview`) holds every row, a child holds
// only what differs from its parent. A command that a scheme has rows for takes all of that scheme's rows for it and none of its ancestors'; a command it lists in `unbound` has no chord at all (`internal/keymap/schemes.go`
// is the reading this mirrors). A USER scheme is an entry of the person's document (`./document.ts`) over a built-in scheme or another user scheme: for a command, the nearest scheme of the chain that has an entry
// for it decides, and an entry with no chords leaves the command unbound. Plain data and pure functions.

type BuiltinFile = {
  readonly id: string;
  readonly title: string;
  readonly parent?: string;
  readonly commands?: Readonly<Record<string, string>>;
  readonly folders?: Readonly<Record<string, string>>;
  readonly bindings: readonly DefaultRow[];
  readonly unbound?: readonly string[];
};

export type BuiltinScheme = {
  readonly id: string;
  readonly title: string;
  readonly parent: string | undefined;
  readonly commands: Readonly<Record<string, string>>;
  readonly folders: Readonly<Record<string, string>>;
  readonly bindings: readonly DefaultRow[];
  readonly unbound: ReadonlySet<string>;
};

/** The scheme every other one derives from, and the one the window answers when nothing else is chosen. */
export const ROOT_SCHEME = 'omniview';

const builtinOf = (file: BuiltinFile): BuiltinScheme =>
  Object.freeze({
    id: file.id,
    title: file.title,
    parent: file.parent,
    commands: file.commands ?? {},
    folders: file.folders ?? {},
    bindings: file.bindings,
    unbound: new Set(file.unbound ?? []),
  });

/** The built-in schemes in the order a page lists them, the root first. */
export const BUILTIN_SCHEMES: readonly BuiltinScheme[] = Object.freeze(
  [omniview, macos, vscode, jetbrains].map((file) => builtinOf(file as unknown as BuiltinFile)),
);

const BUILTIN = new Map(BUILTIN_SCHEMES.map((scheme) => [scheme.id, scheme]));

export const isBuiltin = (id: string): boolean => BUILTIN.has(id);

export const builtinScheme = (id: string): BuiltinScheme | undefined => BUILTIN.get(id);

/** The scheme followed by its ancestors, the root last. */
function chainOf(id: string): readonly BuiltinScheme[] {
  const chain: BuiltinScheme[] = [];
  for (
    let next = BUILTIN.get(id);
    next !== undefined;
    next = next.parent === undefined ? undefined : BUILTIN.get(next.parent)
  ) {
    chain.push(next);
  }

  return chain;
}

const ROWS = new Map<
  string,
  { readonly rows: readonly DefaultRow[]; readonly owners: ReadonlyMap<string, string> }
>();

/**
 * The effective rows of a built-in scheme: for each command, the rows of the nearest scheme of its chain that binds or unbinds it, in the root's order with the commands a child adds after them. `owners` says which scheme
 * decided each command (an unbound command has an owner and no rows).
 */
function resolved(id: string): {
  readonly rows: readonly DefaultRow[];
  readonly owners: ReadonlyMap<string, string>;
} {
  let held = ROWS.get(id);
  if (held === undefined) {
    const chain = chainOf(id);
    const owner = new Map<string, number>();
    const order: string[] = [];
    for (let i = chain.length - 1; i >= 0; i -= 1) {
      const link = chain[i];
      for (const row of link.bindings) {
        if (!owner.has(row.command)) {
          order.push(row.command);
        }

        owner.set(row.command, i);
      }

      for (const command of link.unbound) {
        owner.set(command, i);
      }
    }

    const rows = order.flatMap((command) =>
      chain[owner.get(command) ?? 0].bindings.filter((row) => row.command === command),
    );
    held = {
      rows: Object.freeze(rows),
      owners: new Map([...owner].map(([command, index]) => [command, chain[index].id])),
    };
    ROWS.set(id, held);
  }

  return held;
}

/** The effective rows of a built-in scheme. An id that names none has no rows. */
export const builtinRows = (id: string): readonly DefaultRow[] => resolved(id).rows;

/** What each command of a built-in scheme is called: the commands of its whole chain. */
export function builtinTitles(id: string): Readonly<Record<string, string>> {
  const titles: Record<string, string> = {};
  for (const link of [...chainOf(id)].reverse()) {
    Object.assign(titles, link.commands);
  }

  return titles;
}

/** The Keyboard page's folders of a built-in scheme: a command id prefix and the folder's title, the root's first. */
export function builtinFolders(id: string): Readonly<Record<string, string>> {
  const folders: Record<string, string> = {};
  for (const link of [...chainOf(id)].reverse()) {
    Object.assign(folders, link.folders);
  }

  return folders;
}

/** What a page lists of a scheme to choose from. `parent` is what it is based on. */
export type SchemeInfo = {
  readonly id: string;
  readonly title: string;
  readonly parent: string | undefined;
  readonly builtin: boolean;
};

export function schemeList(document: KeymapDocument): readonly SchemeInfo[] {
  return [
    ...BUILTIN_SCHEMES.map(({ id, title, parent }): SchemeInfo => ({
      id,
      title,
      parent,
      builtin: true,
    })),
    ...document.schemes.map(({ id, title, parent }): SchemeInfo => ({
      id,
      title,
      parent,
      builtin: false,
    })),
  ];
}

/** What a user scheme chose for one host command. */
export type ResolvedChoice = {
  readonly chords: readonly string[];
  /** Where the choice runs; absent, it runs where the command's defaults do. */
  readonly contexts?: readonly Context[] | undefined;
  /** The user scheme that made the choice. */
  readonly source: string;
};

export type Resolution = {
  /** The built-in scheme the active scheme's chain ends in: its rows are the defaults. */
  readonly base: string;
  /** The user schemes from the active one up, nearest first. Empty while a built-in scheme is active. */
  readonly chain: readonly UserScheme[];
  /** What the chain chose for host commands over the base: the nearest scheme's entry for each command. */
  readonly choices: ReadonlyMap<string, ResolvedChoice>;
  /** The accepted actions of the chain: the nearest scheme's entry for each identity. */
  readonly actions: readonly ActionEntry[];
};

const SAME_ACTION = (left: ActionEntry, right: ActionEntry): boolean =>
  left.pluginID === right.pluginID &&
  left.action === right.action &&
  left.scope === right.scope &&
  left.resourceType === right.resourceType;

/** The user schemes from `id` upward, nearest first, and the built-in scheme the last of them derives from. */
export function chainFrom(
  document: KeymapDocument,
  id: string,
): { readonly chain: readonly UserScheme[]; readonly base: string } {
  const chain: UserScheme[] = [];
  let next = id;
  for (;;) {
    if (isBuiltin(next)) {
      return { chain, base: next };
    }

    const at = next;
    const scheme = document.schemes.find((candidate) => candidate.id === at);
    if (scheme === undefined || chain.includes(scheme)) {
      // A document that `decodeDocument` accepted has no such chain; what is not a scheme is the root.
      return { chain, base: ROOT_SCHEME };
    }

    chain.push(scheme);
    next = scheme.parent;
  }
}

/** What the active scheme comes to. */
export function resolveSchemes(document: KeymapDocument): Resolution {
  const { chain, base } = chainFrom(document, document.active);
  const choices = new Map<string, ResolvedChoice>();
  const actions: ActionEntry[] = [];
  for (const scheme of chain) {
    for (const { command, chords, contexts } of scheme.bindings) {
      if (!choices.has(command)) {
        choices.set(command, { chords, contexts, source: scheme.id });
      }
    }

    for (const action of scheme.actions) {
      if (!actions.some((held) => SAME_ACTION(held, action))) {
        actions.push(action);
      }
    }
  }

  return { base, chain, choices, actions };
}

export type RowEnv = { readonly platform: Platform; readonly nativeWindow: boolean };

/**
 * The chords of a command's rows that this window answers, in the order it shows them: the app window's own, and in a browser tab the alternates (each falling back to the other kind); a chord that only the native
 * menu answers is not one of them. Rows of the other platform are not this one's.
 */
export function chordsOfRows(
  rows: readonly DefaultRow[],
  { platform, nativeWindow }: RowEnv,
): readonly string[] {
  const fits = rows.filter(
    (row) => (row.platform ?? platform) === platform && row.menuOnly !== true,
  );
  const natives = fits.filter(
    (row) =>
      row.alternate !== true &&
      (row.window === undefined || (row.window === 'app') === nativeWindow),
  );
  const alternates = fits.filter((row) => row.alternate === true);
  const shown = nativeWindow
    ? natives.length === 0
      ? alternates
      : natives
    : alternates.length === 0
      ? natives
      : alternates;
  return [...new Set(shown.map((row) => row.chord))];
}

/** A host command as the keymap holds it for the active scheme: what it is bound to, and which scheme says so. */
export type ResolvedRow = {
  readonly command: string;
  /** What the base scheme (and its ancestors) call it; `undefined` for a command only a user scheme names. */
  readonly title: string | undefined;
  /** What the command is bound to here. Empty for a command left without a chord. */
  readonly chords: readonly string[];
  readonly contexts: readonly Context[];
  /** The scheme that decides the command: a user scheme of the chain, or the built-in one whose file has its rows (or unbinds it). */
  readonly source: string;
  readonly sourceTitle: string;
  /** A user scheme of the chain decides it, so it differs from what the built-in scheme gives. */
  readonly customized: boolean;
  readonly unbound: boolean;
};

const contextsOfRows = (rows: readonly DefaultRow[]): readonly Context[] =>
  rows.length === 0 ? ['global'] : [...new Set(rows.map((row) => row.context))];

/** Every host command of the active scheme, resolved: the base scheme's commands and any that its chain adds or unbinds, in that order. */
export function resolveRows(document: KeymapDocument, env: RowEnv): readonly ResolvedRow[] {
  const { base, choices } = resolveSchemes(document);
  const { rows, owners } = resolved(base);
  const titles = builtinTitles(base);
  const byCommand = new Map<string, DefaultRow[]>();
  for (const row of rows) {
    const held = byCommand.get(row.command);
    if (held === undefined) {
      byCommand.set(row.command, [row]);
    } else {
      held.push(row);
    }
  }

  const titleOf = (id: string): string =>
    BUILTIN.get(id)?.title ?? document.schemes.find((scheme) => scheme.id === id)?.title ?? id;
  const commands = [...new Set([...byCommand.keys(), ...owners.keys(), ...choices.keys()])];
  return commands.map((command): ResolvedRow => {
    const defaults = byCommand.get(command) ?? [];
    const choice = choices.get(command);
    if (choice !== undefined) {
      return {
        command,
        title: titles[command],
        chords: choice.chords,
        contexts: choice.contexts ?? contextsOfRows(defaults),
        source: choice.source,
        sourceTitle: titleOf(choice.source),
        customized: true,
        unbound: choice.chords.length === 0,
      };
    }

    const chords = chordsOfRows(defaults, env);
    const source = owners.get(command) ?? base;
    return {
      command,
      title: titles[command],
      chords,
      contexts: contextsOfRows(defaults),
      source,
      sourceTitle: titleOf(source),
      customized: false,
      unbound: defaults.length === 0,
    };
  });
}
