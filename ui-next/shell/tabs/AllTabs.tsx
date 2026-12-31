import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { Avatar, isIconName, PluginIcon } from '@omniviewdev/kit';
import { useSyncExternalStore, type RefObject } from 'react';
import type { AreaFace, TabsState } from '../core/tabs';
import { normaliseIdentity } from '../core/tabs/subject';
import { StripList, StripRows, type StripHeading, type StripRow } from '../StripList';
import type { PlacesSource } from '../frame/types';
import { useTabs, useWindowTabs } from './context';
import { useTabIds, useTabsSelector } from './hooks';
import { TabGlyph } from './Tab';
import { tabName } from './words';

const snapshot = (state: TabsState) => state;

export type AllTabsPlaces = Pick<PlacesSource, 'getSnapshot' | 'subscribe'>;
const unfollowed = () => () => undefined;

/** The list of all tabs, at the end of the top row's strip. */
export default function AllTabs({
  scroller,
  places,
}: {
  readonly scroller: RefObject<HTMLElement | null>;
  /** The places of the window, where the strip has the tabs of the one on screen. */
  readonly places?: AllTabsPlaces | undefined;
}) {
  const ids = useTabIds(useTabs());
  const all = useTabsSelector(useWindowTabs(), ({ order }) => order.length);
  return (
    <StripList scroller={scroller} ids={ids} beyond={all > ids.length} label="All tabs">
      {(done) => <Rows places={places} onDone={done} />}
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

/** Every tab of the window in its order, found by its title, kind, qualifier, connection and plugin. Tabs of several connections stand under the name of theirs: beside a strip of one place that one first, then the others as the places stand. */
function Rows({
  places,
  onDone,
}: {
  readonly places: AllTabsPlaces | undefined;
  readonly onDone: () => void;
}) {
  const store = useWindowTabs();
  const units = useSyncExternalStore(
    places?.subscribe ?? unfollowed,
    () => places?.getSnapshot().units,
  );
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
  if (units !== undefined) {
    const here = state.active === null ? undefined : areaOf(state.active);
    const stand = units.flatMap(({ places: held }) => held.map(({ id }) => id));
    // What is no place, as the pages of the window, comes last.
    const rank = (key: string) =>
      key === here ? -1 : stand.includes(key) ? stand.indexOf(key) : stand.length;
    at.sort((a, b) => rank(a) - rank(b));
  }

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
