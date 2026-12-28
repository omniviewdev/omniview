import { FilterList, type FilterListGroup } from '@omniviewdev/kit';
import { useState } from 'react';

// The list keeps no state: the caller owns which choices are checked. The data is neutral: the parts of a workshop, their kinds and how they are joined.

const KINDS: readonly FilterListGroup[] = [
  {
    id: 'kinds',
    label: 'Kinds',
    items: [
      {
        id: 'widgets',
        label: 'Widgets',
        checked: true,
        count: 12,
        visual: { type: 'type:workshop/widgets', fallback: 'box' },
      },
      {
        id: 'sprockets',
        label: 'Sprockets',
        checked: true,
        count: 4,
        visual: { type: 'type:workshop/sprockets', fallback: 'layers' },
      },
      {
        id: 'gadgets',
        label: 'Gadgets',
        checked: false,
        count: 0,
        visual: { type: 'type:workshop/gadgets', fallback: 'server' },
      },
    ],
  },
];

const BOTH: readonly FilterListGroup[] = [
  ...KINDS,
  {
    id: 'relationships',
    label: 'Relationships',
    items: [
      { id: 'owns', label: 'Owns', checked: true, count: 14 },
      { id: 'uses', label: 'Uses', checked: true, count: 3 },
      {
        id: 'selects',
        label: 'Selects',
        checked: false,
        count: 0,
        note: 'Not recorded yet',
        disabledReason: 'The workshop records no relationship of this kind yet.',
      },
    ],
  },
];

/** Used as a caller writes it: the checked state is the caller's, and each change is reported with the group and the choice. */
function Controlled({ groups }: { readonly groups: readonly FilterListGroup[] }) {
  const [held, setHeld] = useState(groups);
  return (
    <FilterList
      label="Filters"
      groups={held}
      onChange={(group, item, checked) => {
        setHeld((current) =>
          current.map((entry) =>
            entry.id === group
              ? {
                  ...entry,
                  items: entry.items.map((choice) =>
                    choice.id === item ? { ...choice, checked } : choice,
                  ),
                }
              : entry,
          ),
        );
      }}
    />
  );
}

/** One group of choices: each row has the glyph of the thing, its name and its count at the end, and a zero is printed as 0. */
export const Kinds = () => <Controlled groups={KINDS} />;

/** Two groups under their headings. A choice that cannot be changed is muted, says why (a description and a tip on its box) and says it in the row ("Not recorded yet"); it stays a Tab stop. */
export const Groups = () => <Controlled groups={BOTH} />;

/** Long names wrap inside the row, and a count that is not known yet (a read in flight) is left out, never printed as 0. */
export const LongNames = () => (
  <Controlled
    groups={[
      {
        id: 'kinds',
        label: 'Kinds',
        items: [
          {
            id: 'a',
            label: 'Horizontally scaled replica sets of the checkout platform team',
            checked: true,
            count: 1204,
          },
          { id: 'b', label: 'Resources still being counted', checked: true },
        ],
      },
    ]}
  />
);
