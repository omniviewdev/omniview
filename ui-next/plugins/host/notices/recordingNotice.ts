import type { NoticesStore } from '../../../shell';
import { HISTORY_SETTINGS_TARGET } from '../../../shell/settings/model/target';
import type { RecordedStore } from '../../../shell/settings/model/recordedConnections';

// The one notice that recording began. A profile whose history records every connection (`all`, the default) while it is on was never asked: a notice, "Recording connections", with one sentence and Settings, says so once. It is shown the first
// time a window sees the history on in `all` and has not been told that it was shown, and then it is remembered with the host's settings (`graphHistory.noticed`), so that no window shows it again, in this launch or another. A profile that chose its
// connections before there was a mode keeps `chosen` and is never shown it; a person who chose a mode has seen what it means and is not shown it either (`RecordedStore.setMode`). The rest of what recording is is in Settings.

export const RECORDING_NOTICE = {
  title: 'Recording connections',
  text: 'Changes to the resources of your connections are saved on this computer.',
  settings: 'Settings',
  /** One record for the key per ten minutes, whatever asks. */
  key: 'graph-history/recording',
} as const;

/** What the notice reads of the window's recorded connections: the store of the setting. */
export type RecordingNoticeSource = Pick<
  RecordedStore,
  'getSnapshot' | 'subscribe' | 'markNoticed'
>;

/**
 * Shows the notice when it is due and remembers that it was shown, once for this window; answers what ends the watch. It waits while the settings are not read (loading, or unreadable), and for a history that is off or a mode that records only
 * what was chosen, which is not recording that began. `openSettings` is the window's way to the Settings page, called with its target.
 */
export function watchRecordingNotice(
  recorded: RecordingNoticeSource,
  notices: Pick<NoticesStore, 'notify'>,
  openSettings: (target: string) => void,
): () => void {
  let shown = false;
  const look = (): void => {
    const state = recorded.getSnapshot();
    if (shown || state.phase !== 'ready' || !state.on || state.mode !== 'all' || state.noticed) {
      return;
    }

    shown = true;
    notices.notify({
      title: RECORDING_NOTICE.title,
      detail: RECORDING_NOTICE.text,
      severity: 'info',
      initiator: 'system',
      key: RECORDING_NOTICE.key,
      actions: [
        {
          id: 'settings',
          label: RECORDING_NOTICE.settings,
          primary: true,
          run: () => {
            openSettings(HISTORY_SETTINGS_TARGET);
          },
        },
      ],
    });
    // A host that cannot remember it shows it again, which is better than a person who was never told.
    recorded.markNoticed().catch(() => undefined);
  };

  const stop = recorded.subscribe(look);
  look();
  return stop;
}
