import { ConnectionLabel } from '../../ConnectionLabel';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  ActivityTrack,
  Button,
  createPushLogFeed,
  Disclosure,
  Icon,
  IconButton,
  LogView,
  MissingValue,
  PageHeader,
  tip,
  useAge,
  type IconName,
} from '@omniviewdev/kit';
import type { ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { cleanText } from '../../core/fields/text';
import { OPERATIONS_ICON } from '../../panel/operations/tool';
import type { Operation } from '../../panel/operations/types';
import type { Subject } from '../../panel/subject';
import {
  ANSWER,
  OPEN_ICON,
  OPENING_RETRY,
  ORIGIN_WORDS,
  stopCommand,
  stopHeld,
} from '../../panel/operations/words';
import { endedWhen, faceOf, nameOf, reachedOf, trackOf, workedSince } from '../model';
import { OperationState, stateOf } from '../OperationState';
import { markOf, SourceName } from '../SourceName';
import {
  clock,
  endedAs,
  inTrouble,
  PART_OF,
  partsOf,
  rowsOfPhases,
  RUN_FACES,
  runningFor,
  viewOf,
} from './model';
import { placeOf } from './StopQuestion';
import type { RunDetail, RunGroup, RunItem, RunPhase, RunState } from './types';
import styles from './RunView.module.css';

/** What a person can do with a run. Only Stop changes anything, and it asks first. */
export type RunCommands = {
  /** Brings the question the run waits for to the front. */
  readonly answer: (row: Operation) => void;
  readonly stop: (row: Operation) => void;
  readonly retry: (row: Operation) => void;
  /** Opens what the run is about: its object, else its connection or plugin. */
  readonly open: (
    of: { readonly subject?: Subject | undefined },
    event: MouseEvent | undefined,
  ) => void;
  /** Opens the run as a page of its own. */
  readonly page: (row: Operation, event: MouseEvent) => void;
  /** Opens the sheet of the finding that a fix run was for. */
  readonly finding: (finding: NonNullable<Operation['origin']>['finding']) => void;
  /** Opens a resource that the run names, which is of its plugin and connection. `undefined`: the window has no page for it. */
  readonly link: (
    row: Operation,
    resource: ResourceReference,
  ) => ((event: MouseEvent) => void) | undefined;
};

const NAME = 300;

/** What Open goes to, by its name. */
export const openLabel = (row: Operation): string =>
  `Open ${row.subject?.kind === 'resource' ? cleanText(row.subject.address.id, NAME) : (row.target ?? row.source.name)}`;

const GLYPHS: Readonly<Record<RunState, IconName>> = {
  failed: 'status-error',
  unknown: 'status-warning',
  blocked: 'status-warning',
  done: 'status-success',
  waiting: 'clock',
  running: 'loader-circle',
  skipped: 'circle-minus',
  stopped: 'circle-minus',
  unstarted: 'circle-minus',
};

const Mark = ({ state }: { readonly state: RunState }) => (
  <span className={styles.mark} role="img" aria-label={RUN_FACES[state].word}>
    <Icon name={GLYPHS[state]} />
  </span>
);

function Name({
  row,
  title,
  subject,
  resource,
  commands,
}: {
  readonly row: Operation;
  readonly title: string;
  readonly subject?: Subject | undefined;
  readonly resource?: ResourceReference | undefined;
  readonly commands: RunCommands;
}): ReactNode {
  const go =
    subject !== undefined
      ? (event: MouseEvent) => {
          commands.open({ subject }, event);
        }
      : resource === undefined
        ? undefined
        : commands.link(row, resource);
  return go === undefined ? (
    <span className={styles.name} data-ov-clip="">
      {title}
    </span>
  ) : (
    <button type="button" tabIndex={0} className={styles.link} data-ov-clip="" onClick={go}>
      {title}
    </button>
  );
}

/** Says that a fix of a finding made the run, and opens the finding. It takes the focus as it is pressed, so that the sheet gives it back where a press does not focus a button. */
function OriginLink({
  origin: { kind, finding },
  name,
  open,
}: {
  readonly origin: NonNullable<Operation['origin']>;
  readonly name: string;
  readonly open: RunCommands['finding'];
}) {
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.link}
      aria-label={`${ORIGIN_WORDS[kind]}: ${name}`}
      onClick={(event) => {
        event.currentTarget.focus();
        open(finding);
      }}
    >
      {ORIGIN_WORDS[kind]}
    </button>
  );
}

