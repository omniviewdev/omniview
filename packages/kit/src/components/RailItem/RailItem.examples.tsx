import { RailItem, RovingGroup, menuTrigger, useMenu } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './RailItem.examples.module.css';

/** A rail of three tools in one tab stop: the arrows move focus, and an accent bar marks the chosen tool even when focus moves elsewhere. */
export const Rail = () => {
  const [current, setCurrent] = useState('layers');
  return (
    <div className={styles.rail}>
      <RovingGroup label="Tools" kind="column">
        {(
          [
            ['layers', 'Layers'],
            ['box', 'Boxes'],
            ['server', 'Servers'],
          ] as const
        ).map(([icon, label]) => (
          <RailItem
            key={icon}
            icon={icon}
            label={label}
            current={current === icon}
            onClick={() => {
              setCurrent(icon);
            }}
          />
        ))}
      </RovingGroup>
    </div>
  );
};

/** An item that says what is wrong with what it stands for: its tip names it and says so, and a screen reader reads both. */
export const WithProblem = () => (
  <div className={styles.rail}>
    <RovingGroup label="Tools" kind="column">
      <RailItem
        icon="status-error"
        label="Servers, did not load"
        problem="The interface could not be read."
      />
    </RovingGroup>
  </div>
);

/** How many things behind an item need a person to act: a number in the corner of its mark (up to 9, then 9+), which the item's name and tip say in words. Work under way is never counted. */
export const WithCount = () => (
  <div className={styles.rail}>
    <RovingGroup label="Pages" kind="column">
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 3, label: '3 need your action' }}
      />
      <RailItem
        icon="key-round"
        label="Credentials"
        badge={{ count: 12, label: '12 need your action' }}
        current
      />
    </RovingGroup>
  </div>
);

/**
 * A collapsed navigation: one item per top-level place, drawn with the place's own visual. A group opens a flyout beside it when the pointer rests on it, or with a click, Enter, Space or the right arrow,
 * listing its places with their counts and the current one checked; a place navigates on a click. The item that holds the current place carries the accent bar.
 */
export const CollapsedNavigation = () => {
  const [current, setCurrent] = useState('items');
  const groups = useMenu((key) =>
    key !== 'workloads'
      ? null
      : [
          {
            kind: 'radio',
            id: 'places',
            value: current,
            options: [
              { id: 'items', label: 'Items', visual: { fallback: 'box' }, count: 42 },
              { id: 'records', label: 'Records', visual: { fallback: 'server' }, count: 8 },
            ],
            onChange: setCurrent,
          },
        ],
  );
  return (
    <div className={styles.rail}>
      <RovingGroup label="Navigation" kind="column" data-ov-tip-side="right">
        <RailItem
          icon="house"
          visual={{ fallback: 'house' }}
          label="Overview"
          current={current === 'overview'}
          onClick={() => {
            setCurrent('overview');
          }}
        />
        <RailItem
          icon="layers"
          visual={{ fallback: 'layers' }}
          label="Workloads"
          current={current === 'items' || current === 'records'}
          {...menuTrigger(groups, 'workloads', 'flyout')}
        />
      </RovingGroup>
    </div>
  );
};
