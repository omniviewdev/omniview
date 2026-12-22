import { Stack, Text } from '@omniviewdev/kit';

/** Rows whose own padding carries the content edge: the stack bleeds by that padding, so their text stands on the edge of the heading above. */
export const Bleed = () => (
  <Stack pad={16}>
    <Text variant="title">Recent connections</Text>
    <Stack bleed={12}>
      <Stack pad={12}>
        <Text>staging</Text>
      </Stack>
      <Stack pad={12}>
        <Text>production</Text>
      </Stack>
    </Stack>
  </Stack>
);
