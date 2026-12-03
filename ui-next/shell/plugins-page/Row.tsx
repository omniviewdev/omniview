import { Toggle } from '@omniviewdev/kit';
import { memo } from 'react';
import { hasNewerPublication, type CatalogPlugin } from './core/catalog';
import type { PluginsModel } from './core/model';
import { useRow } from './hooks';
import styles from './Row.module.css';
import { StateChip } from './StateChip';
import { Tile } from './Tile';

// Selection and enablement are separate controls. A lifecycle event updates only the affected row.

type RowProps = {
  readonly model: PluginsModel;
  readonly id: string;
  /** Whether this is the plugin whose detail is shown. */
  readonly selected: boolean;
  readonly catalog?: CatalogPlugin | undefined;
  readonly releaseBusy?: boolean | undefined;
};

export const Row = memo(function Row({ model, id, selected, catalog, releaseBusy }: RowProps) {
  const row = useRow(model, id);
  if (row === undefined) {
    return null;
  }

  const { plugin, state, tile, op } = row;
  const isFailed = state.kind === 'failed' || state.faulted;
  const isBusy = op !== null || state.busy || releaseBusy === true;
  const toggle = plugin.enabled ? row.actions.disable : row.actions.enable;
  // A manifest may leave either out; what is there is said, joined by the separator the line uses.
  const summary = [plugin.publisher, plugin.description].filter((part) => part !== '').join(' · ');

  return (
    <div className={styles.frame} data-pl-row-frame="">
      <button
        type="button"
        className={styles.row}
        aria-current={selected ? 'true' : undefined}
        aria-busy={isBusy ? 'true' : undefined}
        data-pl-part="row"
        data-pl-id={id}
        data-pl-selected={selected ? 'true' : 'false'}
        data-pl-state={state.kind}
        onClick={() => {
          model.select(id);
        }}
      >
        <Tile tile={tile} size={24} data-pl-part="row-tile" />
        <span className={styles.text}>
          <span className={styles.first} data-ov-clip="">
            <span className={styles.name} data-pl-part="row-name">
              {plugin.name}
            </span>
            {plugin.version === '' ? null : (
              <>
                {' '}
                <span className={styles.version} data-pl-part="row-version">
                  {plugin.version}
                </span>
              </>
            )}
          </span>
          {/* The lines are blocks to the eye and run together to a name made of text alone, so a space stands between them (a flex container draws none). */}
          {' '}
          <span className={styles.second} data-pl-part="row-line2">
            {state.word === '' ? (hasNewerPublication(row, catalog) ? <span className={styles.chip}>Newer release published</span> : null) : (
              <span className={styles.chip} data-pl-part="row-chip">
                <StateChip state={state} />
              </span>
            )}
            {' '}
            <span className={styles.clip} data-ov-clip="" data-pl-part={isFailed ? 'row-sentence' : undefined}>
              {isFailed ? state.sentence : summary}
            </span>
          </span>
        </span>
      </button>
      <Toggle
        label={`Enable ${plugin.name}`}
        checked={plugin.enabled}
        disabledReason={releaseBusy === true ? 'Wait for the current plugin operation to finish.' : toggle.available ? undefined : toggle.reason}
        onCheckedChange={(enabled) => {
          if (enabled) {
            model.enable(id);
          } else {
            model.disable(id);
          }
        }}
      />
    </div>
  );
});
