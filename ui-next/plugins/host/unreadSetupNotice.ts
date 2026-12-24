import type { NoticesStore } from '../../shell';
import { DATA_SOURCES_ROUTE } from '../../shell/data-sources-page';

// The notice of a setup that this version does not read. The host answers each built-in that has one a single time (`PluginManager.TakeUnreadSetups`), so what is taken is shown at once; the record keeps it, with its way to the page that
// sets it up again.

/** For each built-in with a setup of an earlier version that is not read, by its name: the file that still holds it, tokens included. */
export type UnreadSetups = Readonly<Record<string, string | undefined>>;

export async function tellUnreadSetups(take: () => Promise<UnreadSetups>, notices: Pick<NoticesStore, 'notify'>): Promise<void> {
  try {
    for (const [name, file] of Object.entries(await take())) {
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
