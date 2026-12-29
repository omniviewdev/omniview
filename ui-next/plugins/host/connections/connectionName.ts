import { isIconName, type IconName, type IdentityRef } from '@omniviewdev/kit';
import type { ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';
import {
  clip,
  LIMITS,
  type Face,
  type Route,
  type ShellLaneFace,
  type ShellScopePicker,
} from '../../../shell';
import { besideApp, labelOf } from './labels';

// The ONE place a route's connection KEY becomes something a person reads (C1g). A route carries a connection by a key: the plugin's own id for it (`kind-kind-57a082bd74`), which the tab model compares and a plugin's
// calls use and which nobody is meant to read. The NAME a person knows the connection by is what the plugin's page says in its scope lane (`FrameV1.scope`). The shell says the name, and where no name is known it says
// nothing about the connection: the key is never drawn, in a tab's label, its accessible name, its tooltip, the status bar's path, a page's header or a palette's row.
//
// It is one place so that no surface can read the key by accident: the host makes the FACE of every tab from a route (`contributions.describe`), with the name where it has one, and every surface of the shell reads the
// face. `connectionName.test.ts` holds the list of the files that read a route's connection parameter at all.

/** What the face of the connection says where none is chosen. */
export const NOTHING_CHOSEN = 'Choose connection';

/** The glyph of a face whose glyph the kit does not have, as the rail's `DEFAULT_RAIL_ICON` is for an entry: the kit draws its own glyphs and throws for a name it does not have, and a plugin's data is not trusted. */
export const DEFAULT_FACE_ICON: IconName = 'package';

/** The label a plugin written before the marker gives the lane's face that says the connection (the design lab's lane does too). */
const FACE_LABEL = 'connection';

/**
 * The longest NAME of a connection the host holds, in characters (N2 of the review of HM3b). A name is a word a person or a tool gave a connection, a few dozen characters at most, and the page's heading draws it whole; one of a million characters is a broken or a hostile
 * plugin's, and WebKit, the native app's engine, stalled for longer than 45 s laying one out in the heading (a name of 200,000 was fine, one of 400,000 was not). So a name is clipped once, where it comes in (`nameText`), and no surface can draw an unclipped one. 200 is the line the
 * host already allows a connection's secondary text (`DETAIL_MAX`), far above any name a person gives a connection (Home draws one of 110 characters whole) and far below what stalls; the tab's own limit for a scope label, `LIMITS.scopeLabel`, is a label's, and 24 would
 * cut a name a person chose.
 */
export const NAME_MAX = 200;

/**
 * The name a text says: trimmed, and clipped to `NAME_MAX` with the shell's own `clip` (the one every label of a tab's face is clipped with), or `undefined` when it is not text or says nothing. A name comes in here, from a page's lane, from what a window has learned and from
 * the host's own list of connections (`words.ts`), so nothing that is made from a name is longer than `NAME_MAX`: the heading, the path, the tab, Home's rows, the picker's options.
 */
export function nameText(value: unknown): string | undefined {
  if (typeof value !== 'string') {
    return undefined;
  }

  const text = value.trim();
  return text === '' ? undefined : clip(text, NAME_MAX);
}

/** What the pages of plugins say in the lane where they have no name for their connection. A connection that is called so has its name from the host's list. */
const WORDS: ReadonlySet<string> = new Set(['Choose connection', 'Loading…', 'None']);

/** A face of a lane as the contract has it (`ShellScopeFace`): a label, a glyph and a text, all text. A plugin's data is not trusted, and a face that is not valid is not the connection, marked or not. */
type LaneFace = Record<string, unknown> & {
  readonly label: string;
  readonly icon: string;
  readonly text: string;
};
const isFace = (face: unknown): face is LaneFace =>
  typeof face === 'object' &&
  face !== null &&
  'label' in face &&
  'icon' in face &&
  'text' in face &&
  typeof face.label === 'string' &&
  typeof face.icon === 'string' &&
  typeof face.text === 'string';

/**
 * The name of the connection a page is read in, from the scope lane it published. The face that says it is the one the plugin MARKED (`role: 'connection'`, whatever its label): the plugin saying which face it is, so its text
 * is the answer, even when it has none yet, and then the lane says there is NO name (`null`: the window does not fall back on a name it learned). A plugin written before the marker is read by the face's label, Connection.
 * A word that says there is none yet (`WORDS`) is no name either, and the window says the one it learned.
 * The first valid face of its kind wins, and a lane that is not what the contract says names nothing. `undefined`: the lane says nothing of the connection, so another source may.
 */
export function laneNameOf(lane: unknown): string | null | undefined {
  if (!Array.isArray(lane)) {
    return undefined;
  }

  const faces = (lane as readonly unknown[]).filter(isFace);
  const marked = faces.find((face) => face.role === 'connection');
  if (marked !== undefined) {
    const text = nameText(marked.text);
    return text !== undefined && WORDS.has(text) ? undefined : (text ?? null);
  }

  for (const face of faces) {
    if (face.label.trim().toLowerCase() === FACE_LABEL) {
      const text = nameText(face.text);
      if (text !== undefined && !WORDS.has(text)) {
        return text;
      }
    }
  }

  return undefined;
}

/** The most characters of a face's cue, the one line the host draws beside a control of a scope dimension (`ShellScopeFace.cue`). */
export const CUE_MAX = 40;

/** What the face of a scope dimension says and opens (SC1): its text, which is what is chosen in the dimension's words, and its picker, which lists the dimension's values and says what choosing one does. */
export type ScopeControl = { readonly text: string; readonly picker: ShellScopePicker };

/**
 * What the window makes of a face that names a scope dimension (SC1), by the dimension's name: its control, or `undefined` for a name that is not a dimension the page's plugin declared. The window decides what is a control of its own (it knows the plugin's dimensions and the
 * connection the page is read in); the lane copies the face from what it answers.
 */
export type ScopeControls = (dimension: string) => ScopeControl | undefined;

/** What a plugin's cue says, as the shell draws it: trimmed and clipped to `CUE_MAX`. `undefined` when it is no text or says nothing. */
function cueText(value: unknown): string | undefined {
  const text = typeof value === 'string' ? value.trim() : '';
  return text === '' ? undefined : clip(text, CUE_MAX);
}

/**
 * The lane a page published, as the shell draws it (HM1): each face the contract has, copied member by member (a plugin's own object is never handed on, so a plugin cannot give a face a picker or any other member the shell reads), and the one
 * face that says the connection (the one `laneNameOf` reads: the marked face, else a face labelled Connection) made a control by the picker `pick` makes of it, from the glyph and the text the face says (`undefined`: no picker, the face stays text).
 * A face that is not valid is left out, as `laneNameOf` leaves it out. Every face's text is clipped to `NAME_MAX` (N2), so the lane draws no longer a name than the heading does, and the picker is made from the text the lane says. `undefined` when the page published no lane.
 * `whose` is the connection the page is read in, as the host knows it. Its `identity` is drawn on the face that says the connection, and on no other. Its `name` (LH3b, `ConnectionNames.named`): the face that says the connection says it, whatever the page published, so no lane drawn before a rename says the old name beside a tab that says the new one.
 * `scoped` (SC1) is what the window makes of a face that names a dimension (`dimension`, text): when it makes a control of the name, the face is copied with the dimension and its cue (trimmed, clipped to `CUE_MAX`), its text is the one `scoped` makes and its picker is the one it makes, and the face keeps
 * its label, which is its key in the lane, whatever it says. A face that names no dimension `scoped` makes a control of is text, as the plugin wrote it, with neither its dimension nor its cue; so is every face when the window makes none (a route that names no connection). The face that says the connection
 * never takes a dimension.
 */
export function laneFor(
  lane: readonly ShellScopeFace[] | undefined,
  pick: ((face: Pick<ShellScopeFace, 'icon' | 'text'>) => ShellScopePicker | undefined) | undefined,
  whose?: { readonly name?: string | undefined; readonly identity?: IdentityRef | undefined },
  scoped?: ScopeControls,
): readonly ShellLaneFace[] | undefined {
  if (!Array.isArray(lane)) {
    return undefined;
  }

  const faces = (lane as readonly unknown[]).filter(isFace);
  const marked = faces.find((face) => face.role === 'connection');
  const legacy =
    marked ??
    faces.find(
      (face) => face.label.trim().toLowerCase() === FACE_LABEL && nameText(face.text) !== undefined,
    );
  return faces.map((face): ShellLaneFace => {
    const glyph: ShellScopeFace['icon'] = isIconName(face.icon) ? face.icon : DEFAULT_FACE_ICON;
    const dimension = face === legacy ? undefined : face.dimension;
    const control = typeof dimension === 'string' ? scoped?.(dimension) : undefined;
    if (typeof dimension === 'string' && control !== undefined) {
      const cue = cueText(face.cue);
      return {
        label: face.label,
        icon: glyph,
        text: clip(control.text, NAME_MAX),
        dimension,
        ...(cue === undefined ? {} : { cue }),
        picker: control.picker,
      };
    }

    const text =
      face === legacy
        ? (whose?.name ?? (face.text.trim() === '' ? NOTHING_CHOSEN : face.text))
        : face.text;
    const copy: ShellScopeFace = {
      label: face.label,
      icon: glyph,
      text: clip(text, NAME_MAX),
      // With nothing chosen, or chosen what is gone, the face names no connection and has the tile of none.
      ...(face === legacy && text !== NOTHING_CHOSEN && whose?.identity !== undefined
        ? { identity: whose.identity }
        : {}),
      ...(face.role === 'connection' ? { role: 'connection' as const } : {}),
    };
    const picker = face === legacy ? pick?.(copy) : undefined;
    return picker === undefined ? copy : { ...copy, picker };
  });
}

/** One connection of the host's list, as far as its name goes. `unnamed` is a connection the host gave no name: its `name` is a placeholder, which says nothing of what a page calls it. */
export type ListedConnection = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
  readonly label?: string | undefined;
  readonly unnamed?: true | undefined;
};

