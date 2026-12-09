import { Count, Stack, Text } from '@omniviewdev/kit';

/** A count follows the words it counts, in one small box on the middle of their line. */
export const AfterWords = () => (
  <Stack direction="row" gap={4} align="center">
    <Text>Containers</Text>
    <Count value={3} />
  </Stack>
);

/** The figures: zero is a count, thousands are grouped, a number that is a floor has its plus. One figure is a square, and more are as wide as they need. */
export const Figures = () => (
  <Stack direction="row" gap={8} align="center">
    <Count value={0} />
    <Count value={3} />
    <Count value={12} />
    <Count value={80} />
    <Count value={1204} />
    <Count value={250} atLeast />
  </Stack>
);
