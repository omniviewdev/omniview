import { Stack } from '@omniviewdev/kit';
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
        { from: 60, to: 63, label: 'Check, too short for its words', text: 'Check', tone: 'success' },
        { from: 70, to: 100, label: 'Publish', text: 'Publish', tone: 'error', open: true },
      ]}
      marks={[{ at: 66, label: 'Release' }]}
    />
  </Stack>
);

const MANY = Array.from({ length: 4_000 }, (_, index) => ({ from: index / 40, to: index / 40 + 0.02, label: `Call ${String(index)}`, tone: index % 511 === 0 ? ('error' as const) : ('success' as const) }));

/** More spans than pixels: drawn by pixel, the worst state of each. */
export const Dense = () => <LaneCell label="calls" domain={DOMAIN} width={320} spans={MANY} />;

/** Where one step stands in its run, with its figure. */
export const Part = () => <SpanCell label="parse" domain={DOMAIN} width={96} span={{ from: 20, to: 55, label: 'Build', tone: 'success' }} value="35 s" />;