/** What the host's own list of connections gives a name by (the window's `ConnectionsStore` is one): the connections it holds now, and a call when that changes. */
export type ListedConnections = {
  readonly getSnapshot: () => {
    readonly connections: readonly ListedConnection[];
    readonly gone?: readonly ListedConnection[] | undefined;
    /** The plugins whose list was read. */
    readonly read?: ReadonlySet<string> | undefined;
  };
  readonly subscribe: (listener: () => void) => () => void;
};

/** The label (`labelOf`) of each connection a list holds, and of each that is gone and still named, by its plugin and key; none for one with no name, which its pages may call something, unless the plugin has several such. */
const namesOf = (connections: readonly ListedConnection[]): ReadonlyMap<string, string> =>
  new Map(
    connections.flatMap((one): Array<[string, string]> =>
      one.unnamed === true && one.label === undefined
        ? []
        : [[JSON.stringify([one.plugin, one.key]), labelOf(one)]],
    ),
  );

const sameNames = (a: ReadonlyMap<string, string>, b: ReadonlyMap<string, string>): boolean =>
  a === b || (a.size === b.size && [...a].every(([id, name]) => b.get(id) === name));

/** The names of a followed list as they were last read, and the array they were read from: made again only when the list holds another array (the window's store keeps one until something in it changes). */
type HeldNames = {
  readonly of: unknown;
  readonly gone: unknown;
  readonly names: ReadonlyMap<string, string>;
};

