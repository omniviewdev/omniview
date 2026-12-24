import type { NoticesStore } from '../../shell';
import { DATA_SOURCES_ROUTE } from '../../shell/data-sources-page';

// The notice of a setup that this version does not read. The host answers each built-in that has one a single time (`PluginManager.TakeUnreadSetups`), so what is taken is shown at once; the record keeps it, with its way to the page that
// sets it up again.

/** A built-in's setup of an earlier version, and the file that still holds it, tokens included. */
export type UnreadSetup = { readonly name: string; readonly file: string };

export async function tellUnreadSetups(take: () => Promise<readonly UnreadSetup[]>, notices: Pick<NoticesStore, 'notify'>): Promise<void> {
  try {
    for (const { name, file } of await take()) {
      notices.notify({
        title: `${name} needs to be set up again`,
        detail: `The old setup is not read. Revoke its tokens or delete ${file}`,
        severity: 'warning',
        initiator: 'system',
        key: `unread-setup/${name}`,
        actions: [{ label: 'Data sources', primary: true, route: DATA_SOURCES_ROUTE }],
      });
    }
  } catch (error) {
    console.warn('[setup] the earlier setups were not read', error);
  }
}
