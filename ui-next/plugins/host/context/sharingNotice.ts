import type { NoticesStore } from '../../../shell';
import type { NoticeHandle } from '../../../shell/core/notices/types';
import { isRefused } from '../../../shell/settings/model/failureText';
import type { AgentServerClient, ContextSharing } from '../../../shell/settings/model/agentServer';

// The notice of a server that was on before the person was shown what sharing shows: the host shares nothing until they answer, and this is where they are asked. It stays until it is answered; one that is dismissed unanswered is said again when the app next starts.

/** What the notice and the item ask of the host's settings of the agent server. */
export type SharingServer = {
  readonly read: () => Promise<{ readonly contextUnanswered: boolean; readonly running: boolean }>;
  readonly setContextSharing: AgentServerClient['setContextSharing'];
  readonly onChanged: (listener: () => void) => () => void;
};

/** Says the notice while the answer is open, and takes it away when it is not. Answers what ends the watch. */
export function watchSharingNotice(
  server: SharingServer,
  notices: Pick<NoticesStore, 'notify' | 'remove'>,
): () => void {
  let done = false;
  let reads = 0;
  let shown: Pick<NoticeHandle, 'id' | 'dismiss'> | undefined;
  const answer = (level: ContextSharing) => async (): Promise<void> => {
    try {
      await server.setContextSharing(level);
    } catch (error) {
      // The press closed the notice before the host had answered: while the answer is open it is asked again, as a new notice and not one that counts itself.
      if (shown !== undefined) {
        notices.remove(shown.id);
        shown = undefined;
      }

      look();
      // A no in the host's question is no answer, and nothing failed.
      if (!isRefused(error)) {
        throw error;
      }
    }
  };

  const look = (): void => {
    const read = ++reads;
    server.read().then(
      ({ contextUnanswered }) => {
        // Only the latest read speaks.
        if (done || read !== reads) {
          return;
        }

        if (!contextUnanswered) {
          shown?.dismiss();
          shown = undefined;
          return;
        }

        shown ??= notices.notify({
          title: 'Agents can be told what you have open',
          detail: 'The agent server is on. Nothing is shared until you choose.',
          severity: 'info',
          asks: true,
          initiator: 'system',
          key: 'agent-context/unanswered',
          actions: [
            { id: 'share', label: 'Share the page', primary: true, run: answer('page') },
            { id: 'keep', label: 'Keep off', run: answer('off') },
          ],
        });
      },
      // Settings that cannot be read say nothing: the host shares nothing until it is answered.
      () => undefined,
    );
  };

  const stop = server.onChanged(look);
  look();
  return () => {
    done = true;
    stop();
  };
}
