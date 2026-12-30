import { ConnectionLabel } from '../../../shell/ConnectionLabel';
import { Button, KeyValue, Markdown, Notice, Status, tip } from '@omniviewdev/kit';
import { ConnectionSheet } from '../../../shell/organization/environment';
import type { ResourceAddress } from '../../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import {
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type FocusEvent,
  type ReactNode,
} from 'react';
import { ROLE_OF } from '../../../shell/panel/problems/words';
import type { Condition, FindingRef, Severity } from '../../../shell/panel/problems/types';
import type { OpenSubject, Subject } from '../../../shell/panel/subject';
import type { ModifierEvent } from '../../../shell/core/tabs';
import { subjectOf } from '../problems/condition';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';
import { snoozedWords, underIt } from '../../../shell/panel/problems/words';
import styles from './FindingDetail.module.css';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import { FixSection, latestRun } from './FixSection';
import {
  NO_SUPPRESSION,
  SnoozeForm,
  snoozeInput,
  SuppressForm,
  suppressInput,
  type SuppressDraft,
} from './forms';
import { createFindingView, type FindingSnapshot } from './store';
import {
  ABSENT_WORDS,
  ACTIONS,
  causeWords,
  coverWords,
  evidenceText,
  REASONS,
  relistWords,
  resolvedWords,
  stepWords,
  timeWords,
} from '../../../shell/checks/words';

// The sheet of one finding: what is wrong, the evidence, what the check says of itself, what happened to it, and what a person may do about it. Every text of a finding and of a check is drawn as text; a check's
// documentation is Markdown through the kit's part, which runs nothing and fetches nothing. The sheet stays while the finding leaves the list, and says what became of it. What a person does is asked by the host in
// its consent window, and the sheet shows it only once the host says it holds.
//
// The sheet opens by the finding's ids. A row, where it was opened from one, says what is shown until the host answers, and when the host answers no more. The sections of the body keep their order: what became of
// the finding, its sentence, its facts, its fixes (`./FixSection`), its evidence, what the check says of itself, and its history.

type Step = 'detail' | 'suppress' | 'snooze';

function Banners({
  snapshot,
  fromRow,
  retry,
}: {
  readonly snapshot: FindingSnapshot;
  readonly fromRow: boolean;
  readonly retry: () => void;
}) {
  const { explanation, absent, problem, suppression, typeUnread, failed } = snapshot;
  const finding = explanation?.detail.finding;
  const notices: ReactNode[] = [];
  const notice = (key: string, tone: 'info' | 'success' | 'warning', words: string): void => {
    notices.push(
      <Notice key={key} tone={tone} live="status">
        {words}
      </Notice>,
    );
  };

  if (failed) {
    notices.push(
      <Notice
        key="failed"
        tone="error"
        live="alert"
        actions={
          <Button size="compact" onClick={retry}>
            Retry
          </Button>
        }
      >
        Couldn&apos;t read the finding
      </Notice>,
    );
  }

  if (absent !== undefined) {
    const shown =
      explanation !== undefined
        ? ' What is shown is what was read before.'
        : fromRow
          ? ' What is shown is what its row said.'
          : '';
    notice('absent', 'warning', `${ABSENT_WORDS[absent]}${shown}`);
  } else if (finding !== undefined) {
    if (finding.state === 'resolved') {
      notice('resolved', 'success', resolvedWords(finding.resolution ?? ''));
    } else if (finding.staleCause !== undefined && finding.staleCause !== '') {
      const since = timeWords(finding.staleAt);
      notice(
        'stale',
        'warning',
        `Not confirmed: ${finding.staleCause === 'relist' ? relistWords(typeUnread) : causeWords(finding.staleCause)}. The last answer stands${since === undefined ? '' : `, unconfirmed since ${since}`}.`,
      );
    }

    if (finding.state === 'suppressed') {
      const reason = REASONS.find((one) => one.value !== '' && one.value === suppression?.reason);
      const until = timeWords(suppression?.expires);
      notice(
        'suppressed',
        'info',
        [
          'Hidden by a suppression',
          suppression === undefined ? '' : ` of ${coverWords(suppression)}`,
          reason === undefined ? '' : `: ${reason.label.toLowerCase()}`,
          until === undefined ? '' : `, until ${until}`,
          '.',
          suppression?.note === undefined || suppression.note === '' ? '' : ` ${suppression.note}`,
        ].join(''),
      );
    }

    if (problem?.state === 'snoozed') {
      // Of a muted cause, one sentence says how long and how many with it.
      const under = problem.under ?? 0;
      notice(
        'snoozed',
        'info',
        `${snoozedWords(problem.snoozedUntil)}${under > 0 ? `, with ${String(under)} under it` : ''}.`,
      );
    }
  }

  return notices;
}