const readNames = (list: ListedConnections, last: HeldNames | undefined): HeldNames => {
  const { connections, gone } = list.getSnapshot();
  return last?.of === connections && last.gone === gone
    ? last
    : { of: connections, gone, names: namesOf([...connections, ...(gone ?? [])]) };
};

/**
 * The names this window has for the connections of its plugins, by plugin and key. THE HOST'S LIST (`follow`, `listed`) says a connection's name, and `onListed` is told when one changes, so every tab is described again with no reload. What the window REMEMBERS is what a tab says before the
 * list has the connection and after it drops it: `give` keeps the name the host gave (the list's, or a saved tab's), which no lane replaces; `learn` keeps what a page's lane says, until the host has given one.
 */
export class ConnectionNames {
  private readonly names = new Map<string, string>();
  /** The connections whose remembered name is one the host gave. */
  private readonly given = new Set<string>();
  private readonly listeners = new Set<() => void>();
  private readonly renamed = new Set<() => void>();
  private list: ListedConnections | undefined;
  private held: HeldNames | undefined;

  /** The name to say the connection `key` of `plugin` by when the list does not say it: the one the host last gave it, else `lane` (what a page says now), else what a lane said before. `undefined`: none, also where the connection is gone (`isGone`). */
  get(plugin: string, key: string, lane?: string): string | undefined {
    const id = JSON.stringify([plugin, key]);
    if (this.given.has(id)) {
      return this.names.get(id);
    }

    return this.isGone(plugin, key) ? undefined : (lane ?? this.names.get(id));
  }