/** How long a phase took, or takes, beside the time it has. */
function Took({
  phase,
  runEnded,
}: {
  readonly phase: RunPhase;
  /** When the run ended: no phase of it goes on after that. */ readonly runEnded:
    | number
    | undefined;
}) {
  const running = useAge(
    phase.ended === undefined &&
      runEnded === undefined &&
      (phase.state === 'running' || phase.state === 'blocked')
      ? phase.started
      : undefined,
    runningFor,
  );
  if (phase.started === undefined) {
    return null;
  }

  const from = Date.parse(phase.started);
  const to = phase.ended === undefined ? runEnded : Date.parse(phase.ended);
  if (to !== undefined) {
    return <small>{clock(to - from)}</small>;
  }

  return running === '' ? null : (
    <small>
      {phase.until === undefined
        ? running
        : `${running} / ${clock(Date.parse(phase.until) - from)}`}
    </small>
  );
}

function Phases({
  phases,
  more,
  runEnded,
}: {
  readonly phases: readonly RunPhase[];
  readonly more: number;
  readonly runEnded: number | undefined;
}) {
  const rows = useMemo(() => rowsOfPhases(phases), [phases]);
  return (
    <div className={styles.phaseRows}>
      {rows.map(({ title, phases: own }, index) => (
        <div key={own[0]?.id} className={styles.phaseRow}>
          {title === undefined ? null : <span className={styles.phaseTitle}>{title}</span>}
          <ol
            className={styles.phases}
            aria-label={title ?? 'Phases'}
            data-many={own.length > 5 ? '' : undefined}
          >
            {own.map((phase) => {
              const part = PART_OF[phase.state];
              const said = [RUN_FACES[phase.state].word, phase.reason]
                .filter((word) => word !== undefined)
                .join(': ');
              return (
                <li
                  key={phase.id}
                  data-state={phase.state}
                  aria-current={
                    phase.state === 'running' || phase.state === 'blocked' ? 'step' : undefined
                  }
                  {...tip(`${phase.title} · ${said}`)}
                >
                  <ActivityTrack
                    label={phase.title}
                    total={1}
                    parts={part === undefined ? [] : [{ role: part, count: 1, label: '' }]}
                    valueText={said}
                  />
                  <span>{phase.title}</span>
                  <Took phase={phase} runEnded={runEnded} />
                </li>
              );
            })}
            {more === 0 || index < rows.length - 1 ? null : (
              <li className={styles.more}>{`${String(more)} more`}</li>
            )}
          </ol>
        </div>
      ))}
    </div>
  );
}

function Item({
  row,
  item,
  commands,
}: {
  readonly row: Operation;
  readonly item: RunItem;
  readonly commands: RunCommands;
}) {
  return (
    <li className={styles.item} data-state={item.state}>
      <Mark state={item.state} />
      <Name
        row={row}
        title={item.title}
        subject={item.subject}
        resource={item.resource}
        commands={commands}
      />
      <span className={styles.reason}>
        {item.reason ??
          (inTrouble(item) ? RUN_FACES[item.state].word : item.old === true ? 'Old' : '')}
      </span>
      <span className={styles.message} data-ov-clip="" {...tip(item.raw)}>
        {item.message}
      </span>
    </li>
  );
}

