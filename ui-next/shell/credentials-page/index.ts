import { createCredentialsPage } from './CredentialsPage';
import { credentialsClient } from './service';

// The Credentials page of the host, over the real credential service. `ui-next/plugins/host/PluginHost.tsx` registers it (`registerHostPage`); a test or a probe registers `createCredentialsPage(deps)` over the in-memory service (`testing.ts`) instead.
// The generated binding of the service is imported by `service.ts` alone and is not exported from here or from any module a plugin imports.
export { createCredentialsPage, CREDENTIALS_ROUTE } from './CredentialsPage';
export { CREDENTIALS_PAGE } from '../hostPages';
export type { CredentialsPageDeps } from './CredentialsPage';

export const credentialsPage = createCredentialsPage({ client: credentialsClient });
