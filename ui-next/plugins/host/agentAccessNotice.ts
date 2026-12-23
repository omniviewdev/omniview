import type { NoticesStore } from '../../shell';
import { refusedByRule, type AgentAccessClient } from '../../shell/settings/model/agentAccess';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../shell/settings/model/target';

// The one notice that saved rules refuse agents. A connection rule follows the ids its connection had, so after an update a connection can be closed to agents by a choice the person made on another id, or by one the app saved for it. While any
// connection is refused that way, a window says so once, with the way to the page that says why and lifts it. The person's own choice on the connection is not news to them, and the default is not a rule.

export const AGENT_ACCESS_NOTICE = {
  title: 'Saved rules refuse agents',
  settings: 'Agent access',
  key: 'agent-access/refused',
  detail: (count: number): string => (count === 1
    ? '1 connection is refused by a rule saved under another id.'
    : `${count} connections are refused by rules saved under other ids.`),
} as const;

/** Shows the notice when a connection is refused, once for this window, and then stops watching; answers what ends the watch. The connections are read when the window starts and again when the host says they changed: plugins list them late. */
export function watchAgentAccessNotice(
  client: Pick<AgentAccessClient, 'list' | 'onChanged'>,
  notices: Pick<NoticesStore, 'notify'>,
  openSettings: (target: string) => void,
): () => void {
  let done = false;
  let reads = 0;
  let stop: () => void = () => undefined;
  const end = (): void => {
    done = true;
    stop();
  };

  const look = (): void => {
    const read = ++reads;
    client.list().then(
      (rows) => {
        const count = rows.filter(refusedByRule).length;
        // Only the latest read speaks.
        if (done || read !== reads || count === 0) {
          return;
        }

        end();
        notices.notify({
          title: AGENT_ACCESS_NOTICE.title,
          detail: AGENT_ACCESS_NOTICE.detail(count),
          severity: 'warning',
          initiator: 'system',
          key: AGENT_ACCESS_NOTICE.key,
          actions: [
            {
              id: 'agent-access',
              label: AGENT_ACCESS_NOTICE.settings,
              primary: true,
              run: () => {
                openSettings(AGENT_ACCESS_SETTINGS_TARGET);
              },
            },
          ],
        });
      },
      // A list that cannot be read says nothing: the page says it when it is opened.
      () => undefined,
    );
  };

  stop = client.onChanged(look);
  look();
  return end;
}
