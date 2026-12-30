import { PageHeader, Stack, ViewFrame } from '@omniviewdev/kit';
import { createContext, useContext } from 'react';
import type { HostPageDefinition } from '../../../shell/hostPages';
import { useStartLists } from './StartLists';
import type { StartPlace } from './startPlace';
import { NEW_TAB_PAGE } from './newTabRoute';

/** What the place of the empty tab on screen offers. The window says it: it holds the sidebar's trees. */
export const StartContext = createContext<StartPlace | undefined>(undefined);

/** The page of an empty tab: the next page that is opened takes its place. */
function NewTab() {
  const start = useContext(StartContext);
  const { field, lists } = useStartLists(start, true);
  return (
    <ViewFrame
      label="Page content"
      header={
        <Stack gap={12}>
          <PageHeader
            title="New tab"
            identity={start?.connection}
            note="The next page you press opens in this tab"
          />
          {field}
        </Stack>
      }
    >
      {lists}
    </ViewFrame>
  );
}

export const newTabPage: HostPageDefinition = {
  id: NEW_TAB_PAGE,
  title: 'New tab',
  icon: 'grid-2x2',
  Page: NewTab,
  singleton: false,
  empty: true,
  layout: 'frame',
};
