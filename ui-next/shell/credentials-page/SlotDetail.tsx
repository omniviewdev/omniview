import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import {
  Button,
  EmptyState,
  InspectorPanel,
  KeyValue,
  Notice,
  type KeyValueRow,
} from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import { ConnectionLabel } from '../ConnectionLabel';
import type { BindMode, Target } from './BindSheet';
import type { SlotRow } from './core/slots';
import { SLOTS } from './core/words';
import styles from './CredentialsPage.module.css';
import { useCredentialHeader } from './CredentialState';
import { PluginMarkIcon, useMark } from './marks';

// The detail of the slot on screen, as the quick-view panel of the window's other pages: the connection by name, where the slot stands, what it takes and what is bound to it, and what a person can do with it: choose a credential for it (which binds an unbound slot and
// changes a bound one) and clear it. Both go through the sheet that asks first (`BindSheet`); a plugin that does not run is asked nothing, and a damaged record of a connection's bindings has no slot to choose for: it is cleared.

type DetailProps = {
  readonly row: SlotRow | undefined;
  readonly onBind: (mode: BindMode) => void;
  readonly onClose: () => void;
  /** What the host suggests for the slot, where nothing is bound to it. */ readonly suggested?: ReactNode;
};

const targetOf = (row: SlotRow): Target => ({
  connection: row.connection,
  slot: row.slot,
  slotTitle: row.slotTitle,
  name: row.name,
  connected: row.connected,
});

export function SlotDetail({ row, onBind, onClose, suggested }: DetailProps) {
  const mark = useMark(row?.plugin ?? '');
  const status = useCredentialHeader(row?.face);
  const facts: KeyValueRow[] =
    row === undefined
      ? []
      : [
          {
            label: SLOTS.facts.plugin,
            value: (
              <span className={styles.facet}>
                <PluginMarkIcon mark={mark} size={16} data-cu-part="plugin-mark" />
                {row.running ? row.pluginName : `${row.pluginName} (stopped)`}
              </span>
            ),
          },
          {
            label: SLOTS.facts.connection,
            value: (
              <ConnectionLabel
                connection={{ plugin: row.plugin, key: row.connection, name: row.name }}
              />
            ),
          },
          ...(row.slot === ''
            ? []
            : [
                { label: SLOTS.facts.slot, value: row.slotTitle, mono: row.slotTitle === row.slot },
              ]),
          ...(row.slotNote === '' ? [] : [{ label: 'Used for', value: row.slotNote }]),
          ...(row.takes.length === 0
            ? []
            : [{ label: SLOTS.facts.takes, value: row.takes.join(', ') }]),
          ...(row.bound === undefined ? [] : [{ label: SLOTS.facts.credential, value: row.label }]),
        ];

  return (
    <aside
      tabIndex={-1}
      className={styles.detail}
      data-ov-area="content"
      aria-label="Slot details"
      data-cu-part="detail"
    >
      {row === undefined ? (
        <EmptyState compact icon="plug" title={SLOTS.select.title} hint={SLOTS.select.hint} />
      ) : (
        <InspectorPanel
          title={row.name}
          lead={<PluginMarkIcon mark={mark} size={20} data-cu-part="plugin-mark" />}
          meta={row.pluginName}
          status={status}
          onClose={onClose}
        >
          {row.running ? (
            <div
              role="group"
              aria-label="Actions"
              className={styles.actions}
              data-cu-part="actions"
            >
              {row.slot === '' ? null : (
                <Button
                  size="compact"
                  onClick={(event) => {
                    // The sheet gives the focus back to what opened it, which must hold it when it opens: a Mac browser does not focus a button that was pressed.
                    event.currentTarget.focus();
                    onBind({
                      kind: 'change',
                      plugin: row.plugin,
                      meta: row.name,
                      identity: connectionIdentity({
                        plugin: row.plugin,
                        key: row.connection,
                        name: row.name,
                      }),
                      use: targetOf(row),
                      current: row.bound,
                    });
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
                    onBind({
                      kind: 'clear',
                      plugin: row.plugin,
                      meta: row.name,
                      identity: connectionIdentity({
                        plugin: row.plugin,
                        key: row.connection,
                        name: row.name,
                      }),
                      use: targetOf(row),
                      current: row.bound,
                    });
                  }}
                >
                  {SLOTS.actions.clear}
                </Button>
              )}
            </div>
          ) : null}
          <KeyValue rows={facts} />
          {row.problem && row.note !== '' ? (
            <Notice tone={row.face.role === 'error' ? 'error' : 'warning'}>{row.note}</Notice>
          ) : null}
          {row.refusal === undefined ? null : (
            <Notice tone="error" title={row.name} data-cu-part="refusal">
              {`${row.refusal.label}. ${row.refusal.line}`}
            </Notice>
          )}
          {/* Last, so that what arrives in it moves nothing above. */}
          {suggested}
        </InspectorPanel>
      )}
    </aside>
  );
}
