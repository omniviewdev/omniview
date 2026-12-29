import { Button, Icon, type IconName } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type { State } from './core/types';
import styles from './StatusLane.module.css';

// The status lane of a plugin's detail (ch16 S133, S135): one box, 80 px at least, that says the plugin's state in the host's words (a headline and a sentence). It has the mock's two looks; a quiet lane with nothing to press is announced and not drawn. The QUIET
// lane (the inline fill, muted words, no edge and no glyph) is for a plugin that runs or is off (the header's chip and button say it, and the switch moves nothing under them), for one that is on its way (starting, starting again, stopping,
// being removed) and while this page's own work on it is under way (`working`, whatever the host's state is meanwhile): there is nothing to flag, and the header's progress is the one presenter of the work. A NOTICE (the fill and edge of its
// tone, and the glyph of its tone) is for every other state: a fault, a plugin running with errors, one that is stopped, or in a state this version does not know. The lane is a polite status: the page announces nothing by itself beyond it. Nothing a plugin wrote is in it: the model gives only the host's
// own words.

export function StatusLane({
  state,
  working,
  update,
  actions,
}: {
  readonly state: State;
  readonly working: boolean;
  readonly update?: { readonly label: string; readonly show: () => void } | undefined;
  /** What can be done about it, under the sentence, in the room the box has anyway. */
  readonly actions?: ReactNode;
}) {
  const quiet = state.kind === 'running' || state.kind === 'disabled' || state.busy || working;
  // A fault and a warning have a glyph of their own; every other notice is information.
  const glyph: IconName =
    state.tone === 'error'
      ? 'status-error'
      : state.tone === 'warning'
        ? 'status-warning'
        : 'status-info';
  // A quiet lane with nothing to press only repeats the header's chip and progress: it is announced and not drawn.
  const silent = quiet && update === undefined;
  return (
    <div
      className={styles.lane}
      role="status"
      data-pl-part="lane"
      data-pl-tone={state.tone}
      data-pl-refused={state.kind === 'incompatible' ? 'true' : undefined}
      data-pl-quiet={quiet ? 'true' : undefined}
      data-pl-silent={silent ? 'true' : undefined}
    >
      {quiet ? (
        <>
          <p className={styles.line}>
            {update === undefined ? null : <span className={styles.unseen}>{state.title} </span>}
            <strong>{update?.label ?? state.title}</strong>
          </p>
          <p className={styles.line}>
            {update === undefined ? (
              state.sentence
            ) : (
              <Button variant="ghost" size="row" onClick={update.show}>
                Release notes
              </Button>
            )}
          </p>
        </>
      ) : (
        <>
          <Icon name={glyph} />
          <div className={styles.text}>
            <p className={styles.words}>
              <strong className={styles.title}>{state.title}</strong>
              {state.sentence}
            </p>
            {actions}
          </div>
        </>
      )}
    </div>
  );
}
