import type { RefObject } from 'react';
import type { PanelState, ToolId } from '../core/panel';
import { normaliseIdentity } from '../core/tabs/subject';
import { StripList, StripRows, type StripRow } from '../StripList';
import { useTabs } from '../tabs/context';
import { askBodyFocus } from './bodyFocus';
import { usePanel } from './context';
import { pageContextOf, usePanelSelector, useSessionIds } from './hooks';
import { SessionLead } from './SessionLead';
import { sessionName } from './words';

const snapshot = (state: PanelState) => state;

type Props = {
  readonly scroller: RefObject<HTMLElement | null>;
  readonly tool: ToolId;
  /** What the tool is called. */ readonly label: string;
};

/** The list of all sessions of a tool, at the end of its strip. */
export default function AllSessions({ scroller, tool, label }: Props) {
  return (
    <StripList scroller={scroller} ids={useSessionIds(tool)} label={`All ${label} sessions`}>
      {(done) => <Rows tool={tool} label={`All ${label} sessions`} onDone={done} />}
    </StripList>
  );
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
  const pages = useTabs();
  const state = usePanelSelector(snapshot);
  const { selectors } = store;
  const rows = selectors.sessionIds(state, tool).flatMap((id): StripRow[] => {
    const item = selectors.sessionItem(state, id, pageContextOf(pages));
    if (item === undefined) {
      return [];
    }

    const name = sessionName(item);
    const { connection } = item.context;
    return [
      {
        id,
        name,
        glyph: <SessionLead item={item} />,
        title: item.head + item.tail,
        where: item.scope,
        whose:
          connection !== undefined &&
          connection.name !== '' &&
          item.scope.startsWith(connection.name)
            ? normaliseIdentity(connection)
            : undefined,
        words: [name, connection?.name],
        unsaved: false,
      },
    ];
  });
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
    />
  );
}