  /** The name the host gave the connection: the list's now, else the last it gave (`give`). `undefined`: none, and what a page's lane says is the name. */
  named(plugin: string, key: string): string | undefined {
    return (
      this.listed(plugin, key) ??
      (this.given.has(JSON.stringify([plugin, key])) ? this.get(plugin, key) : undefined)
    );
  }

  /** The name the host's list gives the connection `key` of `plugin` now, once `follow` has the list: `undefined` while the list does not hold it (it has not been read, or the connection is not listed). */
  listed(plugin: string, key: string): string | undefined {
    if (this.list === undefined) {
      return undefined;
    }

    this.held = readNames(this.list, this.held);
    return this.held.names.get(JSON.stringify([plugin, key]));
  }

  /** The name of a connection where those of several apps stand in one place (`besideApp`): `app` is what its app is called. */
  amongApps(plugin: string, key: string, app: string): string | undefined {
    const label = this.named(plugin, key);
    return label === undefined
      ? undefined
      : besideApp(
          label,
          plugin,
          app,
          [...(this.held?.names ?? [])].map(([id, said]) => ({
            plugin: String((JSON.parse(id) as unknown[])[0]),
            label: said,
          })),
        );
  }

  /** Follows the host's list of connections: `listed` says what it holds from now on, and `onListed` is told when a name in it changed, was added or went. One list at a time. Answers the function that lets it go. */
  follow(list: ListedConnections): () => void {
    this.list = list;
    this.held = readNames(list, undefined);
    let before = this.held.names;
    this.forgetGone();
    const stop = list.subscribe(() => {
      this.held = readNames(list, this.held);
      const forgot = this.forgetGone();
      const after = this.held.names;
      if (!forgot && sameNames(before, after)) {
        return;
      }

      before = after;
      for (const listener of [...this.renamed]) {
        if (this.renamed.has(listener)) {
          listener();
        }
      }
    });
    return () => {
      stop();
      if (this.list === list) {
        this.list = undefined;
        this.held = undefined;
      }
    };
  }

  /** Tells `listener` when the host's list gives a connection another name, names one or drops one, with the list's names there to be read. Each call is a subscription of its own. Answers the function that takes it off. */
  onListed(listener: () => void): () => void {
    const subscription = (): void => {
      listener();
    };

    this.renamed.add(subscription);
    return () => {
      this.renamed.delete(subscription);
    };
  }

  /** Remembers the name a page's lane says (the latest is the one), unless the host has given the connection one. Those who `subscribe` are told when what is remembered changed: a name learned again as it is, once clipped to `NAME_MAX`, is no change. */
  learn(plugin: string, key: string, name: string): void {
    const id = JSON.stringify([plugin, key]);
    if (!this.given.has(id) && !this.isGone(plugin, key)) {
      this.remember(id, name);
    }
  }

  /** Remembers the name the host gave the connection (the list's, or the face of a saved tab): the window says it when the list drops the connection, and no page's lane replaces it. */
  give(plugin: string, key: string, name: string): void {
    if (nameText(name) !== undefined) {
      const id = JSON.stringify([plugin, key]);
      this.given.add(id);
      this.remember(id, name);
    }
  }

  /**
   * Tells `listener` when a learned name changed: a connection that was not named, or a name that was another. It is told as the name is learned, with the name there to be read, and its work is its own to defer. Each call is a subscription of
   * its own, whatever function it is given. Answers the function that takes it off.
   */
  subscribe(listener: () => void): () => void {
    const subscription = (): void => {
      listener();
    };

    this.listeners.add(subscription);
    return () => {
      this.listeners.delete(subscription);
    };
  }

  /** Whether the plugin's list was read and does not have the connection, as `resolveConnection` has it. A page may then say the name of another: one that takes the plugin's first connection for a key it does not know. */
  private isGone(plugin: string, key: string): boolean {
    const known = this.list?.getSnapshot();
    return (
      known?.read?.has(plugin) === true &&
      !known.connections.some((one) => one.plugin === plugin && one.key === key)
    );
  }

