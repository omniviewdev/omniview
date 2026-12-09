import { useMemo, useState } from 'react';
import type { PageMemory } from '../../page';
import type { BindMode } from './BindSheet';
import { ConnectionsList } from './ConnectionsList';
import { slotRowsOf } from './core/slots';
import styles from './CredentialsPage.module.css';
import type { SlotDeclarations } from './hooks';
import { SlotDetail } from './SlotDetail';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// The connections' side of the page: a list of the slots of each connection and, beside it, the detail of the one on screen. The facts are the credential list's own (what is bound to what), seen from the connection; what each plugin declares is read by the page, only
// while this side is shown (the side that lists credentials reads none of it). What a person chooses on it is the same sheet as the credentials' side asks with, and how a change ended is the same panel.

type ViewProps = {
  readonly snapshot: CredentialsSnapshot;
  readonly store: Pick<CredentialsStore, 'refresh'>;
  /** What each plugin declares, read by the page (`useSlotDeclarations`): it outlives this view, so that coming back to it from a change's panel reads nothing again. */
  readonly declarations: SlotDeclarations;
  readonly memory: PageMemory | undefined;
  readonly onBind: (mode: BindMode) => void;
  readonly onCredentials: () => void;
};

export function ConnectionsView({ snapshot, store, memory, declarations, onBind, onCredentials }: ViewProps) {
  const { slotsOf, read } = declarations;
  const rows = useMemo(() => slotRowsOf(snapshot.rows, snapshot.offering, snapshot.connectionsOf, slotsOf), [snapshot.rows, snapshot.offering, snapshot.connectionsOf, slotsOf]);
  // The slot the person chose while it is there, else the first, and none once they closed the detail: as the credentials' side shows its own.
  const [chosen, setChosen] = useState<string | null | undefined>(undefined);
  const selected = chosen === null ? undefined : (rows.find((row) => row.key === chosen) ?? rows[0]);
  return (
    <>
      <div className={styles.list} data-cu-part="list" data-cu-body="list" data-cu-view="connections">
        <ConnectionsList snapshot={snapshot} store={store} memory={memory} rows={rows} declared={read} selected={selected?.key} onSelect={setChosen} onCredentials={onCredentials} />
      </div>
      <SlotDetail
        row={selected}
        onBind={onBind}
        onClose={() => {
          setChosen(null);
        }}
      />
    </>
  );
}
