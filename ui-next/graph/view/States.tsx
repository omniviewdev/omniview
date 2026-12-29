import {
  Button,
  Disclosure,
  EmptyState,
  KeyValue,
  ListRows,
  Notice,
  Status,
} from '@omniviewdev/kit';
import { useId, type ReactNode } from 'react';
import type { GraphModel, GraphSnapshot } from '../core/model';
import {
  connectionName,
  failureRows,
  problemLine,
  recordedKinds,
  recordedMarksOf,
  recordedOf,
  withoutAccess,
  type Say,
} from '../core/present';
import { ACCESS, FAILURE, typeStateLabel } from '../words';
import { Marks } from './Marks';
import styles from './Page.module.css';

// What the page shows when there is no graph to draw because the history cannot be read for the connection: it is to be chosen, nothing records, recording is off, it is not connected, it is starting, it is unavailable, or the read failed. Each is a glyph, a title and at most one action
// (no sentence, and no tip): the sentence of each is the accessible description of the screen, which nothing draws. None is an empty graph. "Not available in this build" is the screen of a page nobody can open (the window does not offer it), and is here only for a route that gets past that.

/** The page of Settings that holds the recording of history. */
const SETTINGS_TARGET = '/settings?category=graphHistory';

/** One screen: what stands in it, and the sentence it does not draw (what a screen reader reads after its title; a screen has no tip). `compact` is the form that stands inside a pane, where it fills no more than its own glyph and title. */
export function Screen({
  description,
  compact = false,
  children,
}: {
  readonly description?: string | undefined;
  readonly compact?: boolean | undefined;
  readonly children: ReactNode;
}) {
  const id = useId();
  return (
    <div
      className={compact ? styles.screenCompact : styles.screen}
      aria-describedby={description === undefined ? undefined : id}
    >
      {description === undefined ? null : (
        <span id={id} hidden>
          {description}
        </span>
      )}
      {children}
    </div>
  );
}

type ScreenProps = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  /** Opens Settings at a page. Absent: the window has none, and the way to it is not offered. */
  readonly openSettings: ((target: string) => void) | undefined;
};

