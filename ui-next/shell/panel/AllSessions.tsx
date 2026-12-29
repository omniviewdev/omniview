import { Avatar, Button } from '@omniviewdev/kit';
import type { RefObject } from 'react';
import type { PanelState, ToolId } from '../core/panel';
import type { TabContext } from '../core/tabs';
import { connectionGroup } from '../core/tabs/context';
import { normaliseIdentity } from '../core/tabs/subject';
import { Plate } from '../Plate';
import { StripList, StripRows, type StripRow } from '../StripList';
import { askBodyFocus } from './bodyFocus';
import { usePanel } from './context';
import { usePanelSelector, useSessionIds } from './hooks';
import { SessionLead } from './SessionLead';
import { useEnvironment } from './SessionPlace';
import { sessionName } from './words';

/** What the sessions of no connection stand under. */
const NO_CONNECTION = 'This computer';

const snapshot = (state: PanelState) => state;

type Props = {
  readonly scroller: RefObject<HTMLElement | null>;
  readonly tool: ToolId;
  /** What the tool is called. */ readonly label: string;
};

/** The list of all sessions of a tool, at the end of its strip. */
export default function AllSessions({ scroller, tool, label }: Props) {
  return (
    <StripList
      scroller={scroller}
      ids={useSessionIds(tool)}
      label={`All ${label} sessions`}
      counted
    >
      {(done) => <Rows tool={tool} label={`All ${label} sessions`} onDone={done} />}
    </StripList>
  );
}

/** The word of the environment a connection is of. */
function Environment({ context }: { readonly context: TabContext }) {
  return <Plate environment={useEnvironment(context)} />;
}

/** Every session in the strip's order, found by its title, its connection and its state, each by its whole name. */
function Rows({
  tool,
  label,
  onDone,
}: {
  readonly tool: ToolId;
  readonly label: string;
  readonly onDone: () => void;
}) {
  const { store } = usePanel();
  const state = usePanelSelector(snapshot);
  const { selectors } = store;
  const rows = selectors.sessionIds(state, tool).flatMap((id): StripRow[] => {
    const item = selectors.sessionItem(state, id);
    if (item === undefined) {
      return [];
    }

    const name = sessionName(item);
    const { connection } = item.context;
    const identity = connection && normaliseIdentity(connection);
    return [
      {
        id,
        name,
        glyph: <SessionLead item={item} />,
        title: item.head + item.tail,
        where: item.qualifier,
        heading: {
          key: connectionGroup(item.context) ?? '',
          name: connection?.name ?? NO_CONNECTION,
          glyph: identity === undefined ? null : <Avatar identity={identity} size={16} />,
          mark: <Environment context={item.context} />,
        },
        words: [name, connection?.name],
        unsaved: false,
      },
    ];
  });
  const over = selectors
    .sessionIds(state, tool)
    .filter((id) => ['ended', 'failed'].includes(state.sessions[id]?.state ?? ''));
  return (
    <StripRows
      label={label}
      search="Search sessions"
      none="No session matches"
      rows={rows}
      current={selectors.activeSession(state, tool)}
      onDone={onDone}
      onGo={(id) => {
        store.activateSession(id);
        askBodyFocus(store, id);
      }}
      onClose={(id) => store.closeSession(id).status === 'done'}
      foot={
        over.length === 0 ? undefined : (
          <Button
            size="compact"
            onClick={() => {
              for (const id of over) {
                store.closeSession(id);
              }

              onDone();
            }}
          >
            {`Close ${String(over.length)} ended`}
          </Button>
        )
      }
    />
  );
}
