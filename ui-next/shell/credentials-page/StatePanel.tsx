import { EmptyState, PageHeader } from '@omniviewdev/kit';
import { useEffect, useRef } from 'react';
import type { Panel } from './core/body';
import { PAGE, RESET } from './core/words';
import styles from './CredentialsPage.module.css';
import { glyphOf } from './look';
import type { CredentialsStore } from './store';

// What the main area says when there is no list to draw: ONE centred panel (a glyph, a title, one short line and the action that leads out of it, if there is one) under the page's header, which keeps its Refresh. It takes the place of the list. It is also how a change of a binding ended, until the person is done with it.

type PanelProps = { readonly panel: Panel; readonly store: Pick<CredentialsStore, 'refresh' | 'cancel' | 'dismissChange'>; readonly reading: boolean; /** A sheet or a dialog is open over the page: the rest of the page is inert, so the outcome is focused once it has gone. */ readonly covered: boolean; /** The person asked to reset the store: the page opens its dialog. */ readonly onReset: () => void };

export function StatePanel({ panel, store, reading, onReset, covered }: PanelProps) {
  // How a change ended takes the list and the detail away, and with them the control the sheet was opened from, which the sheet gave the focus back to: the outcome, named by its title, is where the focus goes once the sheet has gone.
  const stage = useRef<HTMLDivElement>(null);
  const outcome = panel.id === 'changed';
  useEffect(() => {
    if (outcome && !covered) {
      stage.current?.focus();
    }
  }, [outcome, covered]);
  const action =
    panel.action === undefined
      ? undefined
      : panel.action === 'stop'
        ? { label: PAGE.stop, onSelect: store.cancel }
        : panel.action === 'done'
          ? { label: PAGE.done, onSelect: store.dismissChange }
          : panel.action === 'reset'
            ? { label: panel.id === 'resetFailed' ? RESET.again : RESET.action, onSelect: onReset }
            : {
              label: PAGE.retry,
              onSelect: () => {
                void store.refresh();
              },
            };
  return (
    <>
      <PageHeader
        title={PAGE.title}
        tile={{ icon: 'key-round', tone: 'orange' }}
        commands={{
          utility: {
            id: 'refresh',
            label: `Refresh ${PAGE.title}`,
            icon: 'refresh',
            disabledReason: reading ? 'Refreshing' : undefined,
            onSelect: () => {
              void store.refresh();
            },
          },
        }}
      />
      <div className={styles.stage} ref={stage} tabIndex={outcome ? -1 : undefined} role={outcome ? 'region' : undefined} aria-label={outcome ? panel.title : undefined}>
        <EmptyState icon={glyphOf(panel)} title={panel.title} hint={panel.line} action={action} data-cu-part="state" data-cu-state={panel.id} data-cu-tone={panel.tone} />
      </div>
    </>
  );
}
