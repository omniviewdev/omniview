import { compareVersions } from './range';
import type { Change, Kind, Maintenance, Platform, Release } from './types';

// How much there is to show, and in which order. The range decides, never the author: a release with nothing to picture is not drawn as one with gaps.

/** What asks for attention first, after what breaks. */
const ORDER: readonly Kind[] = [
  'security',
  'new',
  'improved',
  'changed',
  'fixed',
  'deprecated',
  'removed',
  'known',
];

export const inOrder = (changes: readonly Change[]): readonly Change[] =>
  changes.toSorted(
    (a, b) =>
      Number(b.breaking ?? false) - Number(a.breaking ?? false) ||
      ORDER.indexOf(a.kind) - ORDER.indexOf(b.kind) ||
      Number(b.metric !== undefined) - Number(a.metric !== undefined),
  );

export const countsOf = (changes: readonly Change[]): ReadonlyArray<readonly [Kind, number]> =>
  ORDER.map(
    (kind) => [kind, changes.filter((change) => change.kind === kind).length] as const,
  ).filter(([, count]) => count > 0);

/** What one release tells on its own, for somebody who comes from the one before it: not a fix of something that is new in it, and not what came and went. Its notes in Markdown leave out the same (`news` of markdown.mjs in the Vite plugin). */
export function newsOf({ version, changes }: Release): readonly Change[] {
  const here = new Set(changes.map(({ id }) => id));
  const gone = new Set(changes.map(({ removes }) => removes));
  const isHere = (id: string | undefined): boolean => id !== undefined && here.has(id);
  return changes.filter(
    ({ id, kind, breaking, since, fixes, removes }) =>
      !gone.has(id) &&
      (breaking === true ||
        kind === 'security' ||
        (!isHere(removes) &&
          !isHere(fixes) &&
          !(kind === 'fixed' && since !== undefined && compareVersions(since, version) >= 0))),
  );
}

/** The changes of each area, the one with the most of them first. */
export const byArea = (
  changes: readonly Change[],
): ReadonlyArray<readonly [string, readonly Change[]]> => {
  const areas = new Map<string, Change[]>();
  for (const change of changes) {
    areas.set(change.area, [...(areas.get(change.area) ?? []), change]);
  }

  return [...areas].sort(([, a], [, b]) => b.length - a.length);
};

/** Whether a change is about a person on this computer: not one for plugin authors, and not one about another system. */
export const isFor =
  (platform: Platform) =>
  ({ audience, platforms }: Change): boolean =>
    audience !== 'plugin-author' && (platforms === undefined || platforms.includes(platform));

export const forPerson = (changes: readonly Change[], platform: Platform): readonly Change[] =>
  changes.filter(isFor(platform));

/** What is shown large, the newest release's first and then by the place its author gave. */
export const highlightsOf = (
  changes: readonly Change[],
  passed: readonly Release[],
): readonly Change[] => {
  const age = (change: Change): number =>
    passed.findIndex((release) => release.changes.some(({ id }) => id === change.id));
  return changes
    .filter((change) => change.highlight !== undefined)
    .sort((a, b) => age(b) - age(a) || (a.highlight ?? 0) - (b.highlight ?? 0));
};

/** What a person still has to do once the update is in, what breaks first. */
export const stepsOf = (changes: readonly Change[]): readonly Change[] =>
  changes
    .filter(({ action, when }) => action !== undefined && when !== 'before')
    .sort((a, b) => Number(b.breaking ?? false) - Number(a.breaking ?? false));

export type Weight = 'none' | 'quiet' | 'one' | 'full';

/** `quiet`: changes, and none with something to look at. */
export function weightOf(changes: readonly Change[]): Weight {
  const shown = changes.filter((change) => change.highlight !== undefined).length;
  return changes.length === 0 ? 'none' : shown === 0 ? 'quiet' : shown === 1 ? 'one' : 'full';
}

/** `general.whats_new`: a tab after a large release (the default), after every one, or neither tab nor notice. */
export type NewsSetting = 'large' | 'always' | 'never';

/** How an update that is in is told. A step that a person has to take is told whatever the setting says, and a setting that could not be read is not taken for a yes to a tab. */
export function announce(
  changes: readonly Change[],
  { minor, setting }: { readonly minor: boolean; readonly setting: NewsSetting | undefined },
): 'tab' | 'notice' | 'nothing' {
  if (changes.length === 0) {
    return 'nothing';
  }

  if (setting === 'never') {
    return stepsOf(changes).length > 0 ? 'notice' : 'nothing';
  }

  return setting === 'always' || (setting === 'large' && minor && weightOf(changes) === 'full')
    ? 'tab'
    : 'notice';
}

/** Whether an update is more than a patch. */
export const isMinor = (from: string, to: string): boolean => {
  const line = (version: string) => version.split('.').slice(0, 2).join('.');
  return line(from) !== line(to);
};

/** The maintenance of several releases as one: a library that moved twice moved once, from the first version to the last. */
export function upkeepOf(passed: readonly Release[]): Maintenance {
  const moved = new Map<string, { name: string; from: string; to: string }>();
  let changes = 0;
  for (const { maintenance } of passed) {
    changes += maintenance?.changes ?? 0;
    for (const step of maintenance?.dependencies ?? []) {
      moved.set(step.name, { ...step, from: moved.get(step.name)?.from ?? step.from });
    }
  }

  return { changes, dependencies: [...moved.values()] };
}