  /** Lets go of what pages said of the connections that are gone. Answers whether there was any. */
  private forgetGone(): boolean {
    let forgot = false;
    for (const id of [...this.names.keys()]) {
      const [plugin = '', key = ''] = JSON.parse(id) as string[];
      if (!this.given.has(id) && this.isGone(plugin, key)) {
        forgot = this.names.delete(id);
      }
    }

    return forgot;
  }

  private remember(id: string, name: string): void {
    const text = nameText(name);
    if (text === undefined || this.names.get(id) === text) {
      return;
    }

    this.names.set(id, text);
    for (const listener of [...this.listeners]) {
      if (this.listeners.has(listener)) {
        listener();
      }
    }
  }
}

/**
 * The NAME a page says its connection by when the host's list does not say it (the host's `useConnectionName` asks the list first): the one the host last gave the connection, else the one the page's lane says (`laneNameOf`), else the one learned before. A lane that says it has no name
 * (`null`) leaves the page with none of its own, never without the host's. `undefined`: no name is known, and the page says no connection.
 */
export function connectionNameOf(
  lane: unknown,
  names: ConnectionNames,
  plugin: string,
  connection: string | undefined,
): string | undefined {
  const named = connection === undefined ? undefined : names.named(plugin, connection);
  const said = laneNameOf(lane);
  if (named !== undefined || said === null) {
    return named;
  }

  return connection === undefined ? said : names.get(plugin, connection, said);
}

/** Whether a scope's label is the key: the key itself, or the key clipped as the tab model clips every scope label (`LIMITS.scopeLabel`), which is how a saved face holds a long key. Nothing else is: a name may begin like a key. */
export const isScopeKey = (label: string, key: string): boolean =>
  label === key || label === clip(key, LIMITS.scopeLabel);

/**
 * The qualifiers of a tab with the connection said by its name. The host puts the connection LAST among them (`describe`, `describeDetail`): when that one is the key it becomes the name, or is left out when none is
 * known. No other qualifier is read, because a resource may be called like the key. With no key, the labels as they are.
 */
export function said(
  labels: readonly string[],
  key: string | undefined,
  name: string | undefined,
): string[] {
  if (key === undefined || labels.at(-1) !== key) {
    return [...labels];
  }

  return [...labels.slice(0, -1), ...(name === undefined ? [] : [name])];
}

/**
 * The labels of a path with the connection said by its name. The host puts the connection right after the plugin (`describe`, `describeDetail`): the second crumb, when it is the key, or the name the page itself says the connection by (`own`: its lane's, in the frame the path was published
 * in) and is not the page itself, becomes the name, or is left out when none is known. No other crumb is read, because a list or a page may be called like the key or like that name. With no key, the labels as they are.
 */
export function pathSaid(
  labels: readonly string[],
  key: string | undefined,
  name: string | undefined,
  own?: string,
): string[] {
  const second = labels[1] ?? '';
  if (
    key === undefined ||
    labels.length < 3 ||
    (second !== key && second !== own && !WORDS.has(second))
  ) {
    return [...labels];
  }

  return labels.flatMap((label, index) =>
    index !== 1 ? [label] : name === undefined ? [] : [name],
  );
}

/**
 * The face a saved tab comes back with, and keeps while its plugin says nothing (`Contributions.restoreFace`). A build before the names saved the connection's key in it (the scope's label, the crumb after the plugin's, the last qualifier): the key is put out, or the name the window has
 * put in its place; `isScopeKey` tells that build, whose scope's label is the key, perhaps clipped, and whose context says no name: a connection may be called by its key (an AWS profile), and then the context says that it is the name. A name the face holds is given to the window and is the host's list's name once the list has the connection, so a tab says the person's name before its page is drawn. The scope's id stays:
 * it tells places apart and is never drawn.
 */
