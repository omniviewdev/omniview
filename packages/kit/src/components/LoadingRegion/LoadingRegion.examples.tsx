import { LoadingRegion, Stack, Text } from '@omniviewdev/kit';

/** The first load of a region with no table: static bars where the content will be, after 250 ms. The heading around it is already there. */
export const Loading = () => (
  <Stack gap={8}>
    <Text variant="heading">Containers</Text>
    <LoadingRegion label="Containers" />
  </Stack>
);

/** As many lines as the content has, when the shape matters. */
export const ThreeLines = () => (
  <Stack gap={8}>
    <Text variant="heading">Ports</Text>
    <LoadingRegion label="Ports" lines={3} />
  </Stack>
);
