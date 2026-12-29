import { NavList, Stack, TabPanel, Text, Workbench } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './Workbench.examples.module.css';

const SHELVES = [
  {
    id: 'shelves',
    items: [
      { id: 'all', label: 'All', count: 3 },
      { id: 'north', label: 'North', count: 2 },
    ],
  },
];
const ITEMS = ['Lamp', 'Desk', 'Chair'];

function Bench({ width }: { readonly width: 'wide' | 'narrow' }) {
  const [shelf, setShelf] = useState('all');
  const [item, setItem] = useState<string>();
  return (
    <div className={styles[width]}>
      <Workbench
        grows="list"
        chosen={item !== undefined}
        back={{
          label: 'Items',
          onBack: () => {
            setItem(undefined);
          },
        }}
        navigation={
          <NavList
            id="shelves"
            label="Shelves"
            groups={SHELVES}
            selected={shelf}
            onSelect={setShelf}
          />
        }
        list={
          <TabPanel id="shelves" selected={shelf}>
            <NavList
              id="items"
              label="Items"
              groups={[{ id: 'items', items: ITEMS.map((label) => ({ id: label, label })) }]}
              selected={item ?? ''}
              onSelect={setItem}
            />
          </TabPanel>
        }
        // Alone where the columns do not fit: the list is not mounted then, so no tab of it names this panel.
        detail={(alone) =>
          item === undefined ? (
            <Text variant="heading">Lamp</Text>
          ) : (
            <TabPanel id="items" selected={item} alone={alone}>
              <Text variant="heading">{item}</Text>
            </TabPanel>
          )
        }
        panel={<Text variant="title">History</Text>}
      />
    </div>
  );
}

/** Four regions: a table takes the room that is left, and the detail stands over a panel. */
export const FourRegions = () => <Bench width="wide" />;

/** Under the width the columns need, the list and the detail take turns. */
export const TakingTurns = () => <Bench width="narrow" />;

/** A list of a fixed width beside a page, with no navigation and no panel. */
export const ListBesidePage = () => (
  <div className={styles.wide}>
    <Workbench
      grows="detail"
      chosen
      list={
        <Stack gap={8}>
          <Text>Lamp</Text>
          <Text>Desk</Text>
        </Stack>
      }
      detail={<Text variant="heading">Lamp</Text>}
    />
  </div>
);
