import { Avatar, Icon, StatusMark, tip } from '@omniviewdev/kit';
import { useSyncExternalStore, type ReactNode } from 'react';
import { placeEnds } from '../core/title';
import { CutName } from '../CutName';
import { saidOf } from '../doubt';
import { Plate } from '../Plate';
import type { ShellLaneFace } from '../registration';
import { HOME } from './PageScope';
import { PlaceTile } from './Places';
import { Switcher } from './Switcher';
import styles from './TabRow.module.css';
import type { PlacesSource, SwitcherRow } from './types';
import { useStillCuts } from './useStillCuts';

/** There may be no room for the one that a list is named by: its end gives way then, and it has one ellipsis, not two. The first stays where the name without it is another's. */
function onceCut(name: string, rest: string, others: readonly string[]): string {
  const bare = name.replace(/^…/, '');
  return others.includes(bare.slice(0, -rest.length)) ? name : bare;
}

function Inside({
  tile,
  several = false,
  name,
  parts,
  rest,
  full,
  others = [],
  under,
}: {
  readonly tile: ReactNode;
  /** The tile is two. */
  readonly several?: boolean;
  readonly name: string;
  /** Its cut beside one of the places that it would look like (`CutName`). */
  readonly parts?: readonly string[] | undefined;
  /** How many more there are than the one it names (`Place.several`), and the names of all. */
  readonly rest?: string | undefined;
  readonly full?: string | undefined;
  /** The names of the places. */
  readonly others?: readonly string[] | undefined;
  readonly under?: ReactNode;
}) {
  return (
    <>
      <span className={styles.tile} data-several={several ? '' : undefined}>
        {tile}
      </span>
      <span className={styles.words}>
        <span className={styles.title} {...(rest === undefined ? {} : tip(full ?? name))}>
          <CutName
            text={rest === undefined ? name : onceCut(name, rest, others)}
            parts={parts}
            rest={rest}
            variant="title"
          />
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

/** The most characters of a name that the header has room for. */
const HEADED = 20;

/** What heads the tabs: the place that they are of, and the way to any other. */
export function HeaderCell({
  places,
  face,
}: {
  readonly places: PlacesSource;
  /** The connection as the page on screen says it, with what can be done with it. Absent: the page is read in none, or has not said it. */
  readonly face: ShellLaneFace | undefined;
}) {
  const { chosen, units, starting } = useSyncExternalStore(places.subscribe, places.getSnapshot);
  const all = units.flatMap((unit) => unit.places.map((place) => place.name));
  const { cuts, hold, free } = useStillCuts(all, HEADED, placeEnds);
  const { picker } = face ?? {};
  const one = picker?.many === undefined && picker !== undefined && chosen?.several === undefined;
  // A page that waits for a choice stands in the place of its app, says that nothing is chosen, and the choice fills it.
  const waits = one && chosen?.identity === undefined;
  // So does it fill one whose connection is not in the list any more, which keeps its place.
  const fill =
    waits || (one && picker.current === undefined)
      ? ({ key }: SwitcherRow): boolean => {
          if (picker.options.some(({ id }) => id === key)) {
            picker.onChoose(key);
            return true;
          }

          return false;
        }
      : undefined;
  const state =
    starting === undefined
      ? stateOf(face)
      : { role: 'progress' as const, word: `Connecting to ${starting}` };
  const name = waits ? (face?.text ?? '') : (chosen?.name ?? HOME);
  // Its environment is what a person must not miss: production has a plate, which stays beside a state; any other word stands in the line.
  const { environment, several } = chosen ?? {};
  const marked = several?.marked;
  const says = saidOf(marked?.environment);
  const part =
    marked === undefined || several === undefined || marked.count === several.count
      ? undefined
      : `${String(marked.count)} of ${String(several.count)}`;
  const plate =
    marked !== undefined ? (
      <Plate environment={marked.environment} of={part} />
    ) : environment === undefined || environment.production === false ? null : (
      <Plate environment={environment} />
    );
  const word = plate === null ? chosen?.word : undefined;
  // Beside `2 of 3` there is no room for it.
  const chosenApp =
    chosen === undefined || chosen.name === chosen.app || part !== undefined
      ? undefined
      : chosen.app;
  const app = chosenApp && [word, chosenApp].filter(Boolean).join(' · ');
  return (
    <Switcher
      onOver={(over) => {
        (over ? hold : free)();
      }}
      places={places}
      acts={waits ? [] : (picker?.actions ?? [])}
      name={waits ? name : (chosen?.full ?? name)}
      said={
        [
          environment?.word ?? word,
          marked && `${says?.word ?? ''} ${String(marked.count)} of ${String(several?.count ?? 0)}`,
          marked && says?.doubt,
          ...(several?.tiles ?? []).map(
            ({ identity, mark }) => mark && `${identity.name}: ${mark.word}`,
          ),
          state?.word ?? chosenApp,
        ]
          .filter(Boolean)
          .join(', ') || undefined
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
        several={several !== undefined && several.tiles.length > 1}
        name={name}
        parts={cuts.get(name)}
        rest={several?.rest}
        full={chosen?.full}
        others={all}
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
              <span className={styles.state} data-shell-part="headerState">
                {starting === undefined || plate === null ? state.word : `${starting}…`}
              </span>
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