function Group({
  row,
  group,
  phase,
  items,
  commands,
}: {
  readonly row: Operation;
  readonly group: RunGroup;
  /** Said where the groups are of more than one phase: an update and its rollback have the same ones. */ readonly phase:
    | string
    | undefined;
  readonly items: readonly RunItem[];
  readonly commands: RunCommands;
}) {
  const [open, setOpen] = useState(false);
  return (
    <li className={styles.group} data-state={group.state}>
      <div className={styles.groupLine}>
        {items.length === 0 ? (
          <span className={styles.noToggle} />
        ) : (
          <button
            type="button"
            tabIndex={0}
            className={styles.toggle}
            aria-label={`Items of ${group.title}`}
            aria-expanded={open}
            onClick={() => {
              setOpen(!open);
            }}
          >
            <Icon name={open ? 'chevron-down' : 'chevron-right'} />
          </button>
        )}
        <Mark state={group.state} />
        <span className={styles.groupName}>
          <Name row={row} title={group.title} resource={group.resource} commands={commands} />
          {group.kind === undefined ? null : <small data-ov-clip="">{group.kind}</small>}
          {phase === undefined ? null : <small data-ov-clip="">{phase}</small>}
        </span>
        <span className={styles.track}>
          <ActivityTrack
            label={group.title}
            total={group.total}
            parts={partsOf(group, items)}
            still={group.total === undefined && !row.active}
          />
        </span>
        <span className={styles.count}>
          {group.total !== undefined ? (
            `${String(group.done ?? 0)} of ${String(group.total)}`
          ) : group.done === undefined ? (
            <MissingValue name="No count" />
          ) : (
            `${String(group.done)} done`
          )}
        </span>
        <span className={styles.reason} data-ov-clip="">
          {items.some((item) => inTrouble(item) && item.reason === group.reason)
            ? group.message
            : [group.reason, group.message].filter((said) => said !== undefined).join(': ')}
        </span>
      </div>
      {open ? (
        <ul className={styles.items}>
          {items.map((item) => (
            <Item key={item.id} row={row} item={item} commands={commands} />
          ))}
        </ul>
      ) : null}
    </li>
  );
}

function Tail({ label, lines }: { readonly label: string; readonly lines: readonly string[] }) {
  const feed = useMemo(() => createPushLogFeed({ state: 'streaming' }), []);
  // The producer sends its last lines whole each time: what is new is what follows the lines that were shown.
  const shown = useRef<readonly string[]>([]);
  const seq = useRef(0);
  useEffect(() => {
    let kept = Math.min(shown.current.length, lines.length);
    while (kept > 0 && !shown.current.slice(-kept).every((line, index) => line === lines[index])) {
      kept -= 1;
    }

    feed.push(
      lines.slice(kept).map((text) => {
        seq.current += 1;
        return { seq: seq.current, source: '', timestamp: '', text, level: undefined };
      }),
    );
    shown.current = lines;
  }, [feed, lines]);
  return <LogView label={label} feed={feed} excerpt={10} wrap />;
}

export type RunViewProps = {
  readonly row: Operation;
  /** How the run stands. Absent: nobody says. */
  readonly run: RunDetail | undefined;
  readonly commands: RunCommands;
  /** Closes the view beside a list. Absent: it is a page of its own, with the page's header. */
  readonly onClose?: (() => void) | undefined;
};

