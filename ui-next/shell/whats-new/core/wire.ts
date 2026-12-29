import { compareVersions, isRelease } from './range';
import type { Change, Kind, Media, Platform, Release } from './types';

// Releases that come from the update service, for a version this build does not know. The host has checked who signed them; what they say is still read one by one, because a newer Omniview wrote them: an unknown field is left out, an
// unknown kind is a plain change, and an entry without its words is none.

type Wire = Readonly<Record<string, unknown>>;
const record = (value: unknown): Wire =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Wire) : {};
const list = (value: unknown): readonly Wire[] => (Array.isArray(value) ? value.map(record) : []);
const text = (value: unknown): string | undefined =>
  typeof value === 'string' && value !== '' ? value : undefined;
const count = (value: unknown): number | undefined =>
  typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : undefined;
const oneOf = <T extends string>(all: readonly T[], value: unknown): T | undefined =>
  all.find((one) => one === value);

/** Without the members that hold nothing. */
const held = <T extends Readonly<Record<string, unknown>>>(
  value: T,
): { [K in keyof T]?: Exclude<T[K], undefined> } =>
  Object.fromEntries(Object.entries(value).filter(([, one]) => one !== undefined)) as {
    [K in keyof T]?: Exclude<T[K], undefined>;
  };

const SCHEMA = /^omniview\.release\/v1$/u;
const HASH = /^[0-9a-f]{64}$/u;
const VERSION = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/u;
const KINDS: readonly Kind[] = [
  'new',
  'improved',
  'changed',
  'fixed',
  'removed',
  'deprecated',
  'security',
  'known',
];
const WHEN = ['before', 'after'] as const;
const SEVERITIES = ['low', 'medium', 'high', 'critical'] as const;
const PLATFORMS: readonly Platform[] = ['macos', 'windows', 'linux'];

function mediaOf(value: unknown): Media | undefined {
  const { file, width, height, bytes, sha256 } = record(value);
  const [wide, high] = [count(width), count(height)];
  return wide && high && typeof sha256 === 'string' && HASH.test(sha256)
    ? { file: text(file) ?? '', width: wide, height: high, bytes: count(bytes) ?? 0, sha256 }
    : undefined;
}

function metricOf(value: unknown): Change['metric'] {
  const { label, before, after, unit } = record(value);
  const [name, was, now] = [text(label), count(before), count(after)];
  return name === undefined || was === undefined || now === undefined
    ? undefined
    : { label: name, before: was, after: now, unit: text(unit) ?? '' };
}

function changeOf(wire: Wire): Change | undefined {
  const [id, title] = [text(wire.id), text(wire.title)];
  if (id === undefined || title === undefined) {
    return undefined;
  }

  const keys = record(wire.keys);
  const mac = text(keys.mac);
  const callouts = list(wire.callouts).flatMap(({ x, y, text: words }) => {
    const [left, top, said] = [count(x), count(y), text(words)];
    return left === undefined || top === undefined || said === undefined || left > 100 || top > 100
      ? []
      : [{ x: left, y: top, text: said }];
  });
  const platforms = Array.isArray(wire.platforms)
    ? PLATFORMS.filter((one) => (wire.platforms as unknown[]).includes(one))
    : undefined;
  return {
    id,
    title,
    kind: oneOf(KINDS, wire.kind) ?? 'changed',
    area: text(wire.area) ?? '',
    text: text(wire.text) ?? '',
    ...held({
      audience: oneOf(['user', 'plugin-author'], wire.audience),
      platforms,
      breaking: wire.breaking === true ? true : undefined,
      action: text(wire.action),
      when: oneOf(WHEN, wire.when),
      instead: text(wire.instead),
      severity: oneOf(SEVERITIES, wire.severity),
      open: text(wire.open),
      keys: mac === undefined ? undefined : { mac, other: text(keys.other) ?? mac },
      highlight: count(wire.highlight),
      media: mediaOf(wire.media),
      alt: text(wire.alt),
      callouts: callouts.length === 0 ? undefined : callouts,
      metric: metricOf(wire.metric),
      since: text(wire.since),
      fixes: text(wire.fixes),
      replaces: text(wire.replaces),
      removes: text(wire.removes),
    }),
  };
}

function releaseOf(wire: Wire): Release | undefined {
  const version = text(wire.version);
  if (version === undefined || !VERSION.test(version)) {
    return undefined;
  }

  // Of a later format only that there is one, and what it was made from.
  const base = text(wire.base);
  if (!SCHEMA.test(text(wire.schema) ?? '')) {
    return { version, areas: {}, changes: [], partial: true, ...held({ base }) };
  }

  const upkeep = record(wire.maintenance);
  const changes = list(wire.changes).map(changeOf);
  return {
    version,
    areas: Object.fromEntries(
      Object.entries(record(wire.areas)).map(([id, area]) => {
        const { label, icon } = record(area);
        return [id, { label: text(label) ?? id, icon: text(icon) ?? '' }];
      }),
    ),
    changes: changes.flatMap((one) => one ?? []),
    ...held({
      date: text(wire.date),
      headline: text(wire.headline),
      summary: text(wire.summary),
      why: text(wire.why),
      base,
      partial: !Array.isArray(wire.changes) || changes.includes(undefined) ? true : undefined,
      maintenance:
        wire.maintenance === undefined
          ? undefined
          : {
              changes: count(upkeep.changes) ?? 0,
              dependencies: list(upkeep.dependencies).flatMap(({ name, from, to }) => {
                const [what, old, now] = [text(name), text(from), text(to)];
                return what === undefined || old === undefined || now === undefined
                  ? []
                  : [{ name: what, from: old, to: now }];
              }),
            },
    }),
  };
}

