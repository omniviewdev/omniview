import { cutPlaces, splitName, splitTitle } from '../title';
import type { Crumb, Face, Identity, TabId, TabsState } from './types';

// Tab identity (ch16 TI1, S17, S61). A tab is named `{name} · {Kind}` by its plugin. Two open tabs that would read alike (the same icon and title) get a qualifier from the
// host: the first facet that tells them all apart, else those joined that do it together. The label, the accessible name, the tooltip and the status path all carry it, and
// `identities` is the one place it is computed: no surface builds its own.
//
// `identities` runs once for every change of the strip's tabs or order, and a strip subscribes to it, so its cost per tab is what a change costs. It works out
// what depends on one face once per face object (faces are frozen), and an identity is made again only when its face or its qualifier changed.

/** What `qualify` reads of a tab. `facets` is what the page itself said, the plugin's own qualifiers, most to least preferred, then the host's (`hostFacets`). */
export type QualifyItem = {
  readonly id: TabId;
  readonly icon: string;
  readonly title: string;
  readonly facets: readonly string[];
  readonly singleton?: boolean | undefined;
};

const SEPARATOR = '\u0000';

/** Tabs that read alike are the ones with the same icon and the same title, in any case and spacing. */
const groupOf = (icon: string, title: string): string =>
  `${icon}${SEPARATOR}${title.trim().toLowerCase()}`;

/** Tells the tabs of one group apart: for each tab that needs a qualifier, its parts go into `out`. Twins, identical in every facet, need none unless a third tab differs. */
function qualifyGroup(
  group: ReadonlyArray<Pick<QualifyItem, 'id' | 'facets'>>,
  out: Map<TabId, readonly string[]>,
): void {
  const width = Math.max(...group.map((item) => item.facets.length));
  const padded = group.map((item) => Array.from({ length: width }, (_, k) => item.facets[k] ?? ''));
  const kinds = [...new Map(padded.map((facets) => [facets.join(SEPARATOR), facets])).values()];
  if (kinds.length < 2) {
    return;
  }

  const pick = chooser(kinds, width);
  group.forEach((item, i) => {
    const parts = pick(padded[i] ?? []).filter((part) => part !== '');
    if (parts.length > 0) {
      out.set(item.id, parts);
    }
  });
}

/**
 * The qualifier of each tab that needs one: a map from id to the parts of its qualifier (a tab that needs none has no entry). A singleton page is unique by construction and never
 * gets one. Twins, identical in every facet, count once, so a third tab elsewhere still tells itself apart and the twins share the text.
 */
export function qualify(items: readonly QualifyItem[]): Map<TabId, readonly string[]> {
  const out = new Map<TabId, readonly string[]>();
  const groups = new Map<string, QualifyItem[]>();
  for (const item of items) {
    if (item.singleton === true) {
      continue;
    }

    const key = groupOf(item.icon, item.title);
    const group = groups.get(key);
    if (group) {
      group.push(item);
    } else {
      groups.set(key, [item]);
    }
  }

  for (const group of groups.values()) {
    if (group.length > 1) {
      qualifyGroup(group, out);
    }
  }

  return out;
}

const unique = (values: readonly string[]): boolean => new Set(values).size === values.length;

/** The first facet that is different in every kind, else the facets that together tell them all apart, in order, without one that tells no more than those before it. The kinds differ, so there is always an answer. */
function chooser(
  kinds: ReadonlyArray<readonly string[]>,
  width: number,
): (facets: readonly string[]) => readonly string[] {
  for (let k = 0; k < width; k += 1) {
    if (unique(kinds.map((facets) => facets[k] ?? ''))) {
      return (facets) => [facets[k] ?? ''];
    }
  }

  const kept: number[] = [];
  let joined = kinds.map(() => '');
  for (let k = 0, told = 1; k < width && told < kinds.length; k += 1) {
    const before = joined;
    const next = kinds.map((facets, i) => `${before[i] ?? ''}${SEPARATOR}${facets[k] ?? ''}`);
    const tells = new Set(next).size;
    if (tells > told) {
      kept.push(k);
      joined = next;
      told = tells;
    }
  }

  return (facets) => kept.map((k) => facets[k] ?? '');
}

/**
 * The three facets the host adds after a plugin's own (ch16 T1): the scope, the crumb above the page's own (the plugin's name left out of the path), and the plugin's name.
 * Blank for a tab that has none: a host page says no scope, no path and no plugin name.
 */
export function hostFacets(face: Face): readonly [string, string, string] {
  const labels = face.path.map((crumb) => crumb.label);
  const crumbs = labels[0] === face.pluginName ? labels.slice(1) : labels;
  return [
    face.scope?.label ?? '',
    crumbs.length >= 2 ? (crumbs[crumbs.length - 2] ?? '') : '',
    face.pluginName,
  ];
}

