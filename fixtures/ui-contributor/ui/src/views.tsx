import { Stack, Text } from '@omniviewdev/kit';
import type { ViewProps } from '@omniviewdev/runtime/ui/extensions/v1';
import { useConnections } from '@omniviewdev/runtime/ui/v2';

import type plugin from './extension.js';

type Offers = typeof plugin.offers;

function Facts({ input }: ViewProps<Offers['facts']>) {
  const { connections } = useConnections({});
  return (
    <Stack gap={8}>
      <Text as="h2" variant="heading">
        {input.kind} {input.name}
      </Text>
      <Text as="p">{String(connections.data?.length ?? 0)} connections of this plugin</Text>
    </Stack>
  );
}

export { Facts as facts };