export function restoredFace(saved: Face, route: Route, names: ConnectionNames): Face {
  const face = withoutWords(saved);
  const key = typeof route.params.connection === 'string' ? route.params.connection : undefined;
  const { scope } = face;
  if (key === undefined || scope === undefined) {
    return face;
  }

  const called =
    face.context?.connection?.id === key ? nameText(face.context.connection.name) : undefined;
  // The context says only a name that the host gave: the label alone is what a page said.
  if (
    face.context?.connection?.id === key &&
    called === undefined &&
    scope.label !== '' &&
    !isScopeKey(scope.label, key) &&
    names.named(route.plugin, key) === undefined
  ) {
    // The scope's label is clipped: the whole name is the last facet (`said`).
    const last = face.facets.at(-1) ?? '';
    const word = clip(last, LIMITS.scopeLabel) === scope.label ? last : scope.label;
    names.learn(route.plugin, key, word);
    return names.get(route.plugin, key) === undefined ? unnamed(face, word) : face;
  }

  if (called !== undefined || !isScopeKey(scope.label, key)) {
    const held =
      names.named(route.plugin, key) ?? called ?? (scope.label === '' ? undefined : scope.label);
    if (held === undefined) {
      return face;
    }

    names.give(route.plugin, key, held);
    return renamed(face, scope, held);
  }

  const name = names.listed(route.plugin, key) ?? names.get(route.plugin, key);
  const crumbs =
    face.path.length >= 3 && face.path[1]?.label === key
      ? face.path.flatMap((crumb, index) =>
          index !== 1
            ? [crumb]
            : name === undefined
              ? []
              : [Object.freeze({ ...crumb, label: name })],
        )
      : face.path;
  return Object.freeze({
    ...face,
    scope: Object.freeze({ id: scope.id, label: clip(name ?? '', LIMITS.scopeLabel) }),
    path: Object.freeze(crumbs),
    facets: Object.freeze(said(face.facets, key, name)),
  });
}

/** A saved face without a word (`WORDS`) for its connection: a build before they were told from names saved one as the name. One that is a connection's name is there again once the list says it. */
function withoutWords(face: Face): Face {
  const word = face.scope?.label;
  return word !== undefined && WORDS.has(word) ? unnamed(face, word) : face;
}

/** The face without `word`, which it has for the name of its connection. */
function unnamed(face: Face, word: string): Face {
  if (face.scope === undefined) {
    return face;
  }

  const { context } = face;
  return Object.freeze({
    ...face,
    scope: Object.freeze({ id: face.scope.id, label: '' }),
    path: Object.freeze(face.path.filter(({ label }, index) => index !== 1 || label !== word)),
    facets: Object.freeze(face.facets.filter((facet) => facet !== word)),
    ...(context?.connection === undefined
      ? {}
      : {
          context: Object.freeze({
            ...context,
            connection: Object.freeze({ ...context.connection, name: '' }),
          }),
        }),
  });
}

/**
 * The face with the connection said as `name`: in the scope (clipped as the tab model clips every scope label), in the crumb after the plugin's and in the qualifier that holds it; the face itself when it says it already. A saved face holds a name
 * longer than a scope's label whole in its crumb and qualifier and clipped in its scope, so a label is the connection's when it clips to the scope's, and the face says the name when the scope and each of those labels do.
 */
function renamed(face: Face, scope: NonNullable<Face['scope']>, name: string): Face {
  const holds = (label: string): boolean => clip(label, LIMITS.scopeLabel) === scope.label;
  const label = clip(name, LIMITS.scopeLabel);
  const path = face.path.map((crumb, index) =>
    index === 1 && face.path.length >= 3 && holds(crumb.label) && crumb.label !== name
      ? Object.freeze({ ...crumb, label: name })
      : crumb,
  );
  const facets = face.facets.map((facet) => (holds(facet) ? name : facet));
  const says =
    label === scope.label &&
    path.every((crumb, index) => crumb === face.path[index]) &&
    facets.every((facet, index) => facet === face.facets[index]);
  return says
    ? face
    : Object.freeze({
        ...face,
        scope: Object.freeze({ id: scope.id, label }),
        path: Object.freeze(path),
        facets: Object.freeze(facets),
      });
}

/**
 * The face a saved tab comes back with, its context's connection said by the name the window holds now (`ConnectionNames.named`: the host's list, or the last it gave) and not by the one it was saved with: a connection renamed while the tab was not drawn is
 * said by its new name before its plugin has said anything. The face itself when it has no context, no connection or no newer name. The key is never put in the name's place.
 */
export function restoredContext(face: Face, route: Route, names: ConnectionNames): Face {
  const connection = face.context?.connection;
  const name = connection === undefined ? undefined : names.named(route.plugin, connection.id);
  if (
    face.context === undefined ||
    connection === undefined ||
    name === undefined ||
    name === connection.name
  ) {
    return face;
  }

  return Object.freeze({
    ...face,
    context: Object.freeze({ ...face.context, connection: Object.freeze({ ...connection, name }) }),
  });
}
