import type { NoticesStore } from '../../shell';
import { refusedByRule, type AgentAccessClient, type AgentAccessRow } from '../../shell/settings/model/agentAccess';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../shell/settings/model/target';

// The notice that saved rules refuse agents. A connection rule follows the ids its connection had, so after an update a connection can be closed to agents by a choice the person made on another id, or by one the app saved for it. While any
// connection is refused that way, a window says so once, with the way to the page that says why and lifts it. The person's own choice on the connection is not news to them, and the default is not a rule.

/** Whether the rule is of an id the connection had: of one that matches no connection no id changed. */
const ofOwnID = (row: AgentAccessRow): boolean =>
  row.blockedFromClaimed || row.noneFromClaimed || (row.inheritedBlockedBy.length > 0 && row.inheritedUnmatched.length === 0);

function detailOf(rows: readonly AgentAccessRow[]): string {
  const [first = '', second = ''] = rows.map((row) => row.connectionName);
  const one = rows.length === 1;
  const names = one ? first : rows.length === 2 ? `${first} and ${second}` : `${first}, ${second} and ${rows.length - 2} more`;
  if (!rows.every(ofOwnID)) {
    return `${names} ${one ? 'is' : 'are'} blocked by ${one ? 'a saved rule' : 'saved rules'}.`;
  }

  return `${names} ${one ? 'was' : 'were'} blocked before ${one ? 'its id' : 'their ids'} changed.`;
}

export const AGENT_ACCESS_NOTICE = {
  settings: 'Agent access',
  key: 'agent-access/refused',
  title: (count: number): string => `Agents are blocked from ${count} ${count === 1 ? 'connection' : 'connections'}`,
} as const;

/**
 * Tells the window which connections are refused, and tells it again only for one it has not named (plugins list late); takes
 * the notice away when none is refused any more. Answers what ends the watch.
 */
export function watchAgentAccessNotice(
  client: Pick<AgentAccessClient, 'list' | 'onChanged'>,
  notices: Pick<NoticesStore, 'notify'>,
  openSettings: (target: string) => void,
): () => void {
  let done = false;
  let reads = 0;
  const named = new Set<string>();
  let shown: { readonly dismiss: () => boolean } | undefined;
  const say = (rows: readonly AgentAccessRow[]): void => {
    if (rows.length === 0) {
      shown?.dismiss();
      shown = undefined;
      return;
    }

    const keys = rows.map((row) => `${row.pluginID}/${row.connectionID}`);
    if (keys.every((key) => named.has(key))) {
      return;
    }

    for (const key of keys) {
      named.add(key);
    }

    shown?.dismiss();
    shown = notices.notify({
      title: AGENT_ACCESS_NOTICE.title(rows.length),
      detail: detailOf(rows),
      severity: 'warning',
      initiator: 'system',
      // A key of its own for each telling: a record that folds keeps the title it had.
      key: `${AGENT_ACCESS_NOTICE.key}/${named.size}`,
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
  };

  const look = (): void => {
    const read = ++reads;
    client.list().then(
      (rows) => {
        // Only the latest read speaks.
        if (!done && read === reads) {
          say(rows.filter(refusedByRule));
        }
      },
      // A list that cannot be read says nothing: the page says it when it is opened.
      () => undefined,
    );
  };

  const stop = client.onChanged(look);
  look();
  return () => {
    done = true;
    stop();
  };
}
