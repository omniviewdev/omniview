import { Button, PageHeader, Stack, Text } from '@omniviewdev/kit';
import { callAction, runAction } from '@omniviewdev/runtime/ui/v2';
import { useState } from 'react';
import type { CustomPageContextV1, CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';

const pluginID = 'fixture-f-conn';
const input = { kind: 'map', value: {} } as const;
const route = { connection: '' } as const;

/** What a page of the plugin asks with no connection: its own actions run, and one of a connection does not, whatever the page says it is. */
const ASKED: ReadonlyArray<{ readonly label: string; readonly run: () => Promise<unknown> }> = [
  {
    label: 'Read',
    run: async () => callAction({ pluginID, request: { route, action: 'fixture.about', input } }),
  },
  {
    label: 'Touch',
    run: async () => runAction({ pluginID, request: { route, action: 'fixture.touch', input } }),
  },
  {
    label: 'Touch quietly',
    run: async () => callAction({ pluginID, request: { route, action: 'fixture.touch', input } }),
  },
  {
    label: 'Forget',
    run: async () => runAction({ pluginID, request: { route, action: 'fixture.forget', input } }),
  },
  {
    label: 'Count items',
    run: async () =>
      runAction({ pluginID, request: { route, action: 'fixture.items.count', input } }),
  },
  {
    label: 'Count items of a type',
    run: async () =>
      runAction({
        pluginID,
        request: {
          route,
          action: 'fixture.items.count',
          input,
          typeTarget: {
            provider: pluginID,
            authority: pluginID,
            type: 'fixture::v1::Item',
            scope: [],
          },
        },
      }),
  },
];

function PluginActions({ context }: { readonly context: CustomPageContextV1 }) {
  const [answer, setAnswer] = useState('Nothing asked');
  const ask = async (label: string, run: () => Promise<unknown>) => {
    setAnswer(`${label}: asked`);
    const said = await run().then(
      (value) => JSON.stringify(value),
      (error: unknown) => `refused ${String(error)}`,
    );
    setAnswer(`${label}: ${said}`);
  };

  return (
    <Stack gap={12}>
      <PageHeader title="Without a connection" tile={{ icon: 'package', tone: 'blue' }} />
      <Text as="p" tone="muted">{`Connection: ${context.route.connection ?? 'none'}`}</Text>
      {ASKED.map(({ label, run }) => (
        <Button
          key={label}
          onClick={() => {
            void ask(label, run);
          }}
        >
          {label}
        </Button>
      ))}
      <Text as="p">{answer}</Text>
    </Stack>
  );
}

/** A page of the plugin that asks for actions with no connection. */
export const pluginActionsPage = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Without a connection',
  icon: 'package',
  Body: PluginActions,
} satisfies CustomPageV1;

/** The same Body on a page of a connection, which declares no such thing: the window refuses each of its calls that says the empty connection. */
export const undeclaredActionsPage = {
  ...pluginActionsPage,
  scope: 'connection',
  title: 'In a connection',
} satisfies CustomPageV1;
