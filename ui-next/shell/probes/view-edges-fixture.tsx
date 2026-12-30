// What stands at the edges of a view, for the probe (view-edges-probe.mjs): the real `Shell` and the kit's parts in each way a page is laid out. A second HTML entry that the probe builds; `vite build` of the channel never reaches it.
//
//   ?view=sections     a page that the shell scrolls (`document`): cards that fill its width
//   ?view=frame        a page that is a `ViewFrame` with a header: the frame scrolls the cards
//   ?view=table        a `DataTable` that fills a pane, under a header and over its footer
//   ?view=frame-table  the same table in a `ViewFrame` that it fills
//   ?view=document     a `DocumentLayout` that fills a `ViewFrame`: the text and the side with its facts
//   &long=1            more than the window is high (without it nothing scrolls)
//   &bars=over         the bars of the system lie over the content, as on a Mac without a mouse
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import {
  CollectionFooter,
  DataTable,
  DocumentLayout,
  Markdown,
  MenuHost,
  PageHeader,
  SectionCard,
  Stack,
  ThemeProvider,
  ViewFrame,
  useMarkdownOutline,
  type DataTableColumn,
} from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import type { ShellRegistration } from '..';
import { STATIC_RAIL, StaticShell, staticTabs } from '../testing';
import styles from './view-edges-fixture.module.css';

const params = new URLSearchParams(window.location.search);
const long = params.get('long') === '1';
if (params.get('bars') === 'over') {
  document.documentElement.setAttribute('data-ov-scrollbars', 'over');
}

type Item = { readonly key: string; readonly name: string; readonly count: number };
const ITEMS: readonly Item[] = Array.from({ length: long ? 200 : 4 }, (_, index) => ({
  key: `item-${String(index)}`,
  name: `Item ${String(index)}`,
  count: index,
}));
const COLUMNS: ReadonlyArray<DataTableColumn<Item>> = [
  { id: 'name', header: 'Name', fit: 'id', text: (row) => row.name, cell: (row) => row.name },
  {
    id: 'count',
    header: 'Count',
    fit: 'fixed',
    width: 120,
    align: 'end',
    text: (row) => String(row.count),
    cell: (row) => String(row.count),
  },
];
const keyOf = (row: Item) => row.key;

const Cards = () => (
  <Stack gap={12}>
    {ITEMS.slice(0, 60).map(({ key, name }) => (
      <SectionCard key={key} title={name}>
        <p>{name}</p>
      </SectionCard>
    ))}
  </Stack>
);
const Header = () => <PageHeader title="Items" data-edge="header" />;
const Table = () => <DataTable label="Items" columns={COLUMNS} rows={ITEMS} getRowKey={keyOf} />;
const Foot = () => (
  <CollectionFooter
    data-edge="foot"
    shown={ITEMS.length}
    total={{ kind: 'exact', value: ITEMS.length }}
    noun="item"
    plural="items"
  />
);

const TEXT = ITEMS.slice(0, 60)
  .map(
    ({ name }) =>
      `## ${name}\n\n${`The words of ${name} go on to the end of the line. `.repeat(12)}`,
  )
  .join('\n\n');

function Document() {
  const outline = useMarkdownOutline();
  return (
    <DocumentLayout
      label="Text"
      outline={outline}
      facts={() => <SectionCard title="Facts">Facts</SectionCard>}
    >
      <Markdown outline={outline} source={TEXT} />
    </DocumentLayout>
  );
}

const VIEWS: Record<
  string,
  { readonly layout: ShellRegistration['layout']; readonly page: () => ReactNode }
> = {
  sections: { layout: 'document', page: Cards },
  frame: {
    layout: 'frame',
    page: () => (
      <ViewFrame label="Items" header={<Header />}>
        <Cards />
      </ViewFrame>
    ),
  },
  table: {
    layout: 'pane',
    page: () => (
      <div className={styles.pane}>
        <Header />
        <Table />
        <Foot />
      </div>
    ),
  },
  'frame-table': {
    layout: 'frame',
    page: () => (
      <ViewFrame label="Items" header={<Header />} fill>
        <Table />
      </ViewFrame>
    ),
  },
  document: {
    layout: 'frame',
    page: () => (
      <ViewFrame label="Items" header={<Header />} fill>
        <Document />
      </ViewFrame>
    ),
  },
};
const view = VIEWS[params.get('view') ?? 'sections'];
const Page = view.page;

const registration: ShellRegistration = {
  plugin: { name: 'Acme' },
  rail: STATIC_RAIL,
  layout: view.layout,
  sidebar: {
    label: 'Acme resources',
    title: 'Resources',
    nodes: Array.from({ length: long ? 80 : 4 }, (_, index) => ({
      id: `entry-${String(index)}`,
      label: `Entry ${String(index)}`,
      icon: 'box' as const,
      count: index,
    })),
    open: [],
    current: 'entry-0',
  },
};

createRoot(document.getElementById('root')!).render(
  <ThemeProvider themeId="dark">
    <MenuHost>
      <StaticShell
        registration={registration}
        tabs={staticTabs([{ title: 'Items', icon: 'box', path: ['Acme', 'Items'] }], 0)}
      >
        <Page />
      </StaticShell>
    </MenuHost>
  </ThemeProvider>,
);