/** One run, whole: beside the list, or as a page. What is not known is absent. */
export function RunView({ row, run: told, commands, onClose }: RunViewProps) {
  const run = useMemo(
    () =>
      told === undefined || row.active
        ? told
        : endedAs(told, row.unfollowed ? 'unknown' : row.state),
    [told, row.active, row.state, row.unfollowed],
  );
  const name = nameOf(row);
  const state = stateOf(row);
  const view = useMemo(() => (run === undefined ? undefined : viewOf(run, told)), [run, told]);
  const elapsed = useAge(row.active ? workedSince(row) : undefined, runningFor);
  const ended = useAge(row.active ? undefined : (row.endedAt ?? row.startedAt), endedWhen);
  // Stop keeps its place when the run ends, so that no other command comes under a pointer that is on its way to it.
  const [command, setCommand] = useState<string>();
  if (row.cancel !== 'none' && command !== stopCommand(row)) {
    setCommand(stopCommand(row));
  }

  const reached = reachedOf(row);
  // What was said in other words: of the run itself, and of the members of a batch.
  const raw = [
    row.raw,
    ...(run?.items ?? []).map((item) =>
      item.raw === undefined ? undefined : `${item.title}: ${item.raw}`,
    ),
  ]
    .filter((text) => text !== undefined)
    .join('\n');
  const took = row.active
    ? elapsed
    : row.endedAt === undefined || row.told !== undefined
      ? ''
      : clock(row.endedAt - workedSince(row));
  const track =
    row.asks === true || (run !== undefined && row.batch?.kind !== 'parent')
      ? undefined
      : trackOf(row);
  const place = placeOf(row);
  const whose =
    row.subject?.kind === 'connection'
      ? { plugin: row.subject.plugin, key: row.subject.connection, name: place }
      : undefined;
  const facts = [
    place,
    row.actorLabel ?? '',
    row.note ?? '',
    row.told !== undefined && row.told.times > 1
      ? `${row.told.times.toLocaleString('en-US')} times`
      : '',
    row.attempt !== undefined && row.attempt.number > 1
      ? `Attempt ${String(row.attempt.number)}`
      : '',
  ].filter((fact) => fact !== '');
  const stopping = stopHeld(row.cancel);
  const isStopGone = row.cancel === 'none';
  const opening = row.retry === 'requested' ? OPENING_RETRY : undefined;
  const stop = () => {
    commands.stop(row);
  };

  const answer = () => {
    commands.answer(row);
  };

  const retry = () => {
    commands.retry(row);
  };

  return (
    <section className={styles.root} aria-label={name} data-run-shown={row.id}>
      {onClose === undefined ? (
        <PageHeader
          title={name}
          tile={{ icon: OPERATIONS_ICON }}
          state={
            state.role === 'progress'
              ? { label: state.word, role: state.role, motion: 'still' }
              : { label: state.word, role: state.role }
          }
          facts={[
            ...(row.active ? [] : [{ text: ended }]),
            ...(took === '' ? [] : [{ text: took, icon: 'clock' as const }]),
            ...(row.source.name === ''
              ? []
              : [{ text: row.source.name, icon: markOf(row.source) }]),
            ...facts.map((text) => ({
              text,
              identity:
                text === place && whose !== undefined ? connectionIdentity(whose) : undefined,
            })),
          ]}
          commands={{
            secondary: [
              ...(row.asks ? [{ id: 'answer', label: ANSWER, onSelect: answer }] : []),
              ...(row.retry === undefined
                ? []
                : [
                    {
                      id: 'retry',
                      label: 'Retry',
                      icon: 'rotate-cw' as const,
                      disabledReason: opening,
                      onSelect: retry,
                    },
                  ]),
              ...(row.subject === undefined
                ? []
                : [
                    {
                      id: 'open',
                      label: openLabel(row),
                      icon: OPEN_ICON,
                      onSelect: () => {
                        commands.open(row, undefined);
                      },
                    },
                  ]),
            ],
            danger:
              command === undefined
                ? undefined
                : {
                    id: 'stop',
                    label: command,
                    disabledReason: stopping,
                    gone: isStopGone,
                    onSelect: stop,
                  },
          }}
        />
      ) : (
        <header className={styles.head}>
          <h2 className={styles.title} data-ov-clip="">
            {name}
          </h2>
          <span className={styles.commands}>
            {row.asks ? (
              <Button size="compact" variant="primary" description={name} onClick={answer}>
                {ANSWER}
              </Button>
            ) : null}
            {row.retry === undefined ? null : (
              <Button
                size="compact"
                icon="rotate-cw"
                description={name}
                disabledReason={opening}
                onClick={retry}
              >
                Retry
              </Button>
            )}
            {command === undefined ? null : isStopGone ? (
              <span className={styles.gone} aria-hidden="true">
                <Button size="compact">{command}</Button>
              </span>
            ) : (
              <Button size="compact" description={name} disabledReason={stopping} onClick={stop}>
                {command}
              </Button>
            )}
            {row.subject === undefined ? null : (
              <Button
                size="compact"
                icon={OPEN_ICON}
                onClick={(event) => {
                  commands.open(row, event);
                }}
              >
                {openLabel(row)}
              </Button>
            )}
            <IconButton
              icon="scaling"
              variant="ghost"
              size="row"
              label="Open as page"
              {...tip('Open as page')}
              onClick={(event) => {
                commands.page(row, event);
              }}
            />
            <IconButton
              icon="close"
              variant="ghost"
              size="row"
              label="Close"
              data-close=""
              {...tip('Close')}
              onClick={onClose}
            />
          </span>
          <p className={styles.facts}>
            <OperationState row={row} />
            <span
              className={styles.time}
              {...tip(row.active || took === '' ? undefined : `Took ${took}`)}
            >
              {row.active ? elapsed : ended}
            </span>
            {row.source.name === '' ? null : <SourceName source={row.source} />}
            {whose === undefined ? null : <ConnectionLabel connection={whose} />}
            {facts
              .filter((fact) => whose === undefined || fact !== place)
              .map((fact) => (
                <span key={fact} data-ov-clip="">
                  {fact}
                </span>
              ))}
          </p>
        </header>
      )}
      {row.origin === undefined ? null : (
        <p className={styles.origin}>
          <OriginLink origin={row.origin} name={name} open={commands.finding} />
        </p>
      )}
      {row.message === undefined || row.asks ? null : (
        <p
          className={styles.cause}
          data-tone={row.state === 'failed' && faceOf(row).role !== 'attention' ? 'bad' : undefined}
          data-ov-clip={row.active ? '' : undefined}
        >
          {row.message}
        </p>
      )}
      {reached === undefined || reached === row.message ? null : (
        <p className={styles.reached}>{reached}</p>
      )}
      {raw === '' || row.asks ? null : (
        <Disclosure title="Details">
          <pre className={styles.raw} data-ov-selectable="">
            {raw}
          </pre>
        </Disclosure>
      )}
      {run?.phases === undefined || run.phases.length === 0 ? null : (
        <Phases
          phases={run.phases}
          more={run.morePhases ?? 0}
          runEnded={row.active ? undefined : row.endedAt}
        />
      )}
      {track === undefined ? null : (
        <div className={styles.progress}>
          <ActivityTrack
            label={name}
            total={track.total}
            parts={track.parts}
            valueText={track.text}
          />
          {track.text === undefined || track.text === row.message ? null : (
            <span>{track.text}</span>
          )}
        </div>
      )}
      <div className={styles.body}>
        <div className={styles.main}>
          {view === undefined || view.trouble.length === 0 ? null : (
            <ul className={styles.items} aria-label="Failing">
              {view.trouble.map((item) => (
                <Item key={item.id} row={row} item={item} commands={commands} />
              ))}
            </ul>
          )}
          {view === undefined || view.left.length === 0 ? null : (
            <ul className={styles.items} aria-label="Needs a look">
              {view.left.map((item) => (
                <Item key={item.id} row={row} item={item} commands={commands} />
              ))}
            </ul>
          )}
          {view === undefined || view.groups.length === 0 ? null : (
            <ul className={styles.groups} aria-label="Groups">
              {view.groups.map((group) => (
                <Group
                  key={group.id}
                  row={row}
                  group={group}
                  phase={view.phaseOf(group)}
                  items={view.itemsOf.get(group.id) ?? []}
                  commands={commands}
                />
              ))}
            </ul>
          )}
          {(run?.moreGroups ?? 0) === 0 ? null : (
            <p className={styles.more}>{`${String(run?.moreGroups)} more`}</p>
          )}
          {view === undefined || view.rest.length === 0 ? null : (
            <ul className={styles.items} aria-label="Items">
              {view.rest.map((item) => (
                <Item key={item.id} row={row} item={item} commands={commands} />
              ))}
            </ul>
          )}
          {(run?.moreItems ?? 0) === 0 ? null : (
            <p className={styles.more}>{`${String(run?.moreItems)} more`}</p>
          )}
        </div>
        {run?.log === undefined || run.log.length === 0 ? null : (
          <div className={styles.log}>
            <Tail label={`${name} log`} lines={run.log} />
          </div>
        )}
      </div>
    </section>
  );
}
