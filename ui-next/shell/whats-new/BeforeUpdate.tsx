import { Picture, SectionCard } from '@omniviewdev/kit';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { Change, Release } from './core/types';
import { rangeOf } from './core/range';
import { forPerson, highlightsOf, inOrder, isFor, upkeepOf, weightOf } from './core/view';
import { Solo } from './Highlights';
import {
  ChangeRows,
  KindBar,
  LargePicture,
  MaintenanceCard,
  Metric,
  NothingVisible,
  pictureOf,
  Prose,
} from './parts';
import { platformHere } from './words';
import styles from './whatsNew.module.css';

/** The first sentence: the page has the rest once the update is in. */
const gist = (text: string): string => /^.*?[.!?](?=\s|$)/su.exec(text)?.[0] ?? text;

/** The highlights in a row that goes on sideways. */
function Film({
  changes,
  onEnlarge,
}: {
  readonly changes: readonly Change[];
  readonly onEnlarge: (change: Change) => void;
}) {
  return (
    <ul className={styles.film} aria-label="Highlights">
      {changes.map((change) => (
        <li key={change.id}>
          {change.media === undefined ? (
            change.metric === undefined ? null : (
              <Metric metric={change.metric} />
            )
          ) : (
            <Picture
              crop="wide"
              src={pictureOf(change.media)}
              alt={change.alt ?? ''}
              width={change.media.width}
              height={change.media.height}
              onOpen={() => {
                onEnlarge(change);
              }}
            />
          )}
          <h4 className={styles.name}>{change.title}</h4>
          <Prose text={gist(change.text)} />
        </li>
      ))}
    </ul>
  );
}

/** What the person has to do for this update, and whether it is before it or after. */
function Steps({ changes }: { readonly changes: readonly Change[] }) {
  const steps = changes
    .filter(({ action }) => action !== undefined)
    .sort((a, b) => Number(b.when === 'before') - Number(a.when === 'before'));
  return steps.length === 0 ? null : (
    <SectionCard title="To do" level={3} count={steps.length} mark={{ icon: 'status-warning' }}>
      <ul className={styles.steps}>
        {steps.map(({ id, title, action = '', when }) => (
          <li key={id}>
            <div>
              <h4 className={styles.name}>{title}</h4>
              <Prose text={action} />
            </div>
            <span className={styles.when}>{when === 'before' ? 'Before' : 'After'}</span>
          </li>
        ))}
      </ul>
    </SectionCard>
  );
}

/** What the version that runs has and the one on offer does not: a fix of a patch that came after it was made. */
function Missing({ changes }: { readonly changes: readonly Change[] }) {
  return changes.length === 0 ? null : (
    <SectionCard title="Not in this update" level={3} count={changes.length}>
      <ul className={styles.plain}>
        {changes.map(({ id, title }) => (
          <li key={id}>{title}</li>
        ))}
      </ul>
    </SectionCard>
  );
}

const here = platformHere();
const read = (releases: readonly Release[], from: string, to: string) =>
  rangeOf(releases, from, to, isFor(here));

export type BeforeUpdateProps = {
  readonly releases: readonly Release[] | 'reading';
  /** The version that runs, and the one that is offered. */
  readonly from: string;
  readonly to: string;
  readonly all: boolean;
};

/** What an update brings, in the dialog that offers it. The bar stands from the start, so nothing above the notes moves when they come. */
export function BeforeUpdate({ releases, from, to, all }: BeforeUpdateProps) {
  const [large, setLarge] = useState<Change | undefined>(undefined);
  const range = useMemo(
    () => (releases === 'reading' ? undefined : read(releases, from, to)),
    [releases, from, to],
  );
  // The button that asked for all of them is gone: the focus goes to what it brought.
  const list = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (all) {
      list.current?.focus();
    }
  }, [all]);
  if (range === undefined) {
    return (
      <div className={styles.offer} aria-busy>
        <KindBar changes={[]} pending />
      </div>
    );
  }

  const changes = forPerson(range.changes, here);
  const missing = <Missing changes={forPerson(range.missing, here)} />;
  const highlights = highlightsOf(changes, range.passed);
  const weight = weightOf(changes);
  const upkeep = (
    <MaintenanceCard
      upkeep={upkeepOf(range.passed)}
      why={range.passed.flatMap(({ why }) => (why === undefined ? [] : [why]))}
    />
  );
  if (weight === 'none') {
    return (
      <NothingVisible>
        {missing}
        {upkeep}
      </NothingVisible>
    );
  }

  const [first] = highlights;
  const listed = weight === 'full' ? changes : changes.filter((change) => change !== first);
  return (
    <div className={styles.offer}>
      <KindBar changes={changes} />
      {weight === 'full' ? <Film changes={highlights} onEnlarge={setLarge} /> : null}
      {weight === 'one' && first !== undefined ? (
        <Solo change={first} onEnlarge={setLarge} />
      ) : null}
      <Steps changes={changes} />
      {missing}
      {(all || weight !== 'full') && listed.length > 0 ? (
        <div ref={list} className={styles.list} role="group" aria-label="Changes" tabIndex={-1}>
          <SectionCard title="Changes" level={3} count={listed.length}>
            <ChangeRows changes={inOrder(listed)} onEnlarge={setLarge} />
          </SectionCard>
        </div>
      ) : null}
      {all || weight !== 'full' ? upkeep : null}
      <LargePicture
        change={large}
        onClose={() => {
          setLarge(undefined);
        }}
      />
    </div>
  );
}

/** Whether the dialog leaves out changes until it is asked for all of them. */
export function holdsBack(releases: readonly Release[], from: string, to: string): boolean {
  try {
    return weightOf(forPerson(read(releases, from, to).changes, here)) === 'full';
  } catch {
    // What cannot be read is not drawn either.
    return false;
  }
}
