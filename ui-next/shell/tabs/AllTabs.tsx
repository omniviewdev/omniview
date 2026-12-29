import type { RefObject } from 'react';
import type { TabsState } from '../core/tabs';
import { normaliseIdentity } from '../core/tabs/subject';
import { StripList, StripRows, type StripRow } from '../StripList';
import { useTabs } from './context';
import { useTabIds, useTabsSelector } from './hooks';
import { TabGlyph } from './Tab';
import { tabName } from './words';

const snapshot = (state: TabsState) => state;

/** The list of all tabs, at the end of the top row's strip. */
export default function AllTabs({
  scroller,
}: {
  readonly scroller: RefObject<HTMLElement | null>;
}) {
  return (
    <StripList scroller={scroller} ids={useTabIds(useTabs())} label="All tabs">
      {(done) => <Rows onDone={done} />}
    </StripList>
  );
}

/** Every tab in the strip's order, found by its title, kind, qualifier, connection and plugin. */
function Rows({ onDone }: { readonly onDone: () => void }) {
  const store = useTabs();
  const state = useTabsSelector(store, snapshot);
  const rows = state.order.flatMap((id): StripRow[] => {
    const item = store.selectors.stripItem(state, id);
    const face = state.tabs[id]?.face;
    if (item === undefined || face === undefined) {
      return [];
    }

    const { title, qualifier } = item.identity;
    const connection = face.context?.connection?.name;
    const where = [qualifier, connection, face.scope?.label].find(Boolean) ?? '';
    return [
      {
        id,
        name: tabName(item),
        note: item.note,
        glyph: <TabGlyph item={item} />,
        title,
        where,
        whose:
          connection === where && where !== ''
            ? normaliseIdentity(face.context?.connection)
            : undefined,
        words: [title, qualifier, face.scope?.label, connection, face.pluginName],
        unsaved: item.unsaved,
      },
    ];
  });
  return (
    <StripRows
      label="All tabs"
      search="Search tabs"
      none="No tab matches"
      rows={rows}
      current={state.active}
      onDone={onDone}
      onGo={(id) => {
        store.activate(id);
      }}
      onClose={(id) => store.close(id).status !== 'confirm'}
    />
  );
}
