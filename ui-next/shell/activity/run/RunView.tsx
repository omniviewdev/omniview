import { ActivityTrack, Button, Disclosure, Icon, IconButton, tip, useAge } from '@omniviewdev/kit';
import { useState, type MouseEvent } from 'react';
import type { Operation } from '../../panel/operations/types';
import type { Subject } from '../../panel/subject';
import { ANSWER, CANCELING, ENDED, OPEN_ICON, OPENING_RETRY } from '../../panel/operations/words';
import { endedWhen, nameOf, reachedOf, trackOf } from '../model';
import { OperationState } from '../OperationState';
import { clock, RUN_FACES, runningFor, type RunDetail, type RunItem } from './model';
import { placeOf } from './StopQuestion';
import styles from './RunView.module.css';

/** What a person can do with a run. Only Stop changes anything, and it asks first. */
export type RunCommands = {
  /** Brings the question the run waits for to the front. */
  readonly answer: (row: Operation) => void;
  readonly stop: (row: Operation) => void;
  readonly retry: (row: Operation) => void;
  /** Opens what the run is about: its object, else its connection or plugin. */
  readonly open: (of: { readonly subject?: Subject | undefined }, event: MouseEvent) => void;
};

/** What Open goes to, by its name. */
export const openLabel = (row: Operation): string => `Open ${row.subject?.kind === 'resource' ? row.subject.address.id : (row.target ?? row.source.name)}`;

function Item({ item, commands }: { readonly item: RunItem; readonly commands: RunCommands }) {
  const face = RUN_FACES[item.state];
  return (
    <li className={styles.item} data-state={item.state}>
      <span className={styles.mark} role="img" aria-label={face.word}><Icon name={item.state === 'failed' ? 'status-error' : item.state === 'blocked' ? 'status-warning' : item.state === 'done' ? 'status-success' : item.state === 'running' ? 'loader-circle' : item.state === 'waiting' ? 'clock' : 'circle-minus'} /></span>
      {item.subject === undefined ? <span className={styles.name} data-ov-clip="">{item.title}</span> : <button type="button" tabIndex={0} className={styles.link} data-ov-clip="" onClick={(event) => {
        commands.open(item, event);
      }}>{item.title}</button>}
      <span className={styles.reason}>{item.reason ?? (item.state === 'failed' ? face.word : '')}</span>
      <span className={styles.message} data-ov-clip="" {...tip(item.raw)}>{item.message}</span>
    </li>
  );
}

export type RunViewProps = {
  readonly row: Operation;
  /** What the run is made of. Absent: nobody says. */
  readonly run: RunDetail | undefined;
  readonly commands: RunCommands;
  readonly onClose: () => void;
};

/** One run, beside the list. What is not known is absent. */
export function RunView({ row, run, commands, onClose }: RunViewProps) {
  const name = nameOf(row);
  const elapsed = useAge(row.active ? row.startedAt : undefined, runningFor);
  const ended = useAge(row.active ? undefined : (row.endedAt ?? row.startedAt), endedWhen);
  // Stop keeps its place when the run ends, so that no other command comes under a pointer that is on its way to it.
  const [stoppable, setStoppable] = useState(row.cancel !== 'none');
  if (!stoppable && row.cancel !== 'none') {
    setStoppable(true);
  }

  const track = trackOf(row);
  const reached = reachedOf(row);
  // What was said in other words: of the run itself, and of the members of a batch.
  const raw = [row.raw, ...(run?.items ?? []).map((item) => (item.raw === undefined ? undefined : `${item.title}: ${item.raw}`))].filter((text) => text !== undefined).join('\n');
  const facts = [placeOf(row), row.source.name, row.actorLabel ?? '', row.attempt !== undefined && row.attempt.number > 1 ? `Attempt ${String(row.attempt.number)}` : ''].filter((fact) => fact !== '');
  return (
    <section className={styles.root} aria-label={name} data-run-shown={row.id}>
      <header className={styles.head}>
        <h2 className={styles.title} data-ov-clip="">{name}</h2>
        <span className={styles.commands}>
          {row.asks ? <Button size="compact" variant="primary" description={name} onClick={() => {
            commands.answer(row);
          }}>{ANSWER}</Button> : null}
          {row.retry === undefined ? null : <Button size="compact" icon="rotate-cw" description={name} disabledReason={row.retry === 'requested' ? OPENING_RETRY : undefined} onClick={() => {
            commands.retry(row);
          }}>Retry</Button>}
          {stoppable ? <Button size="compact" description={name} disabledReason={row.cancel === 'requested' ? CANCELING : row.cancel === 'none' ? ENDED : undefined} onClick={() => {
            commands.stop(row);
          }}>Stop…</Button> : null}
          {row.subject === undefined ? null : <Button size="compact" icon={OPEN_ICON} onClick={(event) => {
            commands.open(row, event);
          }}>{openLabel(row)}</Button>}
          <IconButton icon="close" variant="ghost" size="row" label="Close" data-close="" {...tip('Close')} onClick={onClose} />
        </span>
        <p className={styles.facts}>
          <OperationState row={row} />
          <span className={styles.time} {...tip(row.active || row.endedAt === undefined ? undefined : `Took ${clock(row.endedAt - row.startedAt)}`)}>{row.active ? elapsed : ended}</span>
          {facts.map((fact) => <span key={fact} data-ov-clip="">{fact}</span>)}
        </p>
      </header>
      {row.message === undefined || row.asks ? null : <p className={styles.cause} data-tone={row.state === 'failed' ? 'bad' : undefined}>{row.message}</p>}
      {reached === undefined || reached === row.message ? null : <p className={styles.reached}>{reached}</p>}
      {raw === '' || row.asks ? null : <Disclosure title="Details"><pre className={styles.raw} data-ov-selectable="">{raw}</pre></Disclosure>}
      {track === undefined || row.asks ? null : <div className={styles.progress}><ActivityTrack label={name} total={track.total} parts={track.parts} valueText={track.text} />{track.text === undefined ? null : <span>{track.text}</span>}</div>}
      {run === undefined || run.items.length === 0 ? null : <ul className={styles.items} aria-label="Items">{run.items.map((item) => <Item key={item.id} item={item} commands={commands} />)}</ul>}
      {run === undefined || run.moreItems === 0 ? null : <p className={styles.more}>{`${String(run.moreItems)} more`}</p>}
    </section>
  );
}
