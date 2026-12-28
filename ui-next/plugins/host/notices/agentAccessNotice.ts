import type { NoticesStore } from '../../../shell';
import {
  refusedByRule,
  type AgentAccessClient,
  type AgentAccessRow,
} from '../../../shell/settings/model/agentAccess';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../../shell/settings/model/target';

// The notice that saved rules refuse agents. A connection rule follows the ids its connection had, so after an update a connection can be closed to agents by a choice the person made on another id, or by one the app saved for it. While any
// connection is refused that way, a window says so once, with the way to the page that says why and lifts it. The person's own choice on the connection is not news to them, and the default is not a rule.

/** Whether the rule is of an id the connection had: of one that matches no connection no id changed. */
const ofOwnID = (row: AgentAccessRow): boolean =>
  row.blockedFromClaimed ||
  row.noneFromClaimed ||
  (row.inheritedBlockedBy.length > 0 && row.inheritedUnmatched.length === 0);

/** How much of a connection's name the notice shows. */
const NAME_LENGTH = 40;

/** A plugin's own text, quoted so that it does not read as the host's words: short, and without control characters, direction characters and the quotes that would end it. */
function quoted(name: string): string {
  const plain = Array.from(name.replace(/[\p{Cc}\p{Cf}“”]/gu, ''));
  return `“${plain.length > NAME_LENGTH ? `${plain.slice(0, NAME_LENGTH).join('')}…` : plain.join('')}”`;
}

/** Whether a connection that is open is among them: it is refused its tools, and is not blocked. */
const someOpen = (rows: readonly AgentAccessRow[]): boolean =>
  rows.some((row) => row.effectiveAccess);

function detailOf(rows: readonly AgentAccessRow[]): string {
  const [first = '', second = ''] = rows.map((row) => quoted(row.connectionName));
  const one = rows.length === 1;
  const names = one
    ? first
    : rows.length === 2
      ? `${first} and ${second}`
      : `${first}, ${second} and ${rows.length - 2} more`;
  const closed = someOpen(rows) ? 'closed to agents' : 'blocked';
  if (!rows.every(ofOwnID)) {
    return `${names} ${one ? 'is' : 'are'} ${closed} by ${one ? 'a saved rule' : 'saved rules'}.`;
  }

  return `${names} ${one ? 'was' : 'were'} ${closed} before ${one ? 'its id' : 'their ids'} changed.`;
}

/** What is said once when this start took over a change the person made in the earlier version: the server is off then, so no rule of a row has anything to say. */
const EARLIER_NOTICE = {
  key: 'agent-access/earlier',
  title: 'The agent server is off',
  detail:
    'An earlier version changed agent access. Check what agents may reach, then turn the server on.',
} as const;

export const AGENT_ACCESS_NOTICE = {
  settings: 'Agent access',
  key: 'agent-access/refused',
  title: (rows: readonly AgentAccessRow[]): string =>
    `Agents are ${someOpen(rows) ? 'kept out of' : 'blocked from'} ${rows.length} ${rows.length === 1 ? 'connection' : 'connections'}`,
} as const;

/**
 * Tells the window which connections are refused. It tells it anew for one it has not named (plugins list late), and, while the
 * notice is still open, when one is settled; it takes the notice away when none is refused. Answers what ends the watch.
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
  let saying = '';
  let tellings = 0;
  let toldOfEarlier = false;
  const openAccess = {
    id: 'agent-access',
    label: AGENT_ACCESS_NOTICE.settings,
    primary: true,
    run: () => {
      openSettings(AGENT_ACCESS_SETTINGS_TARGET);
    },
  };
  const say = (rows: readonly AgentAccessRow[]): void => {
    if (rows.length === 0) {
      shown?.dismiss();
      shown = undefined;
      saying = '';
      return;
    }

    const keys = rows.map((row) => `${row.pluginID}/${row.connectionID}`);
    const all = keys.join('\n');
    if (all === saying) {
      return;
    }

    saying = all;
    const unnamed = keys.filter((key) => !named.has(key));
    // What it takes away was still open: of one the person closed, or that is gone, only a connection it has not named is news.
    const open = shown?.dismiss() ?? false;
    shown = undefined;
    if (unnamed.length === 0 && !open) {
      return;
    }

    for (const key of unnamed) {
      named.add(key);
    }

    tellings += 1;
    shown = notices.notify({
      title: AGENT_ACCESS_NOTICE.title(rows),
      detail: detailOf(rows),
      severity: 'warning',
      initiator: 'system',
      // A key of its own for each telling: a record that folds keeps the title it had.
      key: `${AGENT_ACCESS_NOTICE.key}/${tellings}`,
      actions: [openAccess],
    });
  };

  const look = (): void => {
    const read = ++reads;
    client.list().then(
      (rows) => {
        // Only the latest read speaks.
        if (!done && read === reads) {
          if (!toldOfEarlier && rows.some((row) => row.takenFromEarlier)) {
            toldOfEarlier = true;
            notices.notify({
              title: EARLIER_NOTICE.title,
              detail: EARLIER_NOTICE.detail,
              severity: 'warning',
              initiator: 'system',
              key: EARLIER_NOTICE.key,
              actions: [openAccess],
            });
          }

          // While the server is off no agent reaches anything: there is nothing of a rule to say.
          say(rows.filter((row) => !row.serverOff && refusedByRule(row)));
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
