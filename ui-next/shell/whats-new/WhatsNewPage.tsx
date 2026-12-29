import {
  Checkbox,
  EmptyState,
  LoadingBody,
  Picture,
  SectionCard,
  Select,
  Sheet,
  Text,
} from '@omniviewdev/kit';
import { use, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { releases } from 'virtual:releases';
import { openExternal } from '../openExternal';
import { useReportSettled } from '../tabs/settle';
import { UpdatesContext } from '../updates/context';
import { AllChanges } from './AllChanges';
import { movedOn } from './arrival';
import { compareVersions, heldBy, isRelease, knownVersion, NEXT, rangeOf } from './core/range';
import type { Change, Release } from './core/types';
import { forPerson, highlightsOf, isFor, stepsOf, upkeepOf, weightOf } from './core/view';
import { Highlights } from './Highlights';
import {
  ChangeRows,
  KindBar,
  MaintenanceCard,
  NothingVisible,
  OpenButton,
  pictureOf,
  Prose,
  type Opener,
} from './parts';
import { changeSeen, hasReadSeen, loadSeen, readSeen, subscribeSeen } from './seen';
import { platformHere } from './words';
import styles from './whatsNew.module.css';

const NOTES = 'https://github.com/omniviewdev/omniview/releases';

/** The steps after an update, ticked off as they are done. */
function Steps({
  steps,
  done,
  opener,
}: {
  readonly steps: readonly Change[];
  readonly done: readonly string[];
  readonly opener: Opener;
}) {
  return (
    <SectionCard
      title="To do"
      level={3}
      count={steps.filter(({ id }) => !done.includes(id)).length}
      mark={{ icon: 'status-warning' }}
    >
      <ul className={styles.steps}>
        {steps.map((change) => (
          <li key={change.id} data-done={done.includes(change.id) ? '' : undefined}>
            <div>
              <Checkbox
                label={change.title}
                checked={done.includes(change.id)}
                onCheckedChange={(on) => {
                  void changeSeen((seen) => {
                    const others = seen.done.filter((id) => id !== change.id);
                    return { ...seen, done: on ? [...others, change.id] : others };
                  });
                }}
              />
              <Prose text={change.action ?? ''} />
            </div>
            <OpenButton change={change} opener={opener} size="row" />
          </li>
        ))}
      </ul>
    </SectionCard>
  );
}

const nameOf = (version: string): string => (version === NEXT ? 'Unreleased' : version);

function Versions({
  from,
  passed,
}: {
  readonly from: string;
  readonly passed: readonly Release[];
}) {
  return (
    <ol className={styles.track} aria-label="Versions">
      {[from, ...passed.map(({ version }) => version)].map((version) => (
        <li key={version}>{nameOf(version)}</li>
      ))}
    </ol>
  );
}

export type WhatsNewProps = {
  /** What opens a page that a change names. */
  readonly opener: Opener;
  readonly releases: readonly Release[];
  /** The version that runs. Absent: the newest the notes know. */
  readonly running: string | undefined;
};

/** What the running version brought since the one before the last update, or what one release brought. */
export function WhatsNew({ opener, releases, running }: WhatsNewProps) {
  const current =
    running === undefined
      ? releases.findLast(({ version }) => isRelease(version))?.version
      : knownVersion(releases, running);
  // A build can hold what waits for the release after it.
  const versions = useMemo(
    () =>
      releases
        .map(({ version }) => version)
        .filter((version) => current === undefined || compareVersions(version, current) <= 0)
        .sort(compareVersions),
    [releases, current],
  );
  const before = (version: string): string | undefined =>
    releases.find((release) => release.version === version)?.base ??
    versions.findLast((other) => compareVersions(other, version) < 0);
  const kept = useSyncExternalStore(subscribeSeen, readSeen);
  // A page that was open when the window closed is drawn before the update is told: it shows the same one.
  const seen = running === undefined ? kept : movedOn(kept, running);
  const [doneBefore] = useState(() => kept?.done ?? []);
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const [large, setLarge] = useState<Change | undefined>(undefined);
  const to = picked ?? current;
  if (to === undefined) {
    return (
      <EmptyState
        icon="rocket"
        title={running === undefined ? 'No release notes' : `No release notes for ${running}`}
        action={{
          label: 'Open on GitHub',
          onSelect: () => {
            void openExternal(NOTES);
          },
        }}
      />
    );
  }

  const here = platformHere();
  const counts = isFor(here);
  const known = (version: string | undefined): string | undefined =>
    version === undefined || isRelease(version) ? version : knownVersion(releases, version);
  const since = known(seen?.from);
  const isUpdate = picked === undefined && since !== undefined && compareVersions(since, to) < 0;
  const from = (isUpdate ? since : before(to)) ?? to;
  const range = rangeOf(releases, from, to, counts);
  const changes = forPerson(range.changes, here);
  const areas = Object.assign(
    {},
    ...range.passed.map((release) => release.areas),
  ) as Release['areas'];
  const weight = weightOf(changes);
  // Those of this update, and those of the ones before it that were not done yet, if this version still has them.
  const done = seen?.done ?? [];
  const isToDo = ({ id }: Change): boolean => seen?.toDo?.includes(id) === true;
  // Until it is told, all of them. Afterwards those that were: on the way forward again after a way back, a person has done them or never had to.
  const brought = isUpdate
    ? stepsOf(changes).filter((step) => seen?.untold === true || isToDo(step))
    : [];
  const left =
    picked === undefined
      ? stepsOf(forPerson(heldBy(releases, to), here)).filter(
          (step) =>
            isToDo(step) &&
            !doneBefore.includes(step.id) &&
            brought.every(({ id }) => id !== step.id),
        )
      : [];
  const steps = [...brought, ...left];
  const tools = { opener, onEnlarge: setLarge };
  const upkeep = (
    <MaintenanceCard
      upkeep={upkeepOf(range.passed)}
      why={range.passed.flatMap(({ why }) => (why === undefined ? [] : [why]))}
    />
  );
  return (
    <div className={styles.page}>
      <header className={styles.header}>
        <div>
          <Text as="h2" variant="heading">
            {to === NEXT ? 'Omniview' : `Omniview ${to}`}
          </Text>
          <Versions from={from} passed={range.passed} />
        </div>
        <Select
          label="Version"
          value={to}
          onValueChange={(version) => {
            setPicked(version === current ? undefined : version);
          }}
          options={versions
            .toReversed()
            .map((version) => ({ value: version, label: nameOf(version) }))}
        />
      </header>
      {steps.length === 0 ? null : <Steps steps={steps} done={done} opener={opener} />}
      {weight === 'none' ? <NothingVisible>{upkeep}</NothingVisible> : null}
      {weight === 'quiet' ? (
        <>
          <KindBar changes={changes} />
          <SectionCard title="Changes" level={3} count={changes.length}>
            <ChangeRows changes={changes} {...tools} />
          </SectionCard>
          {upkeep}
        </>
      ) : null}
      {weight === 'one' || weight === 'full' ? (
        <>
          <Highlights
            key={`${from}/${to}`}
            changes={highlightsOf(changes, range.passed)}
            icons={(area) => areas[area]?.icon}
            {...tools}
          />
          <AllChanges
            key={`all/${from}/${to}`}
            changes={changes}
            folded={forPerson(range.folded, here)}
            areas={areas}
            {...tools}
          >
            {upkeep}
          </AllChanges>
        </>
      ) : null}
      {large?.media === undefined ? null : (
        <Sheet
          title={large.title}
          size="settings"
          onClose={() => {
            setLarge(undefined);
          }}
        >
          <div className={styles.large}>
            <div style={{ '--_ratio': large.media.width / large.media.height }}>
              <Picture
                src={pictureOf(large.media)}
                alt={large.alt ?? ''}
                width={large.media.width}
                height={large.media.height}
              />
            </div>
          </div>
        </Sheet>
      )}
    </div>
  );
}

const NO_UPDATES = { subscribe: () => () => undefined, getSnapshot: () => undefined };

export default function WhatsNewPage({ opener }: Pick<WhatsNewProps, 'opener'>) {
  const updates = use(UpdatesContext)?.updates ?? NO_UPDATES;
  const state = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  const running = state?.status?.version;
  // What was told is the host's to say. Read again when the window comes to the front: another one can have ticked a step.
  const [isLoaded, setLoaded] = useState(hasReadSeen);
  useEffect(() => {
    const read = (): void => {
      void loadSeen()
        .catch((error: unknown) => {
          console.warn('[whats-new] what was told could not be read', error);
        })
        .finally(() => {
          setLoaded(true);
        });
    };

    read();
    window.addEventListener('focus', read);
    return () => {
      window.removeEventListener('focus', read);
    };
  }, []);
  // Which version runs is asked once, and comes soon or not at all.
  const isReading =
    !isLoaded || (state !== undefined && state.status === undefined && state.error === '');
  useReportSettled(!isReading);
  return isReading ? (
    <LoadingBody label="Loading What’s new" columns={1} />
  ) : (
    <WhatsNew opener={opener} releases={releases} running={running === '' ? undefined : running} />
  );
}
