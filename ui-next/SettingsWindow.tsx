import { useState } from 'react';
import { organizationHost } from './plugins/host/organization/api';
import { createEnvironments } from './plugins/host/organization/environments';
import { EnvironmentsContext } from './shell/organization/environment';
import Settings from './shell/settings/window';

/** The window of the settings, with the environments of the connections: a question there about one says it too. */
export default function SettingsWindow() {
  const [environments] = useState(() => createEnvironments(organizationHost));
  return (
    <EnvironmentsContext value={environments}>
      <Settings />
    </EnvironmentsContext>
  );
}
