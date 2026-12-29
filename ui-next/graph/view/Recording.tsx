import { Badge, Status } from '@omniviewdev/kit';
import type { GraphSnapshot } from '../core/model';
import { recordedKinds, withoutAccess } from '../core/present';
import { CONNECTION } from '../words';
import styles from './Page.module.css';

// What the rail and the structure say of recording.

/** Recording, as the rail says it: the vocabulary's static dot and the word (the dot that pulses is Live, which follows now; the play glyph is Run). The dot names it, for the tip and for assistive technology, so the word is not read twice. */
export function Recording({ children }: { readonly children: string }) {
  return (
    <span className={styles.recording} data-graph-part="recording">
      <Badge icon="dot" tone="success" label={children} focusable={false} />
      <span aria-hidden="true">{children}</span>
    </span>
  );
}

/**
 * What the host does with the connection, in a word: it follows from the access and from what the host does with each kind, and says nothing while the access is still being read or has failed. It says "Recording" only of a connection whose kinds
 * are all recorded, and how many of them are when some are not.
 */
export function RecordingStatus({ state }: { readonly state: GraphSnapshot }) {
  const { access } = state;
  switch (access.kind) {
    case 'ready': {
      const { recorded, meant } = recordedKinds(access.recording);
      if (recorded === meant) {
        return <Recording>{CONNECTION.recording}</Recording>;
      }

      return recorded === 0 ? (
        <Status role="progress">{CONNECTION.starting}</Status>
      ) : (
        <Recording>{CONNECTION.recordingSome(recorded, meant)}</Recording>
      );
    }

    case 'starting':
      return <Status role="progress">{CONNECTION.starting}</Status>;
    case 'unrecordable':
      return (
        <Status role="stopped">
          {withoutAccess(access.recording) ? CONNECTION.withoutAccess : CONNECTION.unrecordable}
        </Status>
      );
    case 'not-connected':
      return <Status role="stopped">{CONNECTION.waiting}</Status>;
    case 'off':
      return <Status role="stopped">{CONNECTION.notRecording}</Status>;
    // The pane says that the history is being cleared, and the rail does not say it twice.
    case 'clearing':
    case 'loading':
    case 'choose':
    case 'none':
    case 'failed':
    case 'unavailable':
      return null;
  }
}
