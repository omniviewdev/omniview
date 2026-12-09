import { Button, Disclosure, EmptyState, KeyValue, ListRows, Notice, Status, tip } from '@omniviewdev/kit';
import { useId, type ReactNode } from 'react';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { connectionName, failureRows, problemLine, recordedMarksOf, recordedOf, withoutAccess, type Say } from '../core/present';
import { ACCESS, FAILURE, typeStateWord } from '../words';
import { Marks } from './Marks';
import styles from './Page.module.css';

// What the page shows when there is no graph to draw because the history cannot be read for the connection: it is to be chosen, nothing records, recording is off, it is not connected, it is starting, it is unavailable, or the read failed. Each is a glyph, a title and at most one action
// (no sentence): the sentence of each is the tip of the screen and its accessible description. None is an empty graph. "Not available in this build" is the screen of a page nobody can open (the window does not offer it), and is here only for a route that gets past that.

/** The page of Settings that holds the recording of history. */
const SETTINGS_TARGET = '/settings?category=graphHistory';

/** One screen: what stands in it, and the sentence it does not draw (its tip, and what a screen reader reads after its title). `compact` is the form that stands inside a pane, where it fills no more than its own glyph and title. */
export function Screen({ detail, compact = false, children }: { readonly detail?: string | undefined; readonly compact?: boolean | undefined; readonly children: ReactNode }) {
  const id = useId();
  return (
    <div className={compact ? styles.screenCompact : styles.screen} {...tip(detail)} aria-describedby={detail === undefined ? undefined : id}>
      {detail === undefined ? null : (
        <span id={id} hidden>
          {detail}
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
  const settings = openSettings === undefined ? undefined : { label: ACCESS.nothingRecorded.action, onSelect: () => {
    openSettings(SETTINGS_TARGET); 
  } };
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
        <Screen detail={ACCESS.choose.detail}>
          <EmptyState icon={ACCESS.choose.icon} title={ACCESS.choose.title} />
        </Screen>
      );
    case 'none':
      return access.why === 'nothing-recorded' ? (
        <Screen detail={ACCESS.nothingRecorded.detail}>
          <EmptyState icon={ACCESS.nothingRecorded.icon} title={ACCESS.nothingRecorded.title} action={settings} />
        </Screen>
      ) : access.why === 'none-connected' ? (
        <Screen detail={ACCESS.noneConnected.detail}>
          <EmptyState icon={ACCESS.noneConnected.icon} title={ACCESS.noneConnected.title} />
        </Screen>
      ) : (
        <Screen detail={ACCESS.unreadable.detail}>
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
            <KeyValue rows={failureRows(state, 'access', name).map((row) => ({ label: row.label, value: row.value, mono: row.mono }))} />
          </Disclosure>
        </Screen>
      );
    case 'off':
      // The whole history is off: its own switch in Settings is the one way to turn it on, so the screen offers the way there, and not a switch of this connection.
      return access.whole ? (
        <Screen detail={ACCESS.offWhole.detail}>
          <EmptyState icon={ACCESS.offWhole.icon} title={ACCESS.offWhole.title} action={settings} />
        </Screen>
      ) : (
        <Screen detail={ACCESS.off.detail}>
          <EmptyState icon={ACCESS.off.icon} title={ACCESS.off.title} />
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
          {state.turningOn.failed ? <Notice tone="error" title={ACCESS.off.failedTitle} description={ACCESS.off.failed} /> : null}
        </Screen>
      );
    case 'unavailable':
      // graph-history: remove at publication
      return access.reason === 'notInBuild' ? (
        <Screen detail={ACCESS.notInBuild.detail}>
          <EmptyState icon={ACCESS.notInBuild.icon} title={ACCESS.notInBuild.title} />
        </Screen>
      ) : (
        <Screen detail={ACCESS.file.detail}>
          <EmptyState icon={ACCESS.file.icon} title={ACCESS.file.title} />
        </Screen>
      );
    case 'not-connected':
      return (
        <Screen detail={ACCESS.notConnected.detail}>
          <EmptyState icon={ACCESS.notConnected.icon} title={ACCESS.notConnected.title} />
        </Screen>
      );
    case 'starting':
      return (
        <Screen detail={ACCESS.starting.detail}>
          <EmptyState icon={ACCESS.starting.icon} title={ACCESS.starting.title} />
        </Screen>
      );
    case 'clearing':
      return (
        <Screen detail={ACCESS.clearing.detail}>
          <EmptyState icon={ACCESS.clearing.icon} title={ACCESS.clearing.title} />
        </Screen>
      );
    case 'unrecordable': {
      const words = withoutAccess(access.recording) ? ACCESS.withoutAccess : ACCESS.unrecordable;
      return (
        <Screen detail={words.detail}>
          <EmptyState icon={words.icon} title={words.title} />
          <ListRows
            label={words.kinds}
            rows={(recordedOf(state)?.kinds ?? []).map((kind) => ({ id: kind.id, title: kind.label, tip: typeStateWord(kind.state), meta: <Marks marks={recordedMarksOf(kind, say).slice(0, 1)} focusable={false} /> }))}
          />
        </Screen>
      );
    }
  }
}
