import { EmptyState, PageHeader } from '@omniviewdev/kit';
import type { Panel } from './core/body';
import { PAGE, RESET } from './core/words';
import styles from './CredentialsPage.module.css';
import { glyphOf } from './look';
import type { CredentialsStore } from './store';

// What the main area says when there is no list to draw: ONE centred panel (a glyph, a title, one short line and the action that leads out of it, if there is one) under the page's header, which keeps its Refresh. It takes the place of the list.

type PanelProps = { readonly panel: Panel; readonly store: Pick<CredentialsStore, 'refresh' | 'cancel'>; readonly reading: boolean; /** The person asked to reset the store: the page opens its dialog. */ readonly onReset: () => void };

export function StatePanel({ panel, store, reading, onReset }: PanelProps) {
  const action =
    panel.action === undefined
      ? undefined
      : panel.action === 'stop'
        ? { label: PAGE.stop, onSelect: store.cancel }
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
      <div className={styles.stage}>
        <EmptyState icon={glyphOf(panel)} title={panel.title} hint={panel.line} action={action} data-cu-part="state" data-cu-state={panel.id} data-cu-tone={panel.tone} />
      </div>
    </>
  );
}
