import { PageHeader, Stack, ViewFrame } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { TabsStore } from '../../../shell';
import type { AreaKey } from '../../../shell/core/tabs';
import { useStartLists } from './StartLists';
import type { StartPlace } from './startPlace';

type NoPagesProps = {
  readonly tabs: TabsStore;
  /** The connection the window is in, and what it offers. */
  readonly start: StartPlace;
  /** The area of its pages: what was closed there can be reopened from here. */
  readonly area: AreaKey;
};

/** What the island shows once the last page of a connection is closed: the window is still there, and says where. */
export function NoPages({ tabs, start, area }: NoPagesProps) {
  const reopens = useSyncExternalStore(tabs.subscribe, () => tabs.canReopen({ area }).ok);
  const { field, lists } = useStartLists(start);
  return (
    <ViewFrame
      label="Page content"
      data-shell-part="noPages"
      header={
        <Stack gap={12}>
          <PageHeader
            title={`No pages open in ${start.name}`}
            identity={start.connection}
            commands={
              reopens
                ? {
                    primary: {
                      id: 'reopen',
                      label: 'Reopen closed tab',
                      onSelect: () => {
                        tabs.reopen({ area });
                      },
                    },
                  }
                : undefined
            }
          />
          {field}
        </Stack>
      }
    >
      {lists}
    </ViewFrame>
  );
}