export function AccessScreen({ model, state, say, openSettings }: ScreenProps) {
  const { access } = state;
  const name = connectionName(state);
  const settings =
    openSettings === undefined
      ? undefined
      : {
          label: ACCESS.nothingRecorded.action,
          onSelect: () => {
            openSettings(SETTINGS_TARGET);
          },
        };
  switch (access.kind) {
    case 'ready':
      return null;
    case 'loading':
      return (
        <Screen>
          <Status role="progress">{ACCESS.loading}</Status>
        </Screen>
      );
    case 'choose':
      return (
        <Screen description={ACCESS.choose.description}>
          <EmptyState icon={ACCESS.choose.icon} title={ACCESS.choose.title} />
        </Screen>
      );
    case 'none':
      return access.why === 'nothing-recorded' ? (
        <Screen description={ACCESS.nothingRecorded.description}>
          <EmptyState
            icon={ACCESS.nothingRecorded.icon}
            title={ACCESS.nothingRecorded.title}
            action={settings}
          />
        </Screen>
      ) : access.why === 'none-connected' ? (
        <Screen description={ACCESS.noneConnected.description}>
          <EmptyState icon={ACCESS.noneConnected.icon} title={ACCESS.noneConnected.title} />
        </Screen>
      ) : (
        <Screen description={ACCESS.unreadable.description}>
          <EmptyState icon={ACCESS.unreadable.icon} title={ACCESS.unreadable.title} />
        </Screen>
      );
    case 'failed':
      return (
        <Screen>
          <Notice
            tone="error"
            title={ACCESS.failed.title}
            description={problemLine(access.problem)}
            actions={
              <Button
                size="row"
                onClick={() => {
                  model.retry('access');
                }}
              >
                {ACCESS.failed.retry}
              </Button>
            }
          />
          <Disclosure title={FAILURE.title}>
            <KeyValue
              rows={failureRows(state, 'access', name).map((row) => ({
                label: row.label,
                value: row.value,
                mono: row.mono,
              }))}
            />
          </Disclosure>
        </Screen>
      );
    case 'off':
      // The whole history is off: its own switch in Settings is the one way to turn it on, so the screen offers the way there, and not a switch of this connection.
      return access.whole ? (
        <Screen description={ACCESS.offWhole.description}>
          <EmptyState icon={ACCESS.offWhole.icon} title={ACCESS.offWhole.title} action={settings} />
        </Screen>
      ) : (
        <Screen description={ACCESS.off.description}>
          <EmptyState icon={ACCESS.off.icon} title={ACCESS.off.title} />
          {state.turningOn.failed ? (
            // A turn on that failed is the one action again, in its notice: the screen never holds two.
            <Notice
              tone="error"
              title={ACCESS.off.failedTitle}
              description={ACCESS.off.failed}
              actions={
                <Button
                  size="row"
                  onClick={() => {
                    void model.turnOn();
                  }}
                >
                  {ACCESS.failed.retry}
                </Button>
              }
            />
          ) : (
            <div className={styles.actions}>
              <Button
                variant="primary"
                busy={state.turningOn.busy}
                onClick={() => {
                  void model.turnOn();
                }}
              >
                {ACCESS.off.turnOn}
              </Button>
            </div>
          )}
        </Screen>
      );
    case 'unavailable':
      // A build without the history provider says so, and any other reason is the file.
      return access.reason === 'notInBuild' ? (
        <Screen description={ACCESS.notInBuild.description}>
          <EmptyState icon={ACCESS.notInBuild.icon} title={ACCESS.notInBuild.title} />
        </Screen>
      ) : (
        <Screen description={ACCESS.file.description}>
          <EmptyState icon={ACCESS.file.icon} title={ACCESS.file.title} />
        </Screen>
      );
    case 'not-connected': {
      const current = state.connections.kind === 'ready' ? state.connections.current : undefined;
      if (current?.connecting === true) {
        return (
          <Screen description={ACCESS.notConnected.description}>
            <Status role="progress">{ACCESS.notConnected.connecting}</Status>
          </Screen>
        );
      }

      // A connection the window does not list cannot be started from here: the screen says it is not connected and offers nothing.
      const connect =
        current === undefined
          ? undefined
          : {
              label: ACCESS.notConnected.connect,
              onSelect: () => {
                void model.connect();
              },
            };
      return (
        <Screen description={ACCESS.notConnected.description}>
          <EmptyState
            icon={ACCESS.notConnected.icon}
            title={ACCESS.notConnected.title}
            action={connect}
          />
          {current?.failure === undefined ? null : (
            <Notice
              tone="error"
              title={ACCESS.notConnected.failedTitle}
              description={current.failure === '' ? ACCESS.notConnected.failed : current.failure}
            />
          )}
        </Screen>
      );
    }

    case 'starting': {
      // How far the start has come is a number beside the word, as the rail says it: the kinds recorded, of the kinds the host means to record.
      const { recorded, meant } = recordedKinds(access.recording);
      return (
        <Screen description={ACCESS.starting.description}>
          <EmptyState
            icon={ACCESS.starting.icon}
            title={
              meant === 0
                ? ACCESS.starting.title
                : `${ACCESS.starting.title} ${String(recorded)}/${String(meant)}`
            }
          />
        </Screen>
      );
    }

    case 'clearing':
      return (
        <Screen description={ACCESS.clearing.description}>
          <EmptyState icon={ACCESS.clearing.icon} title={ACCESS.clearing.title} />
        </Screen>
      );
    case 'unrecordable': {
      const words = withoutAccess(access.recording) ? ACCESS.withoutAccess : ACCESS.unrecordable;
      return (
        <Screen description={words.description}>
          <EmptyState icon={words.icon} title={words.title} />
          <ListRows
            label={words.kinds}
            rows={(recordedOf(state)?.kinds ?? []).map((kind) => ({
              id: kind.id,
              title: kind.label,
              tip: typeStateLabel(kind.state),
              meta: <Marks marks={recordedMarksOf(kind, say).slice(0, 1)} focusable={false} />,
            }))}
          />
        </Screen>
      );
    }
  }
}
