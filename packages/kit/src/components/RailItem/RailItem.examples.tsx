import { RailItem, RovingGroup } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './RailItem.examples.module.css';

/** A rail of three tools in one tab stop: the arrows move the focus, and choosing one fills it with the accent and keeps it so when the focus goes elsewhere. The pointer over another one fills it with the neutral fill. */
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
      <RailItem icon="status-error" label="Servers, did not load" problem="The interface could not be read." />
    </RovingGroup>
  </div>
);

/** How many things behind an item need a person to act: a number in the corner of its mark (up to 9, then 9+), which the item's name and tip say in words. Work under way is never counted. */
export const WithCount = () => (
  <div className={styles.rail}>
    <RovingGroup label="Pages" kind="column">
      <RailItem icon="key-round" label="Credentials" badge={{ count: 3, label: '3 need your action' }} />
      <RailItem icon="key-round" label="Credentials" badge={{ count: 12, label: '12 need your action' }} current />
    </RovingGroup>
  </div>
);
