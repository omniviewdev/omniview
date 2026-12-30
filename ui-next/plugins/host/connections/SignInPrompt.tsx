import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Stack, Text } from '@omniviewdev/kit';
import { useEffect, useSyncExternalStore } from 'react';
import { signInWords } from './signIn';
import { type SignInsStore } from '../../../shell/connections/contracts';
import { labelOf } from '../../../shell/connections/labels';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import { Question } from '../../../shell/Question';

// The dialog of a sign-in the host runs for a connection (`signIn.ts`): the kit's `ConfirmDialog`, drawn by the host over the window while the host waits for the person, as `aws sso login` waits in a terminal. It names the connection, says that the
// host opened the sign-in page in the browser, and shows the code that the page shows (to compare) or asks for (to type). Its command opens the page again; Cancel ends the sign-in, in every window. It goes when the host says the sign-in is over.

export function SignInPrompt({
  signIns,
  connections,
}: {
  readonly signIns: SignInsStore;
  readonly connections: ConnectionsStore;
}) {
  useEffect(() => signIns.attach(), [signIns]);
  const prompt = useSyncExternalStore(signIns.subscribe, signIns.getSnapshot);
  const listed = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  if (prompt === null) {
    return null;
  }

  const connection = listed.connections.find(
    (entry) => entry.plugin === prompt.plugin && entry.key === prompt.key,
  );
  const words = signInWords(prompt);
  return (
    <Question
      of={{ plugin: prompt.plugin, key: prompt.key, name: prompt.key }}
      key={prompt.id}
      title="Sign in"
      icon="log-in"
      subject={{
        name: connection === undefined ? prompt.key : labelOf(connection),
        identity: connectionIdentity(
          connection ?? { plugin: prompt.plugin, key: prompt.key, name: prompt.key },
        ),
        kind: 'Connection',
      }}
      message={words.message}
      details={
        <Stack gap={4}>
          <Text as="p" data-ov-part="code">
            {words.code}
          </Text>
          <Text as="p" tone="muted">
            {words.where}
          </Text>
        </Stack>
      }
      confirmLabel={words.open}
      onConfirm={signIns.open}
      onCancel={signIns.cancel}
    />
  );
}