/** What a tab draws of a title at its narrowest: the name without its kind, whole when it is short, else the first letters, or the first and the last few where the title is drawn in two parts (`Tab`). */
function lookOf(title: string): string {
  const text = title.trim().toLowerCase();
  const at = text.lastIndexOf(' · ');
  const name = at > 0 ? text.slice(0, at) : text;
  const [head, tail] = at > 0 ? splitName(name) : splitTitle(name);
  return tail === '' ? name.slice(0, 5) : `${head.slice(0, 1)}…${tail.slice(-4)}`;
}

/** What telling tabs apart reads of a face, worked out once per face object: a face is frozen, so the answer cannot go stale. `group` and `look` are absent for a singleton page. */
type FaceInfo = {
  readonly group: string | undefined;
  readonly look: string | undefined;
  readonly facets: readonly string[];
};

const faceInfos = new WeakMap<Face, FaceInfo>();

function infoOf(face: Face): FaceInfo {
  let info = faceInfos.get(face);
  if (info === undefined) {
    info = {
      group: face.singleton ? undefined : groupOf(face.icon, face.title),
      look: face.singleton ? undefined : groupOf(face.icon, lookOf(face.title)),
      facets: [...face.facets, ...hostFacets(face)],
    };
    faceInfos.set(face, info);
  }

  return info;
}

/**
 * Where a tab sits under its plugin and its connection, for the tooltip's own breadcrumb: the crumbs of its path (with the qualifier on the leaf when the path does not hold it, as the status bar's path has it) without the plugin's name that begins
 * it and without the crumb that says the connection, both of which the card has a line for. The connection is said by the scope's label (clipped as every scope label is) and by the context's name (whole): a crumb that is either, or that the scope's label
 * continues (`name · qualifier`), is the connection's.
 */
function placeOf(face: Face, path: readonly Crumb[]): readonly string[] {
  const labels = path.map((crumb) => crumb.label);
  const rest = labels[0] === face.pluginName ? labels.slice(1) : labels;
  const says = [face.scope?.label ?? '', face.context?.connection?.name ?? ''].filter(
    (name) => name !== '',
  );
  return Object.freeze(
    rest.filter((crumb) => !says.some((name) => name === crumb || name.startsWith(`${crumb} ·`))),
  );
}

/** The title in the short label format: the name of the resource the tab is about, as its page gives it, else as the host's context says it, and the title for a tab that is about none or whose resource has no name. */
function shortTitleOf(face: Face): string {
  const names = [face.named, face.context?.resource?.name];
  return names.find((name) => name !== undefined && name !== '') ?? face.title;
}

/** What of a qualifier a tab draws at any width (`Identity.cut`): as much as the narrowest face has room for, beside its glyph. The last word alone may tell two apart. */
const QUALIFIER_MAX = 8;
const QUALIFIER_LEAST = 2;
/** A name beside the connection's code has more: such a tab is wider at the least (`TabStrip.module.css`). */
const BESIDE_MAX = 11;

const qualifierLimit = (count: number, own: boolean): number =>
  count === 2 && !own ? BESIDE_MAX : QUALIFIER_MAX;

const qualifierOf = (parts: readonly string[]): string => parts.join(' · ');

function identityOf(
  id: TabId,
  face: Face,
  parts: readonly string[],
  cut: readonly string[] | undefined,
): Identity {
  const qualifier = qualifierOf(parts);
  const scope = face.scope?.label ?? '';
  const says = (text: string) => parts.every((part) => text.includes(part));
  // A page's own words do not say the scope, whatever they hold.
  const where =
    scope !== '' && parts.some((part) => part !== face.qualifier && part.includes(scope))
      ? parts
      : [scope, ...parts];
  const labels = face.path.map((crumb) => crumb.label).join(' › ');
  const path: Crumb[] = face.path.slice();
  const leaf = path.at(-1);
  if (qualifier !== '' && leaf && !says(labels)) {
    path[path.length - 1] = Object.freeze({ ...leaf, label: `${leaf.label} · ${qualifier}` });
  }

  return Object.freeze({
    id,
    title: face.title,
    shortTitle: shortTitleOf(face),
    qualifier,
    ...(cut === undefined ? {} : { cut }),
    parts: Object.freeze(parts.slice()),
    label: qualifier === '' ? face.title : `${face.title} · ${qualifier}`,
    name: [face.title, ...new Set(where)].filter((part) => part !== '').join(', '),
    place: placeOf(face, path),
    path: Object.freeze(path),
  });
}

const NO_PARTS: readonly string[] = Object.freeze([]);

const sameParts = (a: readonly string[], b: readonly string[]): boolean =>
  a === b || (a.length === b.length && a.every((part, i) => part === b[i]));

const sameIdentity = (a: Identity, b: Identity): boolean =>
  a.title === b.title &&
  a.shortTitle === b.shortTitle &&
  a.qualifier === b.qualifier &&
  sameParts(a.cut ?? NO_PARTS, b.cut ?? NO_PARTS) &&
  a.label === b.label &&
  a.name === b.name &&
  sameParts(a.place, b.place) &&
  a.path.length === b.path.length &&
  a.path.every((crumb, i) => crumb.label === b.path[i]?.label && crumb.route === b.path[i]?.route);

