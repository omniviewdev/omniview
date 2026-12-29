import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { clip } from '../../../shell';
import type { NoticesStore } from '../../../shell/core/notices';
import type { OrganizationStore } from '../../../shell/organization/contracts';

/** How much of a name the notice says: its sentence is one line. */
const NAME = 60;

/** Takes a connection that its plugin does not list off Home. The host forgets nothing of it, and the plugin keeps what it keeps: the notice brings it back, and so does a listing that has it. */
export const createRemoveFromHome =
  (organization: Pick<OrganizationStore, 'putAway'>, notify: NoticesStore['notify']) =>
  (plugin: string, key: string, name: string): void => {
    const said = clip(name, NAME);
    organization.putAway(plugin, key, true).then(
      () => {
        notify({
          severity: 'info',
          title: 'Removed from Home',
          detail: `${said} comes back when it is listed again.`,
          initiator: 'user',
          actions: [
            {
              id: 'undo',
              label: 'Undo',
              run: () => {
                organization.putAway(plugin, key, false).catch(() => {
                  notify({
                    severity: 'error',
                    title: "Couldn't undo",
                    detail: `${said} is still off Home.`,
                    initiator: 'user',
                  });
                });
              },
            },
          ],
        });
      },
      (error: unknown) => {
        const listed = parseAppError(error).code === 'CONFLICT';
        notify({
          severity: listed ? 'info' : 'error',
          title: listed ? 'Not removed from Home' : "Couldn't remove from Home",
          detail: listed ? `${said} is listed again, so it stays.` : `${said} is still there.`,
          initiator: 'user',
        });
      },
    );
  };
