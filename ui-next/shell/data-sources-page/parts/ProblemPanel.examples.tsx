import { Button, Stack } from '@omniviewdev/kit';
import { ProblemPanel } from './ProblemPanel';

const nothing = () => undefined;

/** A source that stopped working, with what to do and the facts behind "Details". */
export const Refused = () => (
  <ProblemPanel
    title="Company metrics refused the sign-in"
    actions={<Button onClick={nothing}>Change sign-in</Button>}
    facts={[
      { label: 'Reported as', value: 'Access denied' },
      { label: 'Last good read', value: 'Today, 09:11' },
      { label: 'Sign-in', value: 'Old read token' },
      { label: 'Reads refused', value: '184' },
    ]}
  >
    Since 09:12 today. Metrics for staging stopped. The token may have expired.
  </ProblemPanel>
);

/** One that needs a look. */
export const Warning = () => (
  <ProblemPanel tone="warning" title="The plugin of this source is off">
    Its sources are not read until the plugin runs again.
  </ProblemPanel>
);

/** A long name is cut to one line; long facts too. */
export const Long = () => (
  <Stack gap={8}>
    <ProblemPanel
      title={`${'Company metrics of the platform team in the second region '.repeat(3)}refused the sign-in`}
      actions={<Button onClick={nothing}>Change sign-in</Button>}
      facts={[{ label: 'Sign-in', value: 'token-of-the-platform-team-'.repeat(8) }]}
    >
      Since 09:12 today.
    </ProblemPanel>
  </Stack>
);