/** The releases of the update service's answer, in its order. One of a later format is there with nothing but its version. It throws where one cannot even be named: nobody could say then what is missing. */
export function releasesOf(answer: string): readonly Release[] {
  const value: unknown = JSON.parse(answer);
  return list(value).map((one) => {
    const release = releaseOf(one);
    if (release === undefined) {
      throw new Error('a release in the notes has no version');
    }

    return release;
  });
}

/** Above these a release is more than a page can draw at once, or than anybody means: its Markdown is lighter. */
const MOST = { changes: 300, libraries: 300, amount: 1e12 };

const WORDS = ['area', 'text', 'action', 'instead', 'since', 'fixes', 'replaces', 'removes'];

/** Whether nothing of a change is lost on the way: a word that this Omniview does not know would hide it, or say something else of it. */
const isKnown = (wire: Wire): boolean =>
  oneOf(KINDS, wire.kind) !== undefined &&
  WORDS.every((key) => wire[key] === undefined || typeof wire[key] === 'string') &&
  (wire.breaking === undefined || typeof wire.breaking === 'boolean') &&
  (wire.when === undefined || oneOf(WHEN, wire.when) !== undefined) &&
  (wire.severity === undefined || oneOf(SEVERITIES, wire.severity) !== undefined) &&
  (wire.audience === undefined || wire.audience === 'user' || wire.audience === 'plugin-author') &&
  (wire.platforms === undefined ||
    (Array.isArray(wire.platforms) &&
      wire.platforms.length > 0 &&
      wire.platforms.every((one) => oneOf(PLATFORMS, one) !== undefined))) &&
  (wire.metric === undefined ||
    [metricOf(wire.metric)?.before, metricOf(wire.metric)?.after].every(
      (value) => (value ?? Infinity) <= MOST.amount,
    ));

/** The release that a plugin's publisher sent for a version, where all of it can be read. Anybody can publish one: what is not plainly a whole release of this version is none, and its Markdown is there. */
export function pluginRelease(answer: string | undefined, version: string): Release | undefined {
  if (answer === undefined || answer === '') {
    return undefined;
  }

  try {
    const wire = record(JSON.parse(answer));
    const release = releaseOf(wire);
    // A candidate carries the document of its release.
    return release !== undefined &&
      release.partial !== true &&
      // A person wrote its notes, and an older command sent it without them.
      wire.handwritten !== true &&
      (wire.summary ?? '') === (release.summary ?? '') &&
      [version, version.split('-')[0]].includes(release.version) &&
      list(wire.changes).every(isKnown) &&
      release.changes.length <= MOST.changes &&
      (release.maintenance?.dependencies?.length ?? 0) <= MOST.libraries &&
      (release.maintenance?.dependencies?.length ?? 0) ===
        list(record(wire.maintenance).dependencies).length &&
      new Set(release.changes.map(({ id }) => id)).size === release.changes.length
      ? release
      : undefined;
  } catch {
    return undefined;
  }
}

/** The versions that `version` was made from, itself first, as far as `releases` know. */
function lineOf(releases: readonly Release[], version: string): readonly string[] {
  const line: string[] = [];
  for (let at: string | undefined = version; at !== undefined;) {
    const here: string = at;
    line.push(here);
    const base =
      releases.find((release) => release.version === here)?.base ??
      // Nobody wrote of it, or not what it was made from.
      releases
        .map((release) => release.version)
        .filter((other) => compareVersions(other, here) < 0)
        .sort(compareVersions)
        .at(-1);
    at = base !== undefined && compareVersions(base, here) < 0 ? base : undefined;
  }

  return line;
}

/** The notes that were fetched, and those that the running version carries itself, up to its own: of a release whose notes never went out, or that is older than those the service keeps. */
export function withOwn(
  fetched: readonly Release[],
  own: readonly Release[],
  running: string,
): readonly Release[] {
  const whole = new Set(
    fetched.filter(({ partial }) => partial !== true).map(({ version }) => version),
  );
  const ours = own.filter(
    ({ version }) =>
      isRelease(version) && !whole.has(version) && compareVersions(version, running) <= 0,
  );
  const names = new Set(ours.map(({ version }) => version));
  return [...ours, ...fetched.filter(({ version }) => !names.has(version))].sort((a, b) =>
    compareVersions(a.version, b.version),
  );
}

/** Whether they tell all of the way from one version to another: back to the version that both were made from, each release on it once and whole. The service keeps the newest ones, so a long way can begin before them. */
export function tellsAll(releases: readonly Release[], from: string, to: string): boolean {
  const [old, now] = [lineOf(releases, from), lineOf(releases, to)];
  const meet = now.find((version) => old.includes(version));
  if (meet === undefined || !releases.some(({ version }) => version === to)) {
    return false;
  }

  const way = [...now.slice(0, now.indexOf(meet)), ...old.slice(0, old.indexOf(meet))];
  return way.every((version) => {
    const told = releases.filter((release) => release.version === version);
    return told.length === 1 && told.every(({ partial }) => partial !== true);
  });
}
