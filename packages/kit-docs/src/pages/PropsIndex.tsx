import { useMemo, useState } from 'react';
import {
  Chip,
  DataTable,
  SearchField,
  type DataTableColumn,
  type DataTableSort,
} from '@omniviewdev/kit';
import type { PropRow, PropsFile } from '../../scripts/reference';
import { useArrival } from '../arrival';
import { usePageData } from '../data';
import { anchors, componentPath } from '../links';
import { PageLink } from '../PageLink';
import { navigate } from '../router';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';

/** A prop of a part, with what the table needs to name the part and to link to it. */
type Row = PropRow & { key: string; label: string; slug: string };

/** A prop name, with the parts that have a prop of it. */
type Named = { key: string; name: string; count: number; parts: string[] };

const TABLE_HEIGHT = 640;

const getRowKey = (row: { key: string }) => row.key;

function flatColumns(): ReadonlyArray<DataTableColumn<Row>> {
  return [
    {
      id: 'name',
      header: 'Prop',
      fit: 'id',
      sortKey: (row) => row.name,
      text: (row) => row.name,
      cell: (row) => (
        <PageLink to={componentPath(row.slug, anchors.prop(row.name))}>{row.name}</PageLink>
      ),
    },
    {
      id: 'part',
      header: 'Part',
      fit: 'flex',
      sortKey: (row) => row.label,
      text: (row) => row.label,
      cell: (row) => row.label,
    },
    {
      id: 'variant',
      header: 'Variant',
      fit: 'flex',
      sortKey: (row) => row.variant,
      text: (row) => row.variant,
      cell: (row) => row.variant,
    },
    {
      id: 'type',
      header: 'Type',
      fit: 'flex',
      sortKey: (row) => row.type,
      text: (row) => row.type,
      cell: (row) => <code>{row.type}</code>,
    },
    {
      id: 'default',
      header: 'Default',
      fit: 'fixed',
      width: 120,
      sortKey: (row) => row.default,
      cell: (row) => (row.default ? <code>{row.default}</code> : null),
    },
    {
      id: 'required',
      header: 'Required',
      fit: 'fixed',
      width: 96,
      sortKey: (row) => Number(row.required),
      sortKind: 'number',
      cell: (row) => (row.required ? 'Required' : ''),
    },
  ];
}

function namedColumns(): ReadonlyArray<DataTableColumn<Named>> {
  return [
    {
      id: 'name',
      header: 'Prop',
      fit: 'id',
      sortKey: (row) => row.name,
      text: (row) => row.name,
      cell: (row) => row.name,
    },
    {
      id: 'count',
      header: 'Parts',
      fit: 'fixed',
      width: 80,
      align: 'end',
      sortKey: (row) => row.count,
      sortKind: 'number',
      cell: (row) => String(row.count),
    },
    {
      id: 'parts',
      header: 'Used by',
      fit: 'flex',
      sortKey: (row) => row.parts[0],
      text: (row) => row.parts.join(', '),
      cell: (row) =>
        `${row.parts.slice(0, 8).join(', ')}${row.parts.length > 8 ? ` and ${row.parts.length - 8} more` : ''}`,
    },
  ];
}

const FLAT_COLUMNS = flatColumns();
const NAMED_COLUMNS = namedColumns();

function Index({
  file,
  slugs,
  labels,
}: {
  file: PropsFile;
  slugs: ReadonlyMap<string, string>;
  labels: ReadonlyMap<string, string>;
}) {
  const [query, setQuery] = useState('');
  const [grouped, setGrouped] = useState(false);
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  const [groupSort, setGroupSort] = useState<DataTableSort | undefined>({
    column: 'count',
    direction: 'descending',
  });

  const rows = useMemo(
    () =>
      file.rows.map((row, index): Row => ({
        ...row,
        key: String(index),
        label: labels.get(row.part) ?? row.part,
        slug: slugs.get(row.part) ?? row.part,
      })),
    [file, slugs, labels],
  );
  const needle = useMemo(() => query.trim().toLowerCase().split(/\s+/).filter(Boolean), [query]);
  const matching = useMemo(
    () =>
      needle.length === 0
        ? rows
        : rows.filter((row) =>
            needle.every((term) =>
              `${row.name} ${row.label} ${row.variant} ${row.type}`.toLowerCase().includes(term),
            ),
          ),
    [rows, needle],
  );
  const named = useMemo(() => {
    const byName = new Map<string, Named>();
    for (const row of matching) {
      const entry = byName.get(row.name);
      if (!entry)
        byName.set(row.name, { key: row.name, name: row.name, count: 1, parts: [row.label] });
      else if (!entry.parts.includes(row.label)) {
        entry.parts.push(row.label);
        entry.count += 1;
      }
    }
    return [...byName.values()];
  }, [matching]);
  const names = new Set(file.rows.map(({ name }) => name)).size;

  return (
    <>
      <div className="index-controls">
        <SearchField
          label="Filter props"
          placeholder="Filter by prop, part or type"
          value={query}
          onValueChange={setQuery}
          count={needle.length ? `${grouped ? named.length : matching.length} found` : undefined}
        />
        <Chip pressed={grouped} onClick={() => setGrouped(!grouped)}>
          Group by prop name
        </Chip>
      </div>
      <p className="inline-status" role="status">
        {grouped
          ? `${named.length.toLocaleString('en-US')} distinct names in ${matching.length.toLocaleString('en-US')} props`
          : `${matching.length.toLocaleString('en-US')} of ${file.rows.length.toLocaleString('en-US')} props, ${names} distinct names`}
      </p>
      {grouped ? (
        <DataTable
          label="Prop names"
          rows={named}
          getRowKey={getRowKey}
          columns={NAMED_COLUMNS}
          sort={groupSort}
          onSortChange={setGroupSort}
          rowsAreImmutable
          maxHeight={TABLE_HEIGHT}
          onRowActivate={(row) => {
            // A name opens the props that have it.
            setQuery(row.name);
            setGrouped(false);
          }}
        />
      ) : (
        <DataTable
          label="Props"
          rows={matching}
          getRowKey={getRowKey}
          columns={FLAT_COLUMNS}
          sort={sort}
          onSortChange={setSort}
          rowsAreImmutable
          maxHeight={TABLE_HEIGHT}
          onRowActivate={(row) => navigate(componentPath(row.slug, anchors.prop(row.name)))}
        />
      )}
    </>
  );
}

export default function PropsIndex({ nav, page, section, directory, placements }: PageProps) {
  useArrival();
  const data = usePageData<PropsFile>('reference/props.json', nav.revision);
  const labels = useMemo(
    () => new Map([...placements].map(([part, { label }]) => [part, label])),
    [placements],
  );
  return (
    <article className="doc site-page" data-wide>
      <PageHead
        section={section}
        title={page.label}
        summary={`${page.description} A click on a row opens the prop on its part's page.`}
      />
      <PageData result={data}>
        {(file) => <Index file={file} slugs={directory.slugs} labels={labels} />}
      </PageData>
    </article>
  );
}
