import { Pending, Stack, Status, Text } from '@omniviewdev/kit';

/** A waiting word: nothing for the first 250 ms, so a read that is quick never flashes it, then a 150 ms fade in. */
export const Word = () => (
  <Stack gap={8}>
    <Text variant="heading">Connections</Text>
    <Pending>Reading connections…</Pending>
  </Stack>
);

/** A status that waits: the same delay and fade, drawn by the stylesheet with no state of its own. */
export const WithStatus = () => (
  <Pending>
    <Status role="progress">Loading</Status>
  </Pending>
);
