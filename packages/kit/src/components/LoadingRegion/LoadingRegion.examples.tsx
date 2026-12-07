import { Button, LoadingRegion, Stack, Text } from '@omniviewdev/kit';
import { useState } from 'react';

/** The first load: static bars where the content will be, after 250 ms. The heading around it is already there. */
export const Loading = () => (
  <Stack gap={8}>
    <Text variant="heading">Containers</Text>
    <LoadingRegion label="Containers" state="loading" />
  </Stack>
);

/** A later load: the content of the earlier read stays and the region is marked busy. Nothing moves. */
export const Refreshing = () => (
  <Stack gap={8}>
    <Text variant="heading">Containers</Text>
    <LoadingRegion label="Containers" state="refreshing">
      <Text>api 2/2 ready</Text>
      <Text>worker 1/1 ready</Text>
    </LoadingRegion>
  </Stack>
);

/** A ready region is its content. */
export const Ready = () => (
  <Stack gap={8}>
    <Text variant="heading">Containers</Text>
    <LoadingRegion label="Containers" state="ready">
      <Text>api 2/2 ready</Text>
      <Text>worker 1/1 ready</Text>
    </LoadingRegion>
  </Stack>
);

/** Walk one region through its states: first load, ready, then a refresh that keeps the content. */
export function Walkthrough() {
  const [state, setState] = useState<'loading' | 'ready' | 'refreshing'>('loading');
  return (
    <Stack gap={8}>
      <Text variant="heading">Containers</Text>
      <LoadingRegion label="Containers" state={state} lines={3}>
        <Text>api 2/2 ready</Text>
      </LoadingRegion>
      <Text variant="caption">{`State: ${state}`}</Text>
      <Button
        onClick={() => {
          setState(state === 'loading' ? 'ready' : state === 'ready' ? 'refreshing' : 'loading');
        }}
      >
        Next state
      </Button>
    </Stack>
  );
}
