import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Avatar, isIconName, PluginIcon } from '@omniviewdev/kit';
import type { RefObject } from 'react';
import type { AreaFace, TabsState } from '../core/tabs';
import { normaliseIdentity } from '../core/tabs/subject';
import { StripList, StripRows, type StripHeading, type StripRow } from '../StripList';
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

/** The tile of a connection, else the mark of an app. */
function AreaGlyph({ connection, plugin }: AreaFace) {
  if (connection !== undefined) {
    return <Avatar identity={connection} size={16} />;
  }

  const icon = plugin?.icon;
  return icon === undefined ? null : (
    <PluginIcon
      brand={icon.brand}
      fallback={isIconName(icon.glyph) ? icon.glyph : 'box'}
      tone={icon.tone}
      size={16}
    />
  );
}

/** Every tab in the strip's order, found by its title, kind, qualifier, connection and plugin. Tabs of several connections stand under the name of theirs. */
function Rows({ onDone }: { readonly onDone: () => void }) {
  const store = useTabs();
  const state = useTabsSelector(store, snapshot);
  const areas = new Map<string, StripHeading>();
  const areaOf = (id: string): string =>
    store.areaOf(id) ?? `plugin ${state.tabs[id].location.route.plugin}`;
  for (const id of state.order) {
    const key = areaOf(id);
    if (!areas.has(key)) {
      const face = store.areaFace(id);
      areas.set(key, { key, name: face.name, glyph: <AreaGlyph {...face} /> });
    }
  }

  const several = areas.size > 1;
  const at = [...areas.keys()];
  const order = several
    ? at.flatMap((key) => state.order.filter((id) => areaOf(id) === key))
    : state.order;
  const rows = order.flatMap((id): StripRow[] => {
    const item = store.selectors.stripItem(state, id);
    const face = state.tabs[id]?.face;
    if (item === undefined || face === undefined) {
      return [];
    }

    const heading = several ? areas.get(areaOf(id)) : undefined;
    const { title, qualifier } = item.identity;
    const connection = face.context?.connection?.name;
    const { scope } = face;
    const said = [qualifier, connection, scope?.label].find(Boolean) ?? '';
    const where = said === heading?.name ? '' : said;
    // The view of another plugin says its connection by its scope alone.
    const named =
      face.context?.connection ??
      (scope === undefined
        ? undefined
        : connectionIdentity({
            plugin: state.tabs[id].location.route.plugin,
            key: scope.id,
            name: scope.label,
          }));
    return [
      {
        id,
        name: tabName(item),
        note: item.note,
        glyph: <TabGlyph item={item} />,
        title,
        where,
        whose: named?.name === where && where !== '' ? normaliseIdentity(named) : undefined,
        words: [title, qualifier, scope?.label, connection, face.pluginName, heading?.name],
        unsaved: item.unsaved,
        heading,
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
