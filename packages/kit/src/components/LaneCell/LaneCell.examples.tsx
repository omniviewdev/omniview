import { Stack, Text } from '@omniviewdev/kit';
import { useState } from 'react';
import { LaneCell, SpanCell } from '@omniviewdev/kit/cells';

const DOMAIN: readonly [number, number] = [0, 100];

/** Work, a wait and a mark; words inside a span only where they fit whole. */
export const Lane = () => (
  <Stack direction="column" gap={4} align="start">
    <LaneCell
      label="parse"
      domain={DOMAIN}
      width={320}
      spans={[
        { from: 4, to: 14, label: 'Waiting for a worker', shape: 'hatch', tone: 'warning' },
        { from: 14, to: 58, label: 'Build', text: 'Build', tone: 'success' },
        {
          from: 60,
          to: 63,
          label: 'Check, too short for its words',
          text: 'Check',
          tone: 'success',
        },
        { from: 70, to: 100, label: 'Publish', text: 'Publish', tone: 'error', open: true },
      ]}
      marks={[{ at: 66, label: 'Release' }]}
    />
  </Stack>
);

const MANY = Array.from({ length: 4_000 }, (_, index) => ({
  from: index / 40,
  to: index / 40 + 0.02,
  label: `Call ${String(index)}`,
  tone: index % 511 === 0 ? ('error' as const) : ('success' as const),
}));

/** More spans than pixels: drawn by pixel, the worst state of each. */
export const Dense = () => <LaneCell label="calls" domain={DOMAIN} width={320} spans={MANY} />;

/** Where one step stands in its run, with its figure. */
export const Part = () => (
  <SpanCell
    label="parse"
    domain={DOMAIN}
    width={96}
    span={{ from: 20, to: 55, label: 'Build', tone: 'success' }}
    value="35 s"
  />
);

const DAYS = [
  { from: 0, to: 22, label: 'Commit a1f3 live', text: 'a1f3', tone: 'success' as const },
  { from: 22, to: 78, label: 'Commit 9c2e live', text: '9c2e', tone: 'success' as const },
  {
    from: 78,
    to: 100,
    label: 'Commit 4b07 live',
    text: '4b07',
    tone: 'success' as const,
    open: true,
  },
];

/** A release that failed while another commit was live is a mark on its bar. With an `id` and `onSelectMark` it is taken by a click, or by Enter on the axis. */
export const Release = () => {
  const [taken, setTaken] = useState('Nothing taken');
  return (
    <Stack direction="column" gap={4} align="start">
      <LaneCell
        label="checkout"
        domain={DOMAIN}
        width={420}
        spans={DAYS}
        marks={[{ at: 40, id: 'd1', label: 'Release of 77d0 failed', tone: 'error' }]}
        onSelect={(span) => {
          setTaken(span.label);
        }}
        onSelectMark={(mark) => {
          setTaken(mark.label);
        }}
      />
      <Text variant="caption" tone="muted">
        {taken}
      </Text>
    </Stack>
  );
};
