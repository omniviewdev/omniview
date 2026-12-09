import { Button, EmptyState, InspectorPanel, KeyValue, Notice, Stack, type KeyValueRow } from '@omniviewdev/kit';
import type { BindMode, Target } from './BindSheet';
import type { SlotRow } from './core/slots';
import { entryOf, SLOTS, TYPE_WORDS } from './core/words';
import styles from './CredentialsPage.module.css';
import { statusOf } from './Detail';

// The detail of the slot on screen, as the quick-view panel of the window's other pages: the connection by name, where the slot stands, what it takes and what is bound to it, and what a person can do with it: choose a credential for it (which binds an unbound slot and
// changes a bound one) and clear it. Both go through the sheet that asks first (`BindSheet`); a plugin that does not run is asked nothing, and a damaged record of a connection's bindings has no slot to choose for: it is cleared.

type DetailProps = { readonly row: SlotRow | undefined; readonly onBind: (mode: BindMode) => void; readonly onClose: () => void };

const targetOf = (row: SlotRow): Target => ({ connection: row.connection, slot: row.slot, name: row.name, connected: row.connected });

export function SlotDetail({ row, onBind, onClose }: DetailProps) {
  const facts: KeyValueRow[] =
    row === undefined
      ? []
      : [
        { label: SLOTS.facts.plugin, value: row.running ? row.pluginName : `${row.pluginName} (stopped)` },
        { label: SLOTS.facts.connection, value: row.name },
        ...(row.slot === '' ? [] : [{ label: SLOTS.facts.slot, value: row.slot, mono: true }]),
        ...(row.accepts.length === 0 ? [] : [{ label: SLOTS.facts.takes, value: row.accepts.map((id) => entryOf(TYPE_WORDS, id) ?? id).join(', ') }]),
        ...(row.bound === undefined ? [] : [{ label: SLOTS.facts.credential, value: row.label }]),
      ];

  return (
    <aside tabIndex={-1} className={styles.detail} aria-label="Slot details" data-cu-part="detail">
      {row === undefined ? (
        <EmptyState compact icon="plug" title={SLOTS.select.title} hint={SLOTS.select.hint} />
      ) : (
        <InspectorPanel title={row.name} icon="plug" meta={row.pluginName} status={statusOf(row.face)} onClose={onClose}>
          {row.running ? (
            <Stack direction="row" data-cu-part="actions">
              {row.slot === '' ? null : (
                <Button
                  size="compact"
                  onClick={(event) => {
                    // The sheet gives the focus back to what opened it, which must hold it when it opens: a Mac browser does not focus a button that was pressed.
                    event.currentTarget.focus();
                    onBind({ kind: 'change', plugin: row.plugin, meta: row.name, use: targetOf(row), current: row.bound });
                  }}
                >
                  {SLOTS.actions.choose}
                </Button>
              )}
              {row.bound === undefined ? null : (
                <Button
                  size="compact"
                  onClick={(event) => {
                    event.currentTarget.focus();
                    onBind({ kind: 'clear', plugin: row.plugin, meta: row.name, use: targetOf(row), current: row.bound });
                  }}
                >
                  {SLOTS.actions.clear}
                </Button>
              )}
            </Stack>
          ) : null}
          <KeyValue rows={facts} />
          {row.problem && row.note !== '' ? <Notice tone={row.face.role === 'error' ? 'error' : 'warning'}>{row.note}</Notice> : null}
          {row.refusal === undefined ? null : (
            <Notice tone="error" title={row.name} data-cu-part="refusal">
              {`${row.refusal.label}. ${row.refusal.line}`}
            </Notice>
          )}
        </InspectorPanel>
      )}
    </aside>
  );
}
