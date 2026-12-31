import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { labelOf } from '../../../shell/connections/labels';
import type { HostConnection } from '../../../shell/connections/types';
import { faceOf } from '../../../shell/connections/words';
import type { SaidHome } from '../../../shell/organization/types';
import type { TickList, TickRow, TickSection } from '../../../shell/frame/types';
import { environmentOf } from '../organization/environments';
import { shortNames } from '../../../shell/core/title';
import { counted, type Nouns } from './words';
import { MOST } from './sets';

// The list in which a person ticks the connections of one list. The ticks are the drawing's own until its button is pressed: nothing here changes or connects anything.

export type TicksInput = {
  readonly plugin: string;
  readonly home: SaidHome | undefined;
  readonly connections: readonly HostConnection[];
  /** The members of the list on screen, or the one connection of the page. */
  readonly ticked: readonly string[];
  readonly reaches: Nouns;
};

/** The most characters of a name that a row has room for, beside a plate and a state. */
const TICKED = 26;

/** Whether the press on the button starts it. One that is on its way already needs no press, and one that waits for a person says so in the list. */
const isDown = ({ state, busy }: HostConnection): boolean =>
  state !== 'connected' && state !== 'connecting' && busy !== 'connecting';

export function tickRows({
  plugin,
  home,
  connections,
  ticked,
}: Omit<TicksInput, 'reaches'>): readonly TickSection[] {
  const said = new Map(
    (home?.rows ?? []).filter((row) => row.plugin === plugin).map((row) => [row.key, row]),
  );
  const rows = new Map(
    connections
      .filter((one) => one.plugin === plugin)
      .map((one): [string, TickRow] => {
        const name = labelOf(one);
        const row = said.get(one.key);
        return [
          one.key,
          {
            id: one.key,
            name,
            identity: connectionIdentity({ plugin, key: one.key, name }),
            environment: row && environmentOf(row),
            detail: one.label === undefined && one.detail !== one.name ? one.detail : undefined,
            state: faceOf(one),
            down: isDown(one),
          },
        ];
      }),
  );
  const shorts = shortNames(new Map([...rows.values()].map(({ id, name }) => [name, id])), TICKED);
  for (const row of rows.values()) {
    const short = shorts.get(row.name);
    if (short !== row.name) {
      rows.set(row.id, { ...row, short });
    }
  }

  const drawn = new Set<string>();
  const take = (keys: readonly string[]): readonly TickRow[] =>
    keys.flatMap((key) => {
      const row = rows.get(key);
      if (row === undefined || drawn.has(key)) {
        return [];
      }

      drawn.add(key);
      return [row];
    });
  const section = (id: string, label: string, keys: readonly string[]): readonly TickSection[] => {
    const held = take(keys);
    return held.length === 0 ? [] : [{ id, label, rows: held, whole: id !== 'ticked' }];
  };

  return [
    ...section('ticked', 'In this list', ticked),
    // Each folder has what is directly in it: one below it has a section of its own.
    ...(home?.folders ?? []).flatMap(({ key, name, rows: held }) =>
      section(
        `folder:${key}`,
        name,
        held.flatMap((at) => (home?.rows[at]?.plugin === plugin ? [home.rows[at].key] : [])),
      ),
    ),
    ...section('others', drawn.size === 0 ? 'Connections' : 'In no folder', [...rows.keys()]),
  ];
}

/** What the button says, and why it does nothing. The press is what connects, so it says how many: one by its name. */
export function tickButton(
  chosen: ReadonlyArray<Pick<TickRow, 'name' | 'down'>>,
  reaches: Nouns,
): { readonly label: string; readonly off?: string | undefined } {
  const down = chosen.filter((row) => row.down);
  const all = counted(chosen.length, reaches);
  const off = chosen.length < 2 ? 'Tick 2 or more' : undefined;
  return {
    off,
    label:
      off !== undefined
        ? `Show ${reaches.other}`
        : down.length === 0
          ? `Show ${all}`
          : `Connect ${down.length === 1 ? down[0].name : String(down.length)} and show ${all}`,
  };
}

/** Everything but what is done with the ticks. */
export const tickList = (input: TicksInput): Omit<TickList, 'apply'> => ({
  title: `${input.reaches.other.slice(0, 1).toUpperCase()}${input.reaches.other.slice(1)} in this list`,
  find: `Find a ${input.reaches.one}`,
  empty: `No ${input.reaches.other}`,
  sections: tickRows(input),
  ticked: input.ticked,
  most: MOST,
  full: `A list takes up to ${String(MOST)} ${input.reaches.other}`,
  button: (chosen) => tickButton(chosen, input.reaches),
});
