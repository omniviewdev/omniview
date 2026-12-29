import { lazy, Suspense, useMemo, useState } from 'react';
import type { PageMemory } from '../../page';
import type { BindMode } from './BindSheet';
import { ConnectionsList } from './ConnectionsList';
import { NO_SLOTS, slotRowsOf, type SlotRow } from './core/slots';
import styles from './CredentialsPage.module.css';
import { SlotDetail } from './SlotDetail';
import type { CredentialsSnapshot, CredentialsStore } from './store';

// Loaded when the detail of a slot of a plugin that runs is first shown. A part that cannot be loaded says so in its place, and the rest of the page works. Its place is at the foot of the detail, so that nothing moves when it arrives.
const Suggested = lazy(async () =>
  import('./Suggested').catch(() => ({
    default: ({ row }: { readonly row: SlotRow }) => (
      <>{row.needsBinding && <p>Couldn't load suggestions. Reload Omniview.</p>}</>
    ),
  })),
);

// The connections' side of the page: a list of the slots of each connection and, beside it, the detail of the one on screen. The facts are the credential list's own (what is bound to what), seen from the connection, and what each plugin declares of its slots is the store's (read with
// its inventory). What a person chooses on it is the same sheet as the credentials' side asks with, and how a change ended is the same panel.

type ViewProps = {
  readonly snapshot: CredentialsSnapshot;
  readonly store: CredentialsStore;
  readonly memory: PageMemory | undefined;
  readonly onBind: (mode: BindMode) => void;
  readonly onCredentials: () => void;
};

export function ConnectionsView({ snapshot, store, memory, onBind, onCredentials }: ViewProps) {
  const { declared, declaredAll, words } = snapshot;
  const rows = useMemo(
    () =>
      slotRowsOf(
        snapshot.rows,
        snapshot.offering,
        snapshot.connectionsOf,
        (plugin) => declared(plugin)?.slots ?? NO_SLOTS,
        words,
      ),
    [snapshot.rows, snapshot.offering, snapshot.connectionsOf, declared, words],
  );
  // The slot the person chose while it is there, else the first, and none once they closed the detail: as the credentials' side shows its own.
  const [chosen, setChosen] = useState<string | null | undefined>(undefined);
  const selected =
    chosen === null ? undefined : (rows.find((row) => row.key === chosen) ?? rows[0]);
  return (
    <>
      <div
        className={styles.list}
        data-ov-area="content"
        data-cu-part="list"
        data-cu-body="list"
        data-cu-view="connections"
      >
        <ConnectionsList
          snapshot={snapshot}
          store={store}
          memory={memory}
          rows={rows}
          declared={declaredAll}
          selected={selected?.key}
          onSelect={setChosen}
          onCredentials={onCredentials}
        />
      </div>
      <SlotDetail
        row={selected}
        onBind={onBind}
        onClose={() => {
          setChosen(null);
        }}
        suggested={
          selected?.running === true ? (
            <Suspense fallback={selected.needsBinding && <p>{'Reading suggestions\u2026'}</p>}>
              <Suggested key={selected.key} row={selected} snapshot={snapshot} store={store} />
            </Suspense>
          ) : null
        }
      />
    </>
  );
}
