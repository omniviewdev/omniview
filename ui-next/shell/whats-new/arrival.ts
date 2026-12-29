import type { NoticesStore } from '../../shell';
import { compareVersions, heldBy, isRelease, knownVersion, NEXT, rangeOf } from './core/range';
import type { Platform, Release } from './core/types';
import {
  announce,
  highlightsOf,
  inOrder,
  isFor,
  isMinor,
  stepsOf,
  type NewsSetting,
} from './core/view';
import { loadSeen, writeSeen, type Seen } from './seen';

// What the window says once after an update: a tab, a notice, or nothing. Told against the version that ran before, however the new one came.

type Notices = Pick<NoticesStore, 'notify' | 'remove' | 'getSnapshot'>;

const TITLE = /^Omniview \S+ is installed$/u;
/** The change that brought this memory. A computer that ran Omniview and kept no version ran one from before it. */
const MEMORY = 'whats-new';
/** The last version of the interface before this one: it saved the window's state under other names. */
const OLD_INTERFACE = '0.36.0';

export type Arrival = {
  readonly version: string;
  /** This window saved a session before: it ran 0.37.0 or later. Undefined: its session could not be read. */
  readonly hasRunBefore: boolean | undefined;
  /** Nothing was typed or pressed in the window yet: a tab that opens takes nothing away. */
  readonly untouched: () => boolean;
  /** This window ran the interface before 0.37.0. */
  readonly ranOldInterface: () => Promise<boolean>;
  readonly releases: () => Promise<readonly Release[]>;
  readonly setting: () => Promise<NewsSetting | undefined>;
  readonly platform: Platform;
  readonly notices: Notices;
  /** Opens the page. False: the window did not take it. */
  readonly open: () => boolean;
};

const newer = (a: string, b: string): string => (compareVersions(a, b) >= 0 ? a : b);

/** What is kept once `version` runs. The page reads it the same way, so that it never shows the update before this one. */
export function movedOn(seen: Seen | undefined, version: string): Seen | undefined {
  if (seen === undefined || seen.version === version) {
    return seen;
  }

  // An update that was not told is told with the next one.
  const isBehind = seen.untold === true;
  const newest = isBehind ? seen.newest : newer(seen.newest ?? seen.version, seen.version);
  const isNews =
    isBehind || !isRelease(version) || newest === undefined || compareVersions(version, newest) > 0;
  const from = isBehind ? seen.from : isNews ? newest : seen.version;
  return {
    version,
    ...(from === undefined ? {} : { from }),
    ...(newest === undefined ? {} : { newest }),
    ...(isNews
      ? { untold: true }
      : {
          // One that was passed before its steps were said does not count as one that was there.
          back: seen.back ?? [
            ...new Set([seen.version, seen.from, newest].filter((had) => had !== undefined)),
          ],
        }),
    ...(seen.toDo === undefined ? {} : { toDo: seen.toDo }),
    done: seen.done,
  };
}

/** The version that a computer ran which kept none. */
const beforeMemory = (releases: readonly Release[], to: string): string | undefined => {
  const at = releases.find(({ changes }) => changes.some(({ id }) => id === MEMORY))?.version ?? to;
  const first = at === NEXT || compareVersions(at, to) > 0 ? to : at;
  return (
    releases.find(({ version }) => version === first)?.base ??
    releases
      .map(({ version }) => version)
      .filter((version) => compareVersions(version, first) < 0)
      .sort(compareVersions)
      .at(-1)
  );
};

/** What a version asks for that none of those had which this computer came back from. */
function stepsOfBack(
  releases: readonly Release[],
  version: string,
  back: readonly string[],
): Release['changes'] {
  // A build knows what came out before it: of a version after it, its notes can only say where that line began.
  const isKnown = (one: string): boolean =>
    compareVersions(one, version) <= 0 || releases.some((release) => release.version === one);
  const known = back.filter(isKnown);
  const from = known.length > 0 ? known : [version.replace(/\.\d+$/u, '.0')];
  const [to, ...were] = [version, ...from].map((one) => knownVersion(releases, one));
  const had = new Set(
    were.flatMap((one) => (one === undefined ? [] : heldBy(releases, one).map(({ id }) => id))),
  );
  return to === undefined || had.size === 0
    ? []
    : stepsOf(heldBy(releases, to).filter(({ id }) => !had.has(id)));
}

