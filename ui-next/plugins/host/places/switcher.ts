import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { labelOf } from '../../../shell/connections/labels';
import type { HostConnection } from '../../../shell/connections/types';
import { faceOf } from '../../../shell/connections/words';
import { connectionArea, type AreaKey } from '../../../shell/core/tabs';
import type { SwitcherRow, SwitcherSection } from '../../../shell/frame/types';
import type { SaidHome } from '../../../shell/organization/types';

// What the switcher offers: every connection, the nearest first. Pure.

const NEAR = 5;

export type SwitcherInput = {
  readonly home: SaidHome | undefined;
  readonly connections: readonly HostConnection[];
  /** The place on screen, and the one before it. */
  readonly here: AreaKey;
  readonly before: AreaKey | undefined;
  /** The places that have a tab. */
  readonly open: ReadonlySet<AreaKey>;
  readonly appName: (plugin: string) => string;
};

export function switcherOf({
  home,
  connections,
  here,
  before,
  open,
  appName,
}: SwitcherInput): readonly SwitcherSection[] {
  const areaOf = ({ plugin, key }: { readonly plugin: string; readonly key: string }): AreaKey =>
    connectionArea(plugin, key);
  const said = home?.rows ?? [];
  const words = new Map(said.map((row) => [areaOf(row), row.word]));
  const folders = (home?.folders ?? []).map(({ name, rows }) => ({
    name,
    areas: rows.flatMap((at) => (said[at] === undefined ? [] : [areaOf(said[at])])),
  }));
  const folderOf = new Map<AreaKey, string>();
  for (const { name, areas } of folders) {
    for (const area of areas) {
      if (!folderOf.has(area)) {
        folderOf.set(area, name);
      }
    }
  }

  const rows = new Map(
    connections.map((connection): [AreaKey, SwitcherRow] => {
      const id = areaOf(connection);
      const name = labelOf(connection);
      return [
        id,
        {
          id,
          key: connection.key,
          name,
          identity: connectionIdentity({ plugin: connection.plugin, key: connection.key, name }),
          folder: folderOf.get(id),
          app: appName(connection.plugin),
          word: words.get(id),
          // A label that tells it apart from another of its name holds the detail.
          detail:
            connection.label === undefined && connection.detail !== connection.name
              ? connection.detail
              : undefined,
          state: faceOf(connection),
          open: open.has(id),
        },
      ];
    }),
  );
  const listed = new Set<AreaKey>();
  const section = (
    id: string,
    label: string,
    areas: ReadonlyArray<AreaKey | undefined>,
    most = Number.POSITIVE_INFINITY,
  ): readonly SwitcherSection[] => {
    const held: SwitcherRow[] = [];
    for (const area of areas) {
      const row = area === undefined || listed.has(area) ? undefined : rows.get(area);
      if (row !== undefined && held.length < most) {
        listed.add(row.id);
        held.push(row);
      }
    }

    return held.length === 0 ? [] : [{ id, label, rows: held }];
  };

  const plugin = connections.find((one) => areaOf(one) === here)?.plugin;
  const own = folders.find(({ areas }) => areas.includes(here));
  const recent = (home?.recents.rows ?? [])
    .map((at) => said[at])
    .filter((row) => row !== undefined);
  const others = [...new Set(connections.map((one) => one.plugin))].filter((one) => one !== plugin);
  return [
    ...section('here', 'This one', [here]),
    ...section('back', 'Back to', [before]),
    ...(own === undefined ? [] : section('folder', own.name, own.areas, NEAR)),
    ...section('recent', 'Recent', recent.map(areaOf), NEAR),
    ...(plugin === undefined ? others : [plugin, ...others]).flatMap((app) =>
      section(
        `app:${app}`,
        app === plugin ? `More of ${appName(app)}` : appName(app),
        connections.filter((one) => one.plugin === app).map(areaOf),
      ),
    ),
  ];
}