/** What the finding is because of, or part of, and how many problems are because of it. */
function Cause({
  snapshot,
  openCause,
  showUnder,
}: {
  readonly snapshot: FindingSnapshot;
  readonly openCause: (id: string, event: ModifierEvent) => void;
  readonly showUnder: ((group: string) => void) | undefined;
}) {
  const { problem } = snapshot;
  const cause = problem?.cause ?? undefined;
  // What is hidden with a muted cause is said by the line about its snooze.
  const under = problem?.state === 'snoozed' ? 0 : (problem?.under ?? 0);
  if (cause === undefined && under === 0) {
    return null;
  }

  const rows = [];
  if (cause !== undefined) {
    const words =
      cause.label === undefined || cause.label === '' || cause.label === cause.name
        ? cause.name
        : `${cause.name} \u00b7 ${cause.label}`;
    const why = cause.reason === undefined || cause.reason === '' ? {} : tip(cause.reason);
    rows.push({
      label:
        cause.part === true ? 'Part of' : cause.probable === true ? 'Probable cause' : 'Caused by',
      value:
        cause.id === undefined || cause.id === '' ? (
          <span {...why}>{words}</span>
        ) : (
          <Button
            variant="ghost"
            size="compact"
            {...why}
            onClick={(event) => {
              openCause(cause.id!, event);
            }}
          >
            {words}
          </Button>
        ),
    });
  }

  const group = problem?.group;
  if (under > 0) {
    rows.push({
      label: 'Under it',
      value:
        group === undefined || showUnder === undefined ? (
          String(under)
        ) : (
          <Button
            variant="ghost"
            size="compact"
            {...tip(underIt(under))}
            onClick={() => {
              showUnder(group);
            }}
          >
            {String(under)}
          </Button>
        ),
    });
  }

  return <KeyValue rows={rows} />;
}

function Facts({
  row,
  snapshot,
  nameOfPlugin,
}: {
  readonly row: Condition | undefined;
  readonly snapshot: FindingSnapshot;
  readonly nameOfPlugin: HostProblems['nameOfPlugin'];
}) {
  const { explanation, connection } = snapshot;
  const now = explanation?.detail.finding;
  const address: ResourceAddress | undefined = explanation?.detail.subject.reference.address;
  const severity = now?.severity ?? row?.severity;
  const declared = now?.declaredSeverity;
  const part = now?.part;
  return (
    <>
      {severity === undefined ? null : (
        <Status role={ROLE_OF[severity as Severity] ?? 'info'}>
          {declared === undefined || declared === '' || declared === severity
            ? severity
            : `${severity}, declared ${declared}`}
        </Status>
      )}
      {now === undefined || address === undefined ? null : (
        <KeyValue
          rows={[
            // A check of another plugin than the connection's, which reads what is shared with it.
            ...(now.by === undefined || now.by === ''
              ? []
              : [{ label: 'Check from', value: nameOfPlugin(now.by) }]),
            { label: 'Category', value: explanation?.check?.category },
            { label: 'Object', value: `${address.type} ${address.id}`, mono: true },
            ...(address.scope ?? []).map((one) => ({
              id: `scope:${one.dimension}`,
              label: 'Scope',
              value: `${one.dimension} ${one.value}`,
            })),
            ...(part === undefined || part === null
              ? []
              : [{ label: 'Part', value: `${part.kind} ${part.name}` }]),
            { label: 'Connection', value: <ConnectionLabel connection={connection} /> },
            { label: 'First seen', value: timeWords(now.firstSeen) },
            { label: 'Last seen', value: timeWords(now.lastSeen) },
            { label: 'Times opened', value: String(now.count) },
          ]}
        />
      )}
    </>
  );
}

function Read({
  snapshot,
  openLink,
}: {
  readonly snapshot: FindingSnapshot;
  readonly openLink: (url: string) => void;
}) {
  const { explanation } = snapshot;
  if (explanation === undefined) {
    return null;
  }

  const {
    check,
    detail: { evidence, transitions },
  } = explanation;
  return (
    <>
      {evidence.length === 0 ? null : (
        <section>
          <h3>Evidence</h3>
          <KeyValue
            rows={evidence.map((item) => ({
              id: item.name,
              label: item.name,
              value: evidenceText(item.value, item.reason),
              mono: true,
            }))}
          />
        </section>
      )}
      {check === undefined || check === null ? (
        <p>The check is not loaded now.</p>
      ) : (
        <section>
          <h3>About this check</h3>
          {check.description === undefined || check.description === '' ? null : (
            <p>{check.description}</p>
          )}
          {check.docs === undefined || check.docs === '' ? null : (
            <Markdown source={check.docs} label="Check documentation" onOpenLink={openLink} />
          )}
        </section>
      )}
      {transitions.length === 0 ? null : (
        <section>
          <h3>History</h3>
          <ul className={styles.history} aria-label="History">
            {transitions.map((step, index) => (
              <li key={index}>{`${stepWords(step.kind)} ${timeWords(step.at) ?? ''}`}</li>
            ))}
          </ul>
        </section>
      )}
    </>
  );
}