export async function tellArrival({
  version,
  hasRunBefore,
  untouched,
  ranOldInterface,
  releases: load,
  setting,
  platform,
  notices,
  open,
}: Arrival): Promise<void> {
  // The buttons of a notice from an earlier start do nothing any more.
  const { active, recent } = notices.getSnapshot();
  const old = [...active, ...recent].filter(({ name }) => TITLE.test(name));
  const wasUnread = old.some(({ read }) => !read);
  // Once it is known what takes their place: an app that is closed before that still has them.
  const clear = (): void => {
    for (const { id } of old) {
      notices.remove(id);
    }
  };

  // Where what was told, or whether this computer ran Omniview, cannot be read, nothing is judged and nothing written: the next start decides. A record that cannot be read rejects here.
  const kept = await loadSeen();
  if (kept === undefined && hasRunBefore === undefined) {
    return;
  }

  const isOld = kept === undefined && !hasRunBefore && (await ranOldInterface());
  if (kept === undefined && !hasRunBefore && !isOld) {
    await writeSeen({ version, done: [] });
    clear();
    return;
  }

  const seen = movedOn(kept, version) ?? {
    version,
    ...(isOld ? { from: OLD_INTERFACE } : {}),
    untold: true,
    done: [],
  };
  if (seen !== kept) {
    await writeSeen(seen);
  }

  const tell = (title: string, detail: string): void => {
    notices.notify({
      title: `Omniview ${title} is installed`,
      detail,
      severity: 'info',
      initiator: 'system',
      actions: [
        {
          id: 'whats-new',
          label: 'What’s new',
          primary: true,
          run: () => {
            open();
          },
        },
      ],
    });
  };
  const counts = isFor(platform);
  const isOpen = ({ id }: Release['changes'][number]): boolean => !seen.done.includes(id);
  /** What earlier updates left to do, if the version that runs has it. */
  const left = (releases: readonly Release[]): Release['changes'] =>
    stepsOf(
      heldBy(releases, knownVersion(releases, version) ?? NEXT)
        .filter(counts)
        .filter((change) => seen.toDo?.includes(change.id) === true && isOpen(change)),
    );
  const titles = (changes: Release['changes']): string =>
    changes
      .slice(0, 2)
      .map(({ title }) => title)
      .join(', ');

  // A nightly is not told: it would be, every night. The release after it still is, against the last one that ran here.
  if (seen.untold !== true || !isRelease(version)) {
    const back = isRelease(version) ? seen.back : undefined;
    const releases = wasUnread || back !== undefined ? await load() : [];
    let owed =
      back === undefined
        ? []
        : stepsOfBack(releases, version, back).filter(
            (step) => counts(step) && isOpen(step) && seen.toDo?.includes(step.id) !== true,
          );
    if (back !== undefined) {
      const { back: pending, ...rest } = (await loadSeen()) ?? seen;
      // Another window said it, or nothing can be kept: it would be said at every start.
      const isKept =
        pending !== undefined &&
        rest.version === version &&
        (await writeSeen({ ...rest, toDo: [...(rest.toDo ?? []), ...owed.map(({ id }) => id)] }));
      owed = isKept ? owed : [];
    }

    // Told, and not read: what a person has to do is said again.
    const steps = [...owed, ...(wasUnread ? left(releases) : [])];
    clear();
    if (steps.length > 0) {
      tell(version, `To do: ${titles(steps)}`);
    }

    return;
  }

  const releases = await load();
  const to = knownVersion(releases, version);
  const from =
    seen.from === undefined
      ? to === undefined
        ? undefined
        : beforeMemory(releases, to)
      : isRelease(seen.from)
        ? seen.from
        : knownVersion(releases, seen.from);
  const range =
    to === undefined || from === undefined ? undefined : rangeOf(releases, from, to, counts);
  const changes = range?.changes.filter(counts) ?? [];
  const how =
    from === undefined
      ? 'nothing'
      : announce(changes, { minor: isMinor(from, version), setting: await setting() });

  // Last: whoever comes second finds it told, and a window that was closed on the way tells it at its next start.
  const now = await loadSeen();
  clear();
  if (now?.version !== version) {
    // Written a moment ago, and not there: another window of another version, or a slot that does not answer with what it holds.
    console.warn('[whats-new] the record is not the one just written, so nothing is told');
    return;
  }

  // Where nothing can be kept, nothing is told: it would be at every start. So that is found out first.
  if (now.untold !== true || !(await writeSeen(now))) {
    return;
  }

  const { untold: _, ...rest } = now;
  const brought = stepsOf(changes);
  // A tab that the window refuses leaves the notice.
  const isOpened = how === 'tab' && untouched() && open();
  await writeSeen({
    ...rest,
    toDo: [...new Set([...(rest.toDo ?? []), ...brought.map(({ id }) => id)])],
    ...(from === undefined ? {} : { from }),
    newest: newer(rest.newest ?? version, version),
  });
  if (isOpened) {
    return;
  }

  // The notice that this one takes the place of was not read.
  const still = wasUnread ? left(releases) : [];
  const steps = [...brought.filter(isOpen), ...still];
  if (how !== 'nothing' || still.length > 0) {
    const highlights = highlightsOf(changes, range?.passed ?? []);
    tell(
      version,
      steps.length > 0
        ? `To do: ${titles(steps)}`
        : titles(highlights.length > 0 ? highlights : inOrder(changes)),
    );
  }
}
