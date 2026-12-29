import { Avatar, Icon, StatusMark } from '@omniviewdev/kit';
import { useSyncExternalStore, type ReactNode } from 'react';
import { CutName } from '../CutName';
import { Plate } from '../Plate';
import type { ShellLaneFace } from '../registration';
import { HOME } from './PageScope';
import { PlaceTile } from './Places';
import { Switcher } from './Switcher';
import styles from './TabRow.module.css';
import type { PlacesSource, SwitcherRow } from './types';

function Inside({
  tile,
  name,
  under,
}: {
  readonly tile: ReactNode;
  readonly name: string;
  readonly under?: ReactNode;
}) {
  return (
    <>
      <span className={styles.tile}>{tile}</span>
      <span className={styles.words}>
        <span className={styles.title}>
          <CutName text={name} variant="title" />
        </span>
        {under === undefined ? null : <span className={styles.under}>{under}</span>}
      </span>
    </>
  );
}

/** What the connection on screen says of itself where that is not that it is well: what it waits for, else its state. */
function stateOf(face: ShellLaneFace | undefined) {
  const { picker } = face ?? {};
  if (picker?.pending !== undefined) {
    return { role: 'progress' as const, word: `Connecting to ${picker.pending.label}` };
  }

  const state = picker?.options.find(({ id }) => id === picker.current)?.state;
  return state === undefined || ['healthy', 'info', 'running'].includes(state.role)
    ? undefined
    : state;
}

/** What heads the tabs: the place that they are of, and the way to any other. */
export function HeaderCell({
  places,
  face,
}: {
  readonly places: PlacesSource;
  /** The connection as the page on screen says it, with what can be done with it. Absent: the page is read in none, or has not said it. */
  readonly face: ShellLaneFace | undefined;
}) {
  const { chosen } = useSyncExternalStore(places.subscribe, places.getSnapshot);
  const { picker } = face ?? {};
  // A page that waits for a choice stands in the place of its app, says that nothing is chosen, and the choice fills it.
  const waits =
    picker?.many === undefined && picker !== undefined && chosen?.identity === undefined;
  const fill = waits
    ? ({ key }: SwitcherRow): boolean => {
        if (picker.options.some(({ id }) => id === key)) {
          picker.onChoose(key);
          return true;
        }

        return false;
      }
    : undefined;
  const state = stateOf(face);
  const name = waits ? (face?.text ?? '') : (chosen?.name ?? HOME);
  // Its environment is what a person must not miss: production has a plate, which stays beside a state; any other word stands in the line.
  const { environment } = chosen ?? {};
  const plate =
    environment === undefined || environment.production === false ? null : (
      <Plate environment={environment} />
    );
  const word = plate === null ? chosen?.word : undefined;
  const chosenApp = chosen === undefined || chosen.name === chosen.app ? undefined : chosen.app;
  const app = chosenApp && [word, chosenApp].filter(Boolean).join(' · ');
  return (
    <Switcher
      places={places}
      acts={waits ? [] : (picker?.actions ?? [])}
      name={name}
      said={
        [environment?.word ?? word, state?.word ?? chosenApp].filter(Boolean).join(', ') ||
        undefined
      }
      asked={picker?.asked}
      fill={fill}
    >
      <Inside
        tile={
          waits && face?.identity !== undefined ? (
            <Avatar identity={face.identity} size={24} />
          ) : chosen === undefined ? (
            <Icon name="house" size={20} />
          ) : (
            <PlaceTile place={chosen} size={24} />
          )
        }
        name={name}
        under={
          state === undefined ? (
            plate === null ? (
              app
            ) : (
              <>
                {plate}
                <span className={styles.state}>{app}</span>
              </>
            )
          ) : (
            <>
              {plate}
              {word === undefined ? null : `${word} · `}
              <StatusMark role={state.role} />
              <span className={styles.state}>{state.word}</span>
            </>
          )
        }
      />
      {/* Mounted before the state changes, so that a change is announced. */}
      <span className={styles.live} aria-live="polite">
        {state === undefined ? '' : `${name}: ${state.word}`}
      </span>
    </Switcher>
  );
}
