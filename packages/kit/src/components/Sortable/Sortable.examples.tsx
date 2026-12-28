import { Button, RailItem, RovingGroup, useSortable } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './Sortable.examples.module.css';

/** The list after `id` was dropped before `before` (none: last). The kit moves nothing: the caller's order is its own. */
function moved(order: readonly string[], id: string, before: string | undefined): string[] {
  const rest = order.filter((one) => one !== id);
  const at = before === undefined ? rest.length : rest.indexOf(before);
  return [
    ...rest.slice(0, at < 0 ? rest.length : at),
    id,
    ...rest.slice(at < 0 ? rest.length : at),
  ];
}

const TOOLS = {
  layers: 'Layers',
  box: 'Boxes',
  server: 'Servers',
  globe: 'Globe',
  network: 'Network',
} as const;

/** A column of tools: press one and drag it along the column, and a line shows where a release drops it; Alt with Up or Down moves the one that has the focus. Escape puts it back. */
export const Column = () => {
  const [order, setOrder] = useState<ReadonlyArray<keyof typeof TOOLS>>([
    'layers',
    'box',
    'server',
    'globe',
    'network',
  ]);
  const ref = useSortable({
    axis: 'block',
    onMove: (id, before) => {
      setOrder((was) => moved(was, id, before) as Array<keyof typeof TOOLS>);
    },
  });
  return (
    <div ref={ref} className={styles.column}>
      <RovingGroup label="Tools" kind="column">
        {order.map((icon) => (
          <RailItem key={icon} icon={icon} label={TOOLS[icon]} data-ov-sortable-item={icon} />
        ))}
      </RovingGroup>
    </div>
  );
};

/** A row of buttons of another part: any element with `sortableItem(id)` is an item, along the other axis. Left and Right move it, with Alt. */
export const Row = () => {
  const [order, setOrder] = useState<readonly string[]>([
    'Overview',
    'Details',
    'History',
    'Events',
  ]);
  const ref = useSortable({
    axis: 'inline',
    onMove: (id, before) => {
      setOrder((was) => moved(was, id, before));
    },
  });
  return (
    <div ref={ref} className={styles.row}>
      <RovingGroup label="Views" gap={4}>
        {order.map((name) => (
          <Button key={name} variant="ghost" size="compact" data-ov-sortable-item={name}>
            {name}
          </Button>
        ))}
      </RovingGroup>
    </div>
  );
};
