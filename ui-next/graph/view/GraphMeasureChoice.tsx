import { IconButton, menuTrigger, tip, useMenu, type MenuRadioOption } from '@omniviewdev/kit';
import { useMemo } from 'react';
import { MEASURES } from '../words';
import type { GraphSignalChoice } from './GraphSignalObserver';

/** The observer's selection: no discovery (an empty list), automatic discovery, or the metric IDs asked for. The menu chooses none or one. */
export type GraphMeasures = 'catalog' | readonly string[];

type Props = {
  readonly measures: GraphMeasures;
  readonly choices: readonly GraphSignalChoice[];
  readonly onChange: (measures: GraphMeasures) => void;
};

// A metric can itself be named "off" or "catalog". Only menu IDs carry this prefix.
const METRIC = 'metric:';

/** Only the observer discovers choices. Opening this menu while off never reads a catalog. */
export function GraphMeasureChoice({ measures, choices, onChange }: Props) {
  const id = measures === 'catalog' || measures.length === 0 ? undefined : measures[0];
  const value = measures === 'catalog' ? 'catalog' : id === undefined ? 'off' : `${METRIC}${id}`;
  const current = id === undefined ? undefined : choices.find((choice) => choice.id === id);
  const selection =
    id === undefined
      ? value === 'off'
        ? MEASURES.off
        : MEASURES.catalog
      : (current?.name ?? MEASURES.missing(id));

  // A pan can change what is offered while the menu is open. Retire that snapshot, not the user's selection.
  const revision = useMemo(() => ({ value, choices }), [value, choices]);
  const menu = useMenu(() => {
    const options: MenuRadioOption[] = [
      { id: 'off', label: MEASURES.off },
      {
        id: 'catalog',
        label: MEASURES.catalog,
        metadata: value === 'catalog' && choices.length === 0 ? MEASURES.empty : MEASURES.automatic,
      },
    ];
    if (id !== undefined && current === undefined) {
      options.push({ id: value, label: id, metadata: MEASURES.notListed, disabled: true });
    }

    for (const choice of choices) {
      options.push({
        id: `${METRIC}${choice.id}`,
        label: choice.name,
        metadata: choice.id === choice.name ? undefined : choice.id,
      });
    }

    return [
      {
        kind: 'radio',
        id: 'measures',
        label: MEASURES.title,
        value,
        options,
        onChange: (next) => {
          if (next !== value) {
            onChange(
              next === 'off' ? [] : next === 'catalog' ? 'catalog' : [next.slice(METRIC.length)],
            );
          }
        },
      },
    ];
  }, revision);

  return (
    <IconButton
      icon="activity"
      label={MEASURES.label(selection)}
      variant={value === 'off' ? 'ghost' : 'secondary'}
      data-ov-menu-label={MEASURES.title}
      {...tip(MEASURES.title)}
      {...menuTrigger(menu)}
    />
  );
}
