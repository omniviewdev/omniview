import { Button, Stack, Text, TextInput } from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore } from 'react';
import type {
  ConnectionSettingsResultV1,
  ConnectionSettingsV1,
  CustomPageContextV1,
  CustomPageV1,
} from '@omniviewdev/runtime/ui/pages/v1';

// The connections fixture's page of connection settings (LH5, `writeConnectionsPlugin(…, { connectionSettings: true })`, build.mjs): a custom page, read in no connection, that reads and writes the plugin's one setting for the connection `north` through
// `context.settings.connection`, and subscribes to it. What it says of an answer is one line, `Last answer`, and what its subscriber heard is another, `Heard`: the check reads both. The setting is `note` (`../connections-process`), which refuses the note `refused`.

/** The setting this page is about, as the plugin declares it. */
const NOTE = 'note';

/** What the page says of an answer: the note as the host stores it for the connection beside the one every connection inherits, or why not. */
function said(result: ConnectionSettingsResultV1): string {
  if (!result.ok) {
    return result.reason === 'invalid'
      ? `refused: ${JSON.stringify(result.fields)}`
      : `refused: ${result.reason}`;
  }

  const note = result.settings.find((setting) => setting.id === NOTE);
  return `note inherited=[${String(note?.inherited)}] own=[${note?.value === undefined ? 'none' : String(note.value)}] running=${String(result.running)} inSync=${String(result.inSync)} withheld=${String(result.withheld)}`;
}

function Body({ context }: { readonly context: CustomPageContextV1 }) {
  const accessor = context.settings?.connection;
  const { connections } = context;
  const listed = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const north = listed.connections.find((connection) => connection.name === 'north')?.key;
  const [typed, setTyped] = useState('');
  const [answer, setAnswer] = useState('');
  const [heard, setHeard] = useState('heard nothing');
  useEffect(() => {
    if (accessor === undefined || north === undefined) {
      return undefined;
    }

    let count = 0;
    return accessor.subscribe(() => {
      count += 1;
      const nth = count;
      void accessor.read(north).then((result) => {
        setHeard(`heard ${String(nth)}: ${said(result)}`);
      });
    });
  }, [accessor, north]);
  const ask = (
    key: string | undefined,
    call: (own: ConnectionSettingsV1, key: string) => Promise<ConnectionSettingsResultV1>,
  ) => {
    if (accessor !== undefined && key !== undefined) {
      void call(accessor, key).then((result) => {
        setAnswer(said(result));
      });
    }
  };

  return (
    <section aria-label="Connection settings">
      <h1>Connection settings</h1>
      <Text>
        {accessor === undefined ? 'This host has no connection settings.' : 'The note of north.'}
      </Text>
      <Stack direction="row" gap={8} align="center">
        <TextInput label="Note" width="normal" value={typed} onValueChange={setTyped} />
        <Button
          onClick={() => {
            ask(north, async (own, key) => own.read(key));
          }}
        >
          Read north
        </Button>
        <Button
          onClick={() => {
            ask(north, async (own, key) => own.write(key, { set: { [NOTE]: typed } }));
          }}
        >
          Write north
        </Button>
        <Button
          onClick={() => {
            ask(north, async (own, key) => own.write(key, { clear: [NOTE] }));
          }}
        >
          Clear north
        </Button>
        <Button
          onClick={() => {
            ask(north, async (own, key) => own.write(key, { clearAll: true }));
          }}
        >
          Clear all of north
        </Button>
        <Button
          onClick={() => {
            void accessor?.resetAll().then((result) => {
              setAnswer(result.ok ? 'reset' : `refused: ${result.reason}`);
            });
          }}
        >
          Reset all
        </Button>
        <Button
          onClick={() => {
            ask('nowhere', async (own, key) => own.read(key));
          }}
        >
          Read a connection nobody lists
        </Button>
      </Stack>
      <p aria-label="Last answer">{answer}</p>
      <p aria-label="Heard">{heard}</p>
    </section>
  );
}

export const connectionSettingsPage = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Connection settings',
  icon: 'settings',
  Body,
} satisfies CustomPageV1;
