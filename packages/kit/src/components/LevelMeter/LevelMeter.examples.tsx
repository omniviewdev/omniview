import { LevelMeter, Stack, Text } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './LevelMeter.examples.module.css';

type RowProps = { readonly name: string; readonly children: ReactNode };

const Row = ({ name, children }: RowProps) => (
  <div className={styles.row}>
    <Text variant="body">{name}</Text>
    {children}
  </div>
);

/** A level on a short scale: the first pips are filled, and the words after them say the level, so that it is never the colour alone. */
export const Default = () => (
  <LevelMeter label="Password strength" level={2} max={4} caption="Fair" />
);

/** The filled pips take a state for what the level means: the words still say the level, and the label says what is measured. */
export const Tones = () => (
  <Stack gap={4}>
    <LevelMeter label="Password strength" level={1} max={4} caption="Weak" tone="error" />
    <LevelMeter label="Password strength" level={2} max={4} caption="Fair" tone="warning" />
    <LevelMeter label="Password strength" level={4} max={4} caption="Strong" tone="success" />
  </Stack>
);

/** Each check group reports how many of its four checks ran. The hue identifies the group, not its result. */
export const Series = () => (
  <div className={styles.frame}>
    <Row name="Build">
      <LevelMeter label="Build checks" level={3} max={4} caption="3 run" tone="blue" />
    </Row>
    <Row name="Tests">
      <LevelMeter label="Test checks" level={2} max={4} caption="2 run" tone="green" />
    </Row>
    <Row name="Review">
      <LevelMeter label="Review checks" level={1} max={4} caption="1 run" tone="amber" />
    </Row>
    <Row name="Release">
      <LevelMeter label="Release checks" level={4} max={4} caption="4 run" tone="red" />
    </Row>
    <Row name="Backup">
      <LevelMeter label="Backup checks" level={3} max={4} caption="3 run" tone="purple" />
    </Row>
    <Row name="Restore">
      <LevelMeter label="Restore checks" level={2} max={4} caption="2 run" tone="cyan" />
    </Row>
    <Row name="Recovery">
      <LevelMeter label="Recovery checks" level={1} max={4} caption="1 run" tone="gray" />
    </Row>
  </div>
);

/** The scale is as long as the thing needs, up to ten steps: three profiles here, five effort levels there. */
export const Scales = () => (
  <Stack gap={4}>
    <LevelMeter label="Profile" level={2} max={3} caption="Standard" tone="warning" />
    <LevelMeter label="Effort" level={3} max={5} caption="Medium" />
  </Stack>
);

/** An empty level and a full one: nothing filled is still a meter, and says its word. */
export const Ends = () => (
  <Stack gap={4}>
    <LevelMeter label="Coverage" level={0} max={3} caption="None" tone="error" />
    <LevelMeter label="Coverage" level={3} max={3} caption="Full" tone="success" />
  </Stack>
);

/** In a column of rows, each meter after the name it belongs to: the pips of the rows start at one place. */
export const InRows = () => (
  <div className={styles.frame}>
    <Row name="api">
      <LevelMeter label="api profile" level={3} max={3} caption="Restricted" tone="success" />
    </Row>
    <Row name="worker">
      <LevelMeter label="worker profile" level={2} max={3} caption="Baseline" tone="warning" />
    </Row>
    <Row name="debugger">
      <LevelMeter label="debugger profile" level={1} max={3} caption="Privileged" tone="error" />
    </Row>
  </div>
);