/** What the strip keeps of a tab's identity between two passes: the inputs it was made from, so that the next pass can see at a glance that it need not be made again. */
export type IdentityEntry = {
  readonly face: Face;
  readonly parts: readonly string[];
  readonly cut: readonly string[] | undefined;
  readonly identity: Identity;
};

/** The tabs of a crowd (one look when they are narrow) to tell apart: all of them where they are in different scopes, since a person must see which is which; in one scope, those of one title. */
function readAlike(
  crowd: readonly number[],
  faces: ReadonlyArray<Face | undefined>,
): ReadonlyArray<readonly number[]> {
  const face = (i: number): Face | undefined => faces[i];
  if (new Set(crowd.map((i) => face(i)?.scope?.label)).size > 1) {
    return [crowd];
  }

  const titles = new Map<string | undefined, number[]>();
  for (const i of crowd) {
    const one = face(i);
    const title = one && infoOf(one).group;
    titles.set(title, [...(titles.get(title) ?? []), i]);
  }

  return [...titles.values()].filter((alike) => alike.length > 1);
}

/** Whether the window shows a connection with no page open: none of the tabs is of it. */
export const outside = ({ active, left }: TabsState): boolean =>
  active === null && left !== undefined;

/**
 * The identity of every tab in the strip. Where a tab's face and qualifier are the ones `previous` made its identity from, the same entry comes back untouched; where they
 * changed but the identity reads the same, the same identity object does. So what reads one tab's identity does not see another tab's change.
 */
export function identities(
  state: TabsState,
  previous: ReadonlyMap<TabId, IdentityEntry> | undefined,
): Map<TabId, IdentityEntry> {
  const { order, tabs } = state;
  const faces: Array<Face | undefined> = [];
  const first = new Map<string, number>();
  let crowds: Map<string, number[]> | undefined;
  for (let i = 0; i < order.length; i += 1) {
    const face = tabs[order[i] ?? '']?.face;
    faces.push(face);
    const group = face === undefined ? undefined : infoOf(face).look;
    if (group === undefined) {
      continue;
    }

    const at = first.get(group);
    if (at === undefined) {
      first.set(group, i);
    } else {
      crowds ??= new Map();
      const members = crowds.get(group);
      if (members) {
        members.push(i);
      } else {
        crowds.set(group, [at, i]);
      }
    }
  }

  // Only a group of two or more tabs needs telling apart, and most strips have none.
  let qualifiers: Map<TabId, readonly string[]> | undefined;
  if (crowds) {
    qualifiers = new Map();
    for (const members of [...crowds.values()].flatMap((crowd) => readAlike(crowd, faces))) {
      // What the pages said comes first only once each of them said it: the words of one page and an id of another always differ, also where both are about the same.
      const worded = members.every((i) => faces[i]?.qualifier);
      qualifyGroup(
        members.flatMap((i) => {
          const face = faces[i];
          return face === undefined
            ? []
            : [
                {
                  id: order[i] ?? '',
                  facets: worded
                    ? [face.qualifier ?? '', ...infoOf(face).facets]
                    : infoOf(face).facets,
                },
              ];
        }),
        qualifiers,
      );
    }
  }

  // With no page of its connection open the window stands in one that none of these tabs is of: each says its own.
  if (outside(state)) {
    qualifiers ??= new Map();
    for (const [i, id] of order.entries()) {
      const name = faces[i]?.context?.connection?.name ?? faces[i]?.scope?.label;
      if (name !== undefined && !qualifiers.has(id)) {
        qualifiers.set(id, [name]);
      }
    }
  }

  const cuts = cutPlaces(
    Array.from(qualifiers ?? [], ([id, parts]) => {
      const { context, scope } = tabs[id]?.face ?? {};
      const key = context?.connection?.id ?? scope?.id;
      return {
        text: qualifierOf(parts),
        connection:
          key === undefined
            ? undefined
            : {
                id: key,
                names: [context?.connection?.name, scope?.label].filter(
                  (name) => name !== undefined,
                ),
              },
      };
    }),
    qualifierLimit,
    QUALIFIER_LEAST,
  );
  const out = new Map<TabId, IdentityEntry>();
  for (let i = 0; i < order.length; i += 1) {
    const face = faces[i];
    const id = order[i] ?? '';
    if (face === undefined) {
      continue;
    }

    const parts = qualifiers?.get(id) ?? NO_PARTS;
    const cut = cuts.get(qualifierOf(parts));
    const before = previous?.get(id);
    if (
      before?.face === face &&
      sameParts(before.parts, parts) &&
      sameParts(before.cut ?? NO_PARTS, cut ?? NO_PARTS)
    ) {
      out.set(id, before);
      continue;
    }

    const made = identityOf(id, face, parts, cut);
    out.set(id, {
      face,
      parts,
      cut,
      identity:
        before !== undefined && sameIdentity(before.identity, made) ? before.identity : made,
    });
  }

  return out;
}