export function FindingDetail({
  host,
  row,
  finding,
  open,
  close,
  showUnder,
}: {
  readonly host: HostProblems;
  /** The row the sheet was opened from, as it was then, where it was opened from one. */
  readonly row?: Condition | undefined;
  readonly finding: FindingRef;
  readonly open: OpenSubject;
  readonly close: () => void;
  /** Lists what is under the problem of this sheet, where the sheet was opened from the list. */
  readonly showUnder?: ((group: string) => void) | undefined;
}) {
  const [view] = useState(() => createFindingView(host, finding, row?.key));
  const snapshot = useSyncExternalStore(view.subscribe, view.getSnapshot);
  const { explanation, absent, problem, running, pluginName } = snapshot;
  const [asked, setStep] = useState<Step>('detail');
  const [draft, setDraft] = useState<SuppressDraft>(NO_SUPPRESSION);
  const [snoozeEnds, setSnoozeEnds] = useState('');

  const now = absent === undefined ? explanation?.detail.finding : undefined;
  const live = now !== undefined && now.state !== 'resolved';
  const snoozed = problem?.state === 'snoozed';
  const step: Step =
    (asked === 'suppress' && live && now.state === 'open') ||
    (asked === 'snooze' && live && problem !== undefined && !snoozed)
      ? asked
      : 'detail';
  // A form closes with what it was for, and does not come back by itself.
  if (asked !== step) {
    setStep('detail');
  }

  useHeldDraft(step === 'suppress' && draft.note.trim() !== '' ? 'Suppress finding' : undefined);

  /** The command that opened the form that was last left, which has the focus again. */
  const [returnTo, setReturnTo] = useState<Step | null>(null);
  const held = useRef<HTMLElement | null>(null);
  const content = useRef<HTMLDivElement>(null);
  const hold = (event: FocusEvent<HTMLElement>): void => {
    held.current = event.target;
  };

  const commandIn = (name: string | null): HTMLElement | null =>
    content.current
      ?.closest('dialog')
      ?.querySelector<HTMLElement>(
        name === null ? '[data-finding-command]' : `[data-finding-command="${name}"]`,
      ) ?? null;

  useLayoutEffect(() => {
    if (returnTo !== null) {
      commandIn(returnTo)?.focus();
    }
  }, [returnTo]);

  // A command that had the focus goes when the finding changes: the focus stays in the sheet.
  useLayoutEffect(() => {
    if (
      held.current !== null &&
      !held.current.isConnected &&
      document.activeElement === document.body
    ) {
      held.current = null;
      commandIn(null)?.focus();
    }
  });

  const enter = (form: Step): void => {
    setDraft(NO_SUPPRESSION);
    setSnoozeEnds('');
    setReturnTo(null);
    setStep(form);
  };

  const leave = (): void => {
    setReturnTo(step);
    setStep('detail');
  };

  // The page of the cause: what the host says of it now.
  const openCause = (id: string, event: ModifierEvent): void => {
    void host.api
      ?.findings()
      .then(async (from) => from.problem(JSON.stringify({ id })))
      .then(
        (found) => {
          const subject = found === null || found === undefined ? undefined : subjectOf(found);
          if (subject !== undefined) {
            open(subject, event);
            close();
          }
        },
        () => undefined,
      );
  };

  const run = async (action: string, input: Record<string, unknown>): Promise<void> => {
    if ((await view.run(action, input)) && step !== 'detail') {
      leave();
    }
  };

  const press = (action: string, input: Record<string, unknown>) => (): void => {
    void run(action, input);
  };

  const command = (
    name: string,
    label: string,
    action: string | undefined,
    onClick: () => void,
    variant: 'secondary' | 'primary' = 'secondary',
  ) => (
    <Button
      key={`${step}:${name}`}
      data-finding-command={name}
      variant={variant}
      busy={action !== undefined && running === action}
      disabledReason={
        running !== undefined && running !== action ? 'Another change is being asked.' : undefined
      }
      onClick={onClick}
    >
      {label}
    </Button>
  );

  const commands = (): ReactNode => {
    if (step === 'suppress') {
      return [
        command('cancel', 'Cancel', undefined, leave),
        command(
          'submit',
          'Suppress',
          ACTIONS.suppress,
          () => {
            void run(
              ACTIONS.suppress,
              suppressInput(finding.plugin, finding.connection, finding.id, draft),
            );
          },
          'primary',
        ),
      ];
    }

    if (step === 'snooze' && problem !== undefined) {
      return [
        command('cancel', 'Cancel', undefined, leave),
        command(
          'submit',
          'Snooze',
          ACTIONS.snooze,
          () => {
            void run(ACTIONS.snooze, snoozeInput(problem.id, snoozeEnds));
          },
          'primary',
        ),
      ];
    }

    const reference = explanation?.detail.subject.reference;
    const address: ResourceAddress | undefined = reference?.address;
    const subject: Subject | undefined =
      address === undefined
        ? row?.subject
        : {
            kind: 'resource',
            plugin: finding.plugin,
            connection: finding.connection,
            address: { ...address, scope: address.scope ?? [] },
          };
    const suppressedBy = now?.suppressedBy;
    const check = explanation?.check;
    return [
      subject?.kind !== 'resource' ? null : (
        <Button
          key="resource"
          data-finding-command="resource"
          variant="secondary"
          onClick={(event) => {
            close();
            open(subject, event);
          }}
        >
          Open resource
        </Button>
      ),
      !live || now.state !== 'open'
        ? null
        : command('suppress', 'Suppress', undefined, () => {
            enter('suppress');
          }),
      !live || suppressedBy === undefined || suppressedBy === ''
        ? null
        : command(
            'unsuppress',
            'Unsuppress',
            ACTIONS.unsuppress,
            press(ACTIONS.unsuppress, {
              plugin: finding.plugin,
              connection: finding.connection,
              suppression: suppressedBy,
            }),
          ),
      !live || problem === undefined
        ? null
        : snoozed
          ? command(
              'unsnooze',
              'Show again',
              ACTIONS.snooze,
              press(ACTIONS.snooze, { id: problem.id, clear: true }),
            )
          : command('snooze', 'Snooze', undefined, () => {
              enter('snooze');
            }),
      now === undefined || check === undefined || check === null || !check.enabled
        ? null
        : command(
            'disable',
            'Turn check off',
            ACTIONS.setEnabled,
            press(ACTIONS.setEnabled, {
              plugin: finding.plugin,
              connection: finding.connection,
              check: now.check,
              enabled: false,
            }),
          ),
    ];
  };

  const address: ResourceAddress | undefined = explanation?.detail.subject.reference.address;
  const target = row === undefined ? address?.id : row.target;
  const source = row?.source.name ?? pluginName;
  const sentence = explanation?.detail.finding.message ?? row?.title;

  return (
    <ConnectionSheet
      of={{ plugin: finding.plugin, key: finding.connection }}
      title={explanation?.check?.title ?? row?.label ?? 'Finding'}
      meta={target === undefined ? source : `${source} · ${target}`}
      data-ov-form={step === 'detail' ? undefined : step}
      onClose={close}
      footer={
        <div className={styles.commands} onFocus={hold}>
          {/* The answer to a press on a fix stands beside what was pressed; every other stands here, by the commands. */}
          {snapshot.said === undefined || /^(apply|all|rollback):/.test(snapshot.said.at) ? null : (
            <div className={styles.said}>
              <Notice tone={snapshot.said.tone} live="alert">
                {snapshot.said.words}
              </Notice>
            </div>
          )}
          {commands()}
        </div>
      }
    >
      <div
        ref={content}
        className={styles.content}
        role="region"
        aria-label="Finding"
        tabIndex={0}
        data-ov-scroll-region=""
        onFocus={hold}
      >
        <Banners snapshot={snapshot} fromRow={row !== undefined} retry={view.retry} />
        {sentence === undefined ? null : <p data-ov-selectable="">{sentence}</p>}
        <p role="status" aria-label="Latest run" className={styles.spoken}>
          {latestRun(snapshot.fixes)}
        </p>
        {step === 'suppress' ? (
          <SuppressForm
            draft={draft}
            scope={
              (explanation?.detail.subject.reference.address as ResourceAddress | undefined)
                ?.scope ?? []
            }
            onChange={setDraft}
          />
        ) : null}
        {step === 'snooze' ? <SnoozeForm ends={snoozeEnds} onChange={setSnoozeEnds} /> : null}
        {step !== 'detail' ? null : (
          <>
            <Facts row={row} snapshot={snapshot} nameOfPlugin={host.nameOfPlugin} />
            <Cause snapshot={snapshot} openCause={openCause} showUnder={showUnder} />
            <FixSection
              snapshot={snapshot}
              view={view}
              live={live}
              undoable={now !== undefined && now.resolution !== 'subject-gone'}
            />
            <Read snapshot={snapshot} openLink={view.openLink} />
          </>
        )}
      </div>
    </ConnectionSheet>
  );
}
