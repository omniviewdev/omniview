import type { Change, Release } from './types';

// What is new for somebody who has one version and gets another. A version is the set of the changes it holds, so that is a difference of two sets, and no list of the versions in between: a skipped version, a fix that came
// first on another line and a way back all come out right.

export const NEXT = 'next';

/** One part of what stands after the hyphen of a pre-release: numbers by size and under words, as semver has it. */
function comparePart(a: string | undefined, b: string | undefined): number {
  if (a === undefined || b === undefined) {
    return Number(a !== undefined) - Number(b !== undefined);
  }

  const [x, y] = [Number(a), Number(b)];
  if (Number.isNaN(x) || Number.isNaN(y)) {
    return Number(Number.isNaN(x)) - Number(Number.isNaN(y)) || Number(a > b) - Number(a < b);
  }

  return x - y;
}

/** Numbers first, and a pre-release before its release. What stands after a plus does not count. What waits comes last. */
export function compareVersions(a: string, b: string): number {
  if (a === NEXT || b === NEXT) {
    return Number(a === NEXT) - Number(b === NEXT);
  }

  const [x, y] = [a, b].map((version) => {
    const [plain = ''] = version.split('+');
    const cut = plain.indexOf('-');
    return {
      numbers: (cut < 0 ? plain : plain.slice(0, cut)).split('.').map((part) => Number(part) || 0),
      pre: cut < 0 ? [] : plain.slice(cut + 1).split('.'),
    };
  });
  for (let i = 0; i < 3; i += 1) {
    const step = (x?.numbers[i] ?? 0) - (y?.numbers[i] ?? 0);
    if (step !== 0) {
      return step;
    }
  }

  const [p, q] = [x?.pre ?? [], y?.pre ?? []];
  if (p.length === 0 || q.length === 0) {
    return Number(q.length > 0) - Number(p.length > 0);
  }

  for (let i = 0; i < Math.max(p.length, q.length); i += 1) {
    const step = comparePart(p[i], q[i]);
    if (step !== 0) {
      return step;
    }
  }

  return 0;
}

/** A nightly or a local build (`0.0.0`, `dev`) is no release: it holds what waits. */
export const isRelease = (version: string): boolean =>
  /^(?:[1-9]\d*|0\.[1-9]\d*)\./u.test(version) && !version.includes('-');

/**
 * The version of `releases` that a running version is: itself, its release for a candidate, what waits for a build made between two releases, or the newest one before it where nobody wrote of it. `undefined` where the notes know nothing of it.
 */
export function knownVersion(releases: readonly Release[], version: string): string | undefined {
  const known = releases.map((release) => release.version);
  if (known.includes(version)) {
    return version;
  }

  if (!isRelease(version)) {
    // A candidate of a release that is prepared holds that release.
    const [release = ''] = version.split('-');
    const held = known.find((other) => other === release) ?? known.find((other) => other === NEXT);
    if (held !== undefined) {
      return held;
    }
  }

  return known
    .filter((other) => other !== NEXT && compareVersions(other, version) <= 0)
    .sort(compareVersions)
    .at(-1);
}

export type Range = {
  readonly from: string;
  readonly to: string;
  /** The releases that bring something, the oldest first. */
  readonly passed: readonly Release[];
  readonly changes: readonly Change[];
  /** What is no news here: a fix of something that is new itself, and what came and went in between. */
  readonly folded: readonly Change[];
  /** What the old version had and the new one has not: a way back, or a fix that is not on this line yet. */
  readonly missing: readonly Change[];
};

/** What a version holds: its own changes and those of the release it was made from. A version nobody wrote of holds what the ones before it do. */
function lineage(releases: readonly Release[], version: string): readonly Release[] {
  const line: Release[] = [];
  for (let at: string | undefined = version; at !== undefined;) {
    const here: string = at;
    const own = releases.find((release) => release.version === here);
    if (own !== undefined) {
      line.unshift(own);
    }

    // Only an older one is under it. A document can say anything, and is read by the window that updates it.
    const under = releases
      .map((release) => release.version)
      .filter((other) => compareVersions(other, here) < 0)
      .sort(compareVersions);
    at = own?.base !== undefined && compareVersions(own.base, here) < 0 ? own.base : under.at(-1);
  }

  return line;
}

/** The changes that a version holds, whichever release brought them. */
export const heldBy = (releases: readonly Release[], version: string): readonly Change[] =>
  lineage(releases, version).flatMap(({ changes }) => changes);

/** A person has to act on it, or has to know of it, whatever came after. */
const matters = ({ breaking, kind, action }: Change): boolean =>
  breaking === true || kind === 'security' || action !== undefined;

/** `counts` says which changes are about the person: one for another system folds nothing here. */
export function rangeOf(
  releases: readonly Release[],
  from: string,
  to: string,
  counts: (change: Change) => boolean = () => true,
): Range {
  const [old, now] = [lineage(releases, from), lineage(releases, to)];
  const idsOf = (line: readonly Release[]) =>
    new Set(line.flatMap(({ changes }) => changes.map(({ id }) => id)));
  const [had, has] = [idsOf(old), idsOf(now)];
  const held = new Set(old.map(({ version }) => version));
  const passed = now.filter(({ version, changes }) =>
    changes.length === 0 ? !held.has(version) : changes.some(({ id }) => !had.has(id)),
  );
  // Told on two lines, it is one change.
  const seen = new Set(had);
  const fresh = passed.flatMap(({ changes }) =>
    changes.filter(({ id }) => {
      const isNew = !seen.has(id);
      seen.add(id);
      return isNew;
    }),
  );
  const byId = new Map(fresh.map((change) => [change.id, change]));
  const folded = new Set<string>();
  for (const change of fresh) {
    const { id, kind, since, fixes, replaces, removes } = change;
    const other = (name: string | undefined): Change | undefined =>
      name === undefined || name === id || !counts(change) ? undefined : byId.get(name);

    // A fault that was known and is gone.
    const cured = other(fixes);
    if (cured?.kind === 'known') {
      folded.add(cured.id);
    }

    const next = other(replaces);
    if (next !== undefined && !matters(next)) {
      folded.add(next.id);
    }

    // It came and went, so nobody here had it, and nobody has to do without it.
    const gone = other(removes);
    if (gone !== undefined && !matters(gone) && kind !== 'security') {
      folded.add(gone.id).add(id);
    }

    // A fix of what is new here, or of a fault that came after the version the person has.
    if (
      !matters(change) &&
      ((cured !== undefined && cured.kind !== 'known') ||
        (kind === 'fixed' && since !== undefined && compareVersions(since, from) > 0))
    ) {
      folded.add(id);
    }
  }

  return {
    from,
    to,
    passed,
    changes: fresh.filter(({ id }) => !folded.has(id)),
    folded: fresh.filter(({ id }) => folded.has(id)),
    missing: old.flatMap(({ changes }) => changes.filter(({ id }) => !has.has(id))),
  };
}
