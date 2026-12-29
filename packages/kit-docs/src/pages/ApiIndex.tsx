import { useMemo, useState } from 'react';
import {
  Chip,
  DataTable,
  SearchField,
  type DataTableColumn,
  type DataTableSort,
} from '@omniviewdev/kit';
import type { ApiExport, ApiFile } from '../../scripts/reference';
import { useArrival } from '../arrival';
import { usePageData } from '../data';
import { anchorName, componentPath, pagePath } from '../links';
import { PageLink } from '../PageLink';
import { navigate, useLocation } from '../router';
import { Section } from '../Section';
import { siteHref } from '../site';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';

type Filter = 'all' | 'hook' | 'provider' | ApiExport['kind'];

const FILTERS: readonly { id: Filter; label: string; matches: (entry: ApiExport) => boolean }[] = [
  { id: 'all', label: 'All', matches: () => true },
  { id: 'hook', label: 'Hooks', matches: ({ kind }) => kind === 'hook' },
  { id: 'provider', label: 'Providers and hosts', matches: ({ provider }) => provider === true },
  { id: 'function', label: 'Functions', matches: ({ kind }) => kind === 'function' },
  { id: 'const', label: 'Constants', matches: ({ kind }) => kind === 'const' },
  { id: 'type', label: 'Types', matches: ({ kind }) => kind === 'type' },
  { id: 'class', label: 'Classes', matches: ({ kind }) => kind === 'class' },
];

const KIND_LABEL: Readonly<Record<ApiExport['kind'], string>> = {
  hook: 'hook',
  function: 'function',
  const: 'constant',
  type: 'type',
  class: 'class',
  enum: 'enum',
};

/** An export with the address of the page that says the most about it, if it has one. */
type Row = ApiExport & { key: string; label: string; to: string | undefined };

const TABLE_HEIGHT = 640;

const getRowKey = (row: Row) => row.key;

/** A part's page has what its exports are for; the theme's exports are the themes' business. */
function destination(entry: ApiExport, slugs: ReadonlyMap<string, string>): string | undefined {
  if (entry.part) return componentPath(slugs.get(entry.part) ?? entry.part);
  return entry.owner === 'Theming' ? pagePath('themes') : undefined;
}

const columns: ReadonlyArray<DataTableColumn<Row>> = [
  {
    id: 'name',
    header: 'Export',
    fit: 'id',
    sortKey: (row) => row.name,
    text: (row) => row.name,
    cell: (row) =>
      row.to === undefined ? (
        <code>{row.name}</code>
      ) : (
        <PageLink to={row.to}>
          <code>{row.name}</code>
        </PageLink>
      ),
  },
  {
    id: 'kind',
    header: 'Kind',
    fit: 'fixed',
    width: 96,
    sortKey: (row) => row.kind,
    cell: (row) => KIND_LABEL[row.kind],
  },
  {
    id: 'owner',
    header: 'Belongs to',
    fit: 'flex',
    sortKey: (row) => row.label,
    text: (row) => row.label,
    cell: (row) => row.label,
  },
  {
    id: 'signature',
    header: 'Signature',
    fit: 'flex',
    text: (row) => row.signature ?? '',
    cell: (row) => (row.signature ? <code>{row.signature}</code> : null),
  },
];

/** The exports a person comes for first, as links: the hooks, and what a tree is wrapped in. */
function Pinned({ title, id, entries }: { title: string; id: string; entries: readonly Row[] }) {
  return (
    <Section id={id} title={title} count={entries.length}>
      <ul className="api-pinned" role="list">
        {entries.map((entry) => (
          <li key={entry.name}>
            {entry.to === undefined ? (
              <span>
                <code>{entry.name}</code>
                <small>{entry.label}</small>
              </span>
            ) : (
              <PageLink to={entry.to}>
                <code>{entry.name}</code>
                <small>{entry.label}</small>
              </PageLink>
            )}
          </li>
        ))}
      </ul>
    </Section>
  );
}

function Index({
  file,
  slugs,
  labels,
}: {
  file: ApiFile;
  slugs: ReadonlyMap<string, string>;
  labels: ReadonlyMap<string, string>;
}) {
  const { hash } = useLocation();
  const named = anchorName(hash, 'api-');
  const [query, setQuery] = useState(named ?? '');
  const [filter, setFilter] = useState<Filter>('all');
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  const [seen, setSeen] = useState(hash);

  // A link to an export shows it: the table draws the rows in view, so that the row to scroll to is the only one.
  if (hash !== seen) {
    setSeen(hash);
    if (named !== undefined) {
      setQuery(named);
      setFilter('all');
    }
  }

  const rows = useMemo(
    () =>
      file.exports.map((entry): Row => ({
        ...entry,
        key: entry.name,
        label: entry.part ? (labels.get(entry.part) ?? entry.part) : entry.owner,
        to: destination(entry, slugs),
      })),
    [file, slugs, labels],
  );
  const needle = useMemo(() => query.trim().toLowerCase().split(/\s+/).filter(Boolean), [query]);
  const active = FILTERS.find(({ id }) => id === filter) ?? FILTERS[0]!;
  const shown = useMemo(
    () =>
      rows.filter(
        (row) =>
          active.matches(row) &&
          needle.every((term) =>
            `${row.name} ${row.label} ${row.kind}`.toLowerCase().includes(term),
          ),
      ),
    [rows, active, needle],
  );
  const hooks = rows.filter(({ kind }) => kind === 'hook');
  const providers = rows.filter(({ provider }) => provider);

  return (
    <>
      <Pinned id="hooks" title="Hooks" entries={hooks} />
      <Pinned id="providers" title="Providers and hosts" entries={providers} />
      <Section id="all" title="Every export" count={rows.length}>
        <div className="index-controls">
          <SearchField
            label="Filter exports"
            placeholder="Filter by name or part"
            value={query}
            onValueChange={setQuery}
            count={needle.length || filter !== 'all' ? `${shown.length} found` : undefined}
          />
          <div className="chip-groups" role="group" aria-label="Kind">
            {FILTERS.map(({ id, label, matches }) => (
              <Chip
                key={id}
                pressed={filter === id}
                onClick={() => setFilter(id)}
                count={rows.filter(matches).length}
              >
                {label}
              </Chip>
            ))}
          </div>
        </div>
        <DataTable
          label="Exports"
          rows={shown}
          getRowKey={getRowKey}
          columns={columns}
          sort={sort}
          onSortChange={setSort}
          rowsAreImmutable
          maxHeight={TABLE_HEIGHT}
          onRowActivate={(row) => row.to !== undefined && navigate(row.to)}
        />
        <p className="inline-status">
          Import them from <code>@omniviewdev/kit</code>; a part of a subpath says its import line
          on its page. The <a href={siteHref(`revisions/${file.revision}/api.md`)}>API report</a>{' '}
          has every declaration.
        </p>
      </Section>
    </>
  );
}

export default function ApiIndex({ nav, page, section, directory, placements }: PageProps) {
  useArrival();
  const data = usePageData<ApiFile>('reference/api.json', nav.revision);
  const labels = useMemo(
    () => new Map([...placements].map(([part, { label }]) => [part, label])),
    [placements],
  );
  return (
    <article className="doc site-page" data-wide>
      <PageHead
        section={section}
        title={page.label}
        summary={page.description}
        links={<a href={siteHref(`revisions/${nav.revision}/api.md`)}>API report</a>}
      />
      <PageData result={data}>
        {(file) => <Index file={file} slugs={directory.slugs} labels={labels} />}
      </PageData>
    </article>
  );
}
