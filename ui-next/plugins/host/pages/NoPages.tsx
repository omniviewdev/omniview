import { PageHeader, ViewFrame, type IdentityRef } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { TabsStore } from '../../../shell';
import type { AreaKey } from '../../../shell/core/tabs';

type NoPagesProps = {
  readonly tabs: TabsStore;
  /** The connection the window is in. */
  readonly connection: IdentityRef;
  /** The area of its pages: what was closed there can be reopened from here. */
  readonly area: AreaKey;
  /** Opens the plugin's first page in the connection. */
  readonly onOpen: () => void;
};

/** What the island shows once the last page of a connection is closed: the window is still there, and says where. */
export function NoPages({ tabs, connection, area, onOpen }: NoPagesProps) {
  const reopens = useSyncExternalStore(tabs.subscribe, () => tabs.canReopen({ area }).ok);
  return (
    <ViewFrame
      label="Page content"
      data-shell-part="noPages"
      header={
        <PageHeader
          title={`No pages open in ${connection.name}`}
          identity={connection}
          commands={{
            primary: { id: 'open', label: 'Open overview', onSelect: onOpen },
            ...(reopens
              ? {
                  secondary: [
                    {
                      id: 'reopen',
                      label: 'Reopen closed tab',
                      icon: 'undo',
                      onSelect: () => {
                        tabs.reopen({ area });
                      },
                    },
                  ],
                }
              : {}),
          }}
        />
      }
    />
  );
}
