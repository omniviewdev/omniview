import { Button, EmptyState, KeyValue, ListRows, Notice, Status } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { connectionName, failureRows, problemLine, recordedOf, withoutAccess } from '../core/present';
import { ACCESS, typeStateWord } from '../words';
import styles from './Page.module.css';

// What the page says when there is no graph to draw because the history cannot be read for the connection: it is to be chosen, nothing records, recording is off, it is not connected, it is starting, it is unavailable, or the read failed. Each has a
// glyph, a title and a sentence, and the way out beside it; none is an empty graph. "Not available in this build" is the sentence of a page nobody can open (the window does not offer it), and is here only for a route that gets past that.

/** The page of Settings that holds the recording of history. */
const SETTINGS_TARGET = '/settings?category=graphHistory';

function Screen({ children }: { readonly children: ReactNode }) {
  return <div className={styles.screen}>{children}</div>;
}

type ScreenProps = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  /** Opens Settings at a page. Absent: the window has none, and the way to it is not offered. */
  readonly openSettings: ((target: string) => void) | undefined;
};

export function AccessScreen({ model, state, openSettings }: ScreenProps) {
  const { access } = state;
  const name = connectionName(state);
  const choose =
    openSettings === undefined ? null : (
      <Button
        onClick={() => {
          openSettings(SETTINGS_TARGET);
        }}
      >
        {ACCESS.off.choose}
      </Button>
    );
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
        <Screen>
          <EmptyState icon={ACCESS.choose.icon} title={ACCESS.choose.title} hint={ACCESS.choose.hint} />
        </Screen>
      );
    case 'none':
      return access.why === 'nothing-recorded' ? (
        <Screen>
          <EmptyState icon={ACCESS.nothingRecorded.icon} title={ACCESS.nothingRecorded.title} hint={ACCESS.nothingRecorded.hint} />
          {choose === null ? null : <div className={styles.actions}>{choose}</div>}
        </Screen>
      ) : access.why === 'none-connected' ? (
        <Screen>
          <EmptyState icon={ACCESS.noneConnected.icon} title={ACCESS.noneConnected.title} hint={ACCESS.noneConnected.hint} />
        </Screen>
      ) : (
        <Screen>
          <EmptyState icon={ACCESS.unreadable.icon} title={ACCESS.unreadable.title} hint={ACCESS.unreadable.hint} />
        </Screen>
      );
    case 'failed':
      return (
        <Screen>
          <Notice
            tone="error"
            title={ACCESS.failed.title}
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
          >
            {problemLine(access.problem)}
          </Notice>
          <KeyValue rows={failureRows(state, 'access', name).map((row) => ({ label: row.label, value: row.value, mono: row.mono }))} />
        </Screen>
      );
    case 'off':
      return (
        <Screen>
          <EmptyState icon={ACCESS.off.icon} title={ACCESS.off.title(name)} hint={ACCESS.off.hint} />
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
            {choose}
          </div>
          {state.turningOn.failed ? (
            <Notice tone="error" title={ACCESS.off.failedTitle}>
              {ACCESS.off.failed}
            </Notice>
          ) : null}
          <Notice tone="info" title={ACCESS.off.memoryTitle}>
            {ACCESS.off.memory}
          </Notice>
        </Screen>
      );
    case 'unavailable':
      // graph-history: remove at publication
      return access.reason === 'notInBuild' ? (
        <Screen>
          <EmptyState icon={ACCESS.notInBuild.icon} title={ACCESS.notInBuild.title} hint={ACCESS.notInBuild.hint} />
        </Screen>
      ) : (
        <Screen>
          <EmptyState icon={ACCESS.file.icon} title={ACCESS.file.title} hint={ACCESS.file.hint} />
        </Screen>
      );
    case 'not-connected':
      return (
        <Screen>
          <EmptyState icon={ACCESS.notConnected.icon} title={ACCESS.notConnected.title(name)} hint={ACCESS.notConnected.hint} />
        </Screen>
      );
    case 'starting':
      return (
        <Screen>
          <EmptyState icon={ACCESS.starting.icon} title={ACCESS.starting.title} hint={ACCESS.starting.hint} />
        </Screen>
      );
    case 'unrecordable': {
      const words = withoutAccess(access.recording) ? ACCESS.withoutAccess : ACCESS.unrecordable;
      return (
        <Screen>
          <EmptyState icon={words.icon} title={words.title(name)} hint={words.hint} />
          <ListRows label={words.kinds} rows={(recordedOf(state)?.kinds ?? []).map((kind) => ({ id: kind.id, title: kind.label, meta: typeStateWord(kind.state) }))} />
        </Screen>
      );
    }
  }
}
