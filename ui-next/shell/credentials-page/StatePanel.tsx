import { EmptyState, PageHeader, type PageHeaderCommands } from '@omniviewdev/kit';
import type { Panel } from './core/body';
import { ENTRY, PAGE, RESET } from './core/words';
import styles from './CredentialsPage.module.css';
import { glyphOf } from './look';
import type { CredentialsStore } from './store';

// What the main area says when there is no list to draw: ONE centred panel (a glyph, a title, one short line and the action that leads out of it, if there is one) under the page's header. The header keeps its Refresh, and, where the store can be used, the page's other commands too: the panel of a
// store with nothing in it is where the first credential is made, so it offers New credential, and the header does as it does with a list. It takes the place of the list.

type PanelProps = {
  readonly panel: Panel;
  readonly store: Pick<CredentialsStore, 'refresh' | 'cancel'>;
  readonly reading: boolean;
  /** The person asked to reset the store: the page opens its dialog. */
  readonly onReset: () => void;
  /** Opens a new credential, for the panel that offers it; absent where one cannot be made now (the header says why). */
  readonly onNew: (() => void) | undefined;
  /** The page's commands, for a panel that keeps them; absent for the rest. */
  readonly commands: Pick<PageHeaderCommands, 'primary' | 'secondary'> | undefined;
};

export function StatePanel({ panel, store, reading, onReset, onNew, commands }: PanelProps) {
  const retry = (): void => {
    void store.refresh();
  };

  const action =
    panel.action === 'new'
      ? onNew === undefined
        ? undefined
        : { label: ENTRY.create.title, icon: 'plus' as const, onSelect: onNew }
      : panel.action === 'stop'
        ? { label: PAGE.stop, onSelect: store.cancel }
        : panel.action === 'reset'
          ? { label: panel.id === 'resetFailed' ? RESET.again : RESET.action, onSelect: onReset }
          : panel.action === 'retry'
            ? { label: PAGE.retry, onSelect: retry }
            : undefined;
  return (
    <>
      <PageHeader
        title={PAGE.title}
        tile={{ icon: 'key-round', tone: 'orange' }}
        commands={{
          ...commands,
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
        <EmptyState
          icon={glyphOf(panel)}
          title={panel.title}
          hint={panel.line}
          action={action}
          data-cu-part="state"
          data-cu-state={panel.id}
          data-cu-tone={panel.tone}
        />
      </div>
    </>
  );
}
