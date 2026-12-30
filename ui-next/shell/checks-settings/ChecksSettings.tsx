import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Button,
  DataTable,
  GroupHeader,
  IconButton,
  Notice,
  Pending,
  SettingsRow,
  Stack,
  Text,
  Toggle,
  type DataTableColumn,
  RichSelect,
} from '@omniviewdev/kit';
import { useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { Check } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { ACTIONS, notCheckedWords, timeWords } from '../checks/words';
import type { FieldState } from '../core/fields';
import type { ChecksSettingsApi } from './api';
import { CheckSheet } from './CheckSheet';
import styles from './ChecksSettings.module.css';
import { createChecksStore, type ChecksSnapshot, type ChecksStore, type Held } from './store';
import {
  leftOut,
  readsWords,
  SETTINGS_ACTIONS,
  stateWords,
  stoppedWords,
  suppressionWords,
} from './words';

// The Checks page of Settings, below its one setting (background checks): for a connection, whether it is checked, every check of its plugin, what was not checked and why, the checks the host stopped or could not load, and what a
// person hides. Every change is an action of the host, which asks before it writes; the page draws what the host says and never what was asked for.

/** The setting of the page that turns every check off. */
const BACKGROUND_FIELD = 'checks.background';

const ASKED = 'Another change is being asked.';

type Level = 'h3' | 'h4';

export type ChecksSettingsProps = {
  readonly level: Level;
  /** The page's form, of which the switch of background checks is read. */
  readonly form: {
    readonly subscribe: (listener: () => void) => () => void;
    readonly field: (id: string) => FieldState | undefined;
  };
  readonly api: ChecksSettingsApi;
};

type CheckRow = {
  readonly check: Check;
  readonly state: string;
  readonly reads: string;
  /** Since the last full pass of each type; a page of a browser is told none. */
  readonly evaluations: number | undefined;
  readonly unavailable: string | undefined;
  readonly toggle: () => void;
  readonly open: () => void;
};

const COLUMNS: ReadonlyArray<DataTableColumn<CheckRow>> = [
  {
    id: 'check',
    header: 'Check',
    fit: 'id',
    cell: ({ check }) => check.title,
    text: ({ check }) => check.title,
    sortKey: ({ check }) => check.title,
  },
  {
    id: 'state',
    header: 'State',
    fit: 'flex',
    cell: ({ state }) => (
      <span title={state} data-check-state="">
        {state}
      </span>
    ),
    text: ({ state }) => state,
  },
  {
    id: 'severity',
    header: 'Severity',
    fit: 'fixed',
    width: 88,
    cell: ({ check }) => check.severity,
  },
  {
    id: 'maturity',
    header: 'Maturity',
    fit: 'fixed',
    width: 88,
    cell: ({ check }) => check.maturity,
  },
  {
    id: 'reads',
    header: 'Reads',
    fit: 'flex',
    cell: ({ reads }) => <span title={reads}>{reads}</span>,
    text: ({ reads }) => reads,
  },
  {
    id: 'evaluations',
    header: 'Evaluations',
    fit: 'fixed',
    width: 96,
    align: 'end',
    cell: ({ evaluations }) => evaluations?.toLocaleString() ?? '—',
  },
  {
    id: 'commands',
    header: 'Commands',
    hideHeader: true,
    fit: 'fixed',
    width: 84,
    cell: ({ check, unavailable, toggle, open }) => (
      <span className={styles.commands}>
        <Toggle
          label={`Run ${check.title}`}
          checked={check.enabled}
          disabledReason={unavailable}
          onCheckedChange={toggle}
        />
        <IconButton
          icon="settings-2"
          size="row"
          variant="ghost"
          label={`Change ${check.title}`}
          onClick={open}
        />
      </span>
    ),
  },
];

const keyOf = ({ check }: CheckRow): string => check.id;

function Section({
  level,
  title,
  children,
}: {
  readonly level: Level;
  readonly title: string;
  readonly children: React.ReactNode;
}) {
  return (
    <GroupHeader title={title} level={level === 'h3' ? 3 : 4}>
      {children}
    </GroupHeader>
  );
}

/** Whether the connection is checked, and why not where it is not: each reason reads on its own. */
function ConnectionState({
  store,
  held,
  background,
  running,
}: {
  readonly store: ChecksStore;
  readonly held: Held;
  readonly background: boolean;
  readonly running: boolean;
}) {
  const { checks, coverage } = held;
  const unread = coverage.unread ?? '';
  const why = !background
    ? 'Background checks are off, so nothing is checked.'
    : checks.unreadable
      ? 'The check settings of this connection can’t be read, so no check runs on it.'
      : coverage.off
        ? 'Checks are turned off for this connection.'
        : unread === ''
          ? undefined
          : notCheckedWords({ of: 'connection', reason: unread });
  return (
    <div data-testid="checks-state" className={styles.state}>
      {why === undefined ? null : (
        <Notice
          tone="warning"
          actions={
            background && checks.unreadable ? (
              <Button
                size="row"
                disabledReason={running ? ASKED : undefined}
                onClick={() => {
                  void store.run(SETTINGS_ACTIONS.resetSettings);
                }}
              >
                Reset settings
              </Button>
            ) : undefined
          }
        >
          {why}
        </Notice>
      )}
    </div>
  );
}

function Checks({
  store,
  held,
  snapshot,
  background,
  onOpen,
}: {
  readonly store: ChecksStore;
  readonly held: Held;
  readonly snapshot: ChecksSnapshot;
  readonly background: boolean;
  readonly onOpen: (id: string) => void;
}) {
  const { checks, coverage } = held;
  const { running } = snapshot;
  const rows = useMemo(() => {
    const evaluations = new Map<string, number>();
    for (const row of coverage.rows) {
      if (row.evaluated !== undefined) {
        evaluations.set(row.check, (evaluations.get(row.check) ?? 0) + row.evaluated);
      }
    }

    // While nothing of the connection is checked every check reads as off, and switching one on would change nothing that is seen.
    const unavailable = !background
      ? 'Background checks are off.'
      : coverage.off
        ? 'Checks are off for this connection.'
        : running
          ? ASKED
          : undefined;
    return checks.checks.map((check): CheckRow => ({
      check,
      state: stateWords(check, coverage),
      reads: readsWords(check),
      evaluations: evaluations.get(check.id),
      unavailable,
      toggle: () => {
        void store.run(ACTIONS.setEnabled, { check: check.id, enabled: !check.enabled });
      },
      open: () => {
        onOpen(check.id);
      },
    }));
  }, [checks, coverage, background, running, store, onOpen]);

  return rows.length === 0 ? (
    <Text as="p">This plugin ships no checks that were loaded.</Text>
  ) : (
    <DataTable
      label="Checks of the connection"
      rows={rows}
      getRowKey={keyOf}
      columns={COLUMNS}
      maxHeight={360}
      rowsAreImmutable
    />
  );
}

function Lines({
  name,
  lines,
}: {
  readonly name: string;
  readonly lines: ReadonlyArray<{
    readonly key: string;
    readonly text: string;
    readonly command?: React.ReactNode;
  }>;
}) {
  return (
    <ul className={styles.list} aria-label={name}>
      {lines.map(({ key, text, command }) => (
        <li key={key} className={styles.line}>
          <span className={styles.text}>{text}</span>
          {command}
        </li>
      ))}
    </ul>
  );
}

function Suppressions({
  store,
  suppressions,
  running,
}: {
  readonly store: ChecksStore;
  readonly suppressions: NonNullable<Held['suppressions']>;
  readonly running: boolean;
}) {
  const body = useRef<HTMLDivElement>(null);
  /** The one whose removal was asked and where it stood, until the list is without it. */
  const leaving = useRef<{ readonly id: string; readonly at: number }>(null);
  useLayoutEffect(() => {
    const removed = leaving.current;
    if (removed === null || suppressions.some(({ id }) => id === removed.id)) {
      return;
    }

    leaving.current = null;
    // The command that was pressed went with its line: the focus goes to the one that took its place, or to the section.
    if (document.activeElement === document.body) {
      const commands = body.current?.querySelectorAll<HTMLElement>('li button');
      (commands?.[Math.min(removed.at, commands.length - 1)] ?? body.current)?.focus();
    }
  }, [suppressions]);

  const remove = async (id: string, at: number): Promise<void> => {
    leaving.current = { id, at };
    if (!(await store.run(ACTIONS.unsuppress, { suppression: id }))) {
      leaving.current = null;
    }
  };

  return (
    <div ref={body} className={styles.state} role="group" aria-label="Suppressions" tabIndex={-1}>
      {suppressions.length === 0 ? (
        <Text as="p">Nothing is suppressed.</Text>
      ) : (
        <>
          <Lines
            name="Suppressions"
            lines={suppressions.map((one, at) => ({
              key: one.id,
              text: suppressionWords(one),
              command: (
                <IconButton
                  icon="trash"
                  size="row"
                  variant="ghost"
                  label={`Remove suppression ${one.id}`}
                  disabledReason={running ? ASKED : undefined}
                  onClick={() => {
                    void remove(one.id, at);
                  }}
                />
              ),
            }))}
          />
          <div>
            <Button
              size="row"
              icon="download"
              onClick={() => {
                void store.exportSuppressions();
              }}
            >
              Export YAML
            </Button>
          </div>
        </>
      )}
    </div>
  );
}

function Connection({
  level,
  store,
  held,
  snapshot,
  background,
  onOpen,
}: {
  readonly level: Level;
  readonly store: ChecksStore;
  readonly held: Held;
  readonly snapshot: ChecksSnapshot;
  readonly background: boolean;
  readonly onOpen: (id: string) => void;
}) {
  const { checks, coverage, suppressions } = held;
  const { running } = snapshot;
  const checked =
    background && !checks.unreadable && !coverage.off && (coverage.unread ?? '') === '';
  const left = useMemo(() => leftOut(coverage), [coverage]);
  const didNotRun =
    coverage.quarantines.length > 0 ||
    checks.notLoaded.length > 0 ||
    checks.checks.some(({ refusals }) => (refusals?.length ?? 0) > 0);
  return (
    <>
      <ConnectionState store={store} held={held} background={background} running={running} />
      <Section level={level} title="Checks">
        <Checks
          store={store}
          held={held}
          snapshot={snapshot}
          background={background}
          onOpen={onOpen}
        />
      </Section>
      <Section level={level} title="Not checked">
        {left.length > 0 ? (
          <Lines name="Not checked" lines={left} />
        ) : (
          <Text as="p">
            {!checked
              ? 'Nothing of this connection is checked now.'
              : didNotRun
                ? 'Some checks did not run. Their state says why.'
                : 'The host reports nothing that was left out.'}
          </Text>
        )}
      </Section>
      {coverage.quarantines.length === 0 ? null : (
        <Section level={level} title="Stopped checks">
          <Lines
            name="Stopped checks"
            lines={coverage.quarantines.map(({ check, cause, at }) => ({
              key: check,
              text: `${check}: ${stoppedWords(cause)}, ${timeWords(at) ?? ''}`,
              command: (
                <Button
                  size="row"
                  disabledReason={running ? ASKED : undefined}
                  onClick={() => {
                    void store.run(SETTINGS_ACTIONS.reenable, { check });
                  }}
                >
                  Run again
                </Button>
              ),
            }))}
          />
        </Section>
      )}
      {checks.notLoaded.length === 0 ? null : (
        <Section level={level} title="Not loaded">
          <Lines
            name="Not loaded"
            lines={checks.notLoaded.map(({ check, field, message }, index) => ({
              key: String(index),
              text: `${check === '' ? 'A whole pack' : check}: ${field}: ${message}`,
            }))}
          />
        </Section>
      )}
      <Section level={level} title="Suppressions">
        {suppressions === undefined ? (
          <Text as="p">Suppressions are not shown to a browser page.</Text>
        ) : (
          <Suppressions store={store} suppressions={suppressions} running={running} />
        )}
      </Section>
    </>
  );
}

export function ChecksSettings({ level, form, api }: ChecksSettingsProps) {
  const [store] = useState(() => createChecksStore(api));
  const snapshot = useSyncExternalStore(store.subscribe, store.getSnapshot);
  // The switch counts once the host has taken it: a question that is still open has changed nothing.
  const background = useSyncExternalStore(form.subscribe, () => {
    const field = form.field(BACKGROUND_FIELD);
    return !(field?.value === false && !field.dirty && !field.busy);
  });
  const [open, setOpen] = useState<string>();
  const { connections, selected, held, failed, running, refused } = snapshot;
  const check = held?.checks.checks.find(({ id }) => id === open);

  return (
    <Stack gap={16}>
      {connections === undefined && !failed ? (
        <p role="status">
          <Pending>Loading</Pending>
        </p>
      ) : null}
      {connections?.length === 0 ? (
        <Text as="p">No plugin has a connection, so nothing is checked.</Text>
      ) : null}
      {connections === undefined || selected === undefined ? null : (
        <Section level={level} title="Connection checks">
          <SettingsRow label="Connection" divider={held !== undefined && !held.checks.unreadable}>
            <RichSelect
              value={selected.key}
              options={connections.map((one) => ({
                value: one.key,
                label: one.name,
                identity: connectionIdentity({
                  plugin: one.plugin,
                  key: one.connection,
                  name: one.name,
                }),
              }))}
              onValueChange={(key) => {
                setOpen(undefined);
                store.select(key);
              }}
            />
          </SettingsRow>
          {held === undefined || held.checks.unreadable ? null : (
            <SettingsRow label="Check this connection">
              <Toggle
                checked={background && !held.coverage.off}
                disabledReason={
                  !background ? 'Background checks are off.' : running ? ASKED : undefined
                }
                onCheckedChange={(enabled) => {
                  void store.run(ACTIONS.setEnabled, { enabled });
                }}
              />
            </SettingsRow>
          )}
        </Section>
      )}
      {failed ? (
        <Notice
          tone="error"
          live="alert"
          actions={
            <Button size="row" onClick={store.retry}>
              Retry
            </Button>
          }
        >
          Couldn’t read the checks of this connection.
        </Notice>
      ) : null}
      {refused === undefined || check !== undefined ? null : (
        <Notice tone="error" live="alert">
          {refused}
        </Notice>
      )}
      {selected !== undefined && held === undefined && !failed ? (
        <p role="status">
          <Pending>Loading</Pending>
        </p>
      ) : null}
      {held === undefined ? null : (
        <Connection
          level={level}
          store={store}
          held={held}
          snapshot={snapshot}
          background={background}
          onOpen={setOpen}
        />
      )}
      {check === undefined ? null : (
        <CheckSheet
          key={check.id}
          of={selected && { plugin: selected.plugin, key: selected.connection }}
          check={check}
          running={running}
          refused={refused}
          onSave={async (params, severity) =>
            store.run(SETTINGS_ACTIONS.setParams, { check: check.id, params, severity })
          }
          onClose={() => {
            setOpen(undefined);
          }}
          openLink={(url) => {
            void api.openLink(url);
          }}
        />
      )}
    </Stack>
  );
}
