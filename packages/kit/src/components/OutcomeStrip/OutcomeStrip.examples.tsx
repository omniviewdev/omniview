import { Stack, Text } from '@omniviewdev/kit';
import { useState } from 'react';
import { OutcomeStrip, type OutcomeItem } from '@omniviewdev/kit/cells';

const run = (
  index: number,
  tone: OutcomeItem['tone'],
  value?: number,
  ring?: true,
): OutcomeItem => ({
  tone,
  value,
  ring,
  label: `Run ${String(index)}: ${tone === 'success' ? 'passed' : tone === 'error' ? 'failed' : 'waiting'}${value === undefined ? ', time not recorded' : `, ${String(value)} s`}`,
});

const ITEMS = Array.from({ length: 16 }, (_, index) =>
  run(
    index + 1,
    index % 7 === 6 ? 'error' : 'success',
    20 + ((index * 13) % 40),
    index === 9 ? true : undefined,
  ),
);

/** Heights by value, the newest at the end, places before the first sample kept, one ring. */
export const Recent = () => <OutcomeStrip label="Recent runs" slots={24} items={ITEMS} max={60} />;

/** A zero is a line on the baseline, a figure not recorded is a hollow bar, a place with no sample is a dot. */
export const ZeroUnknownAndNone = () => (
  <Stack direction="column" gap={4}>
    <OutcomeStrip
      label="Zero, unknown, none"
      slots={5}
      items={[run(1, 'success', 30), run(2, 'success', 0), run(3, 'warning'), run(4, 'error', 60)]}
      max={60}
    />
    <Text variant="caption" tone="muted">
      None, 30 s, 0 s, not recorded, 60 s
    </Text>
  </Stack>
);

/** With `onSelect` a sample is taken by a click, or by Tab to the strip, the arrows and Enter. */
export const Taken = () => {
  const [taken, setTaken] = useState('Nothing taken');
  return (
    <Stack direction="column" gap={4} align="start">
      <OutcomeStrip
        label="Runs to take"
        slots={24}
        items={ITEMS}
        max={60}
        onSelect={(item) => {
          setTaken(item.label);
        }}
      />
      <Text variant="caption" tone="muted">
        {taken}
      </Text>
    </Stack>
  );
};
