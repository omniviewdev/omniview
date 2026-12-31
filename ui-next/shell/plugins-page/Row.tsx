import { Line, Toggle } from '@omniviewdev/kit';
import { memo } from 'react';
import { waitsSentence, waitsUnavailableSentence } from '../../plugins/loader/failure';
import {
  hasNewerPublication,
  registryInstallation,
  type CatalogPlugin,
  type RegistryRef,
} from './core/catalog';
import type { PluginsModel } from './core/model';
import { useRow, useWaitedOn } from './hooks';
import styles from './Row.module.css';
import { StateChip } from './StateChip';
import { Tile } from './Tile';

// Selection and enablement are separate controls. A lifecycle event updates only the affected row.

type RowProps = {
  readonly model: PluginsModel;
  readonly id: string;
  /** Whether this is the plugin whose detail is shown. */
  readonly selected: boolean;
  /** What `registry` lists under this ID. It is this plugin's listing only while the installed copy came from there. */
  readonly catalog?: CatalogPlugin | undefined;
  readonly registry?: RegistryRef | undefined;
  readonly releaseBusy?: boolean | undefined;
};

export const Row = memo(function Row({
  model,
  id,
  selected,
  catalog,
  registry,
  releaseBusy,
}: RowProps) {
  const row = useRow(model, id);
  const waitsFor = row?.state.waitsFor;
  // A plugin that waits names the other by its name, which is in that one's row and not in this state.
  const owner = useWaitedOn(model, waitsFor);
  if (row === undefined) {
    return null;
  }

  const { plugin, state, tile, op } = row;
  const isFailed = state.kind === 'failed' || state.faulted;
  const isBusy = op !== null || state.busy || releaseBusy === true;
  const toggle = plugin.enabled ? row.actions.disable : row.actions.enable;
  // A manifest may leave either out; what is there is said, joined by the separator the line uses.
  const summary = [plugin.publisher, plugin.description].filter((part) => part !== '').join(' · ');
  const sentence =
    waitsFor === undefined
      ? state.sentence
      : owner === undefined
        ? waitsUnavailableSentence(waitsFor)
        : waitsSentence(owner.plugin.name, state.needsOmniview, state.ownerLacks);

  return (
    <div className={styles.frame} data-pl-row-frame="" data-ov-chosen={selected ? '' : undefined}>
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
          {/* The lines are blocks to the eye and run together to a name made of text alone, so a space stands between them (a flex container draws none). */}{' '}
          <Line gap={6} data-pl-part="row-line2">
            {state.word === '' ? (
              hasNewerPublication(registryInstallation(row, registry), catalog) ? (
                <span data-pl-part="row-update">Newer release published</span>
              ) : null
            ) : (
              <span data-pl-part="row-chip">
                <StateChip state={state} />
              </span>
            )}{' '}
            <span
              className={styles.clip}
              data-ov-clip=""
              data-pl-part={isFailed ? 'row-sentence' : undefined}
              title={isFailed ? sentence : undefined}
            >
              {isFailed ? sentence : summary}
            </span>
          </Line>
        </span>
      </button>
      <Toggle
        label={`Enable ${plugin.name}`}
        checked={plugin.enabled}
        disabledReason={
          releaseBusy === true
            ? 'Wait for the current plugin activity to finish.'
            : toggle.available
              ? undefined
              : toggle.reason
        }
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
