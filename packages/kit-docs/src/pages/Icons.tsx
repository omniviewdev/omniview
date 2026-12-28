import { useMemo, useState } from 'react';
import {
  Icon,
  IconButton,
  RovingGroup,
  SearchField,
  SegmentedControl,
  isIconName,
  type IconSize,
} from '@omniviewdev/kit';
import type { Glyph, IconSource, IconsFile } from '../../scripts/foundations';
import { useAnchor, useArrival } from '../arrival';
import { CopyButton } from '../CopyButton';
import { usePageData } from '../data';
import { anchorName, anchors } from '../links';
import { useLocation } from '../router';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';

const SIZES = [12, 16, 20, 24] as const satisfies readonly IconSize[];

const sizeOptions = SIZES.map((size) => ({ value: String(size), label: String(size) }));

/** A glyph is ink: the colour of the text around it. The paint shows what a tone does to it; a glyph with paint of its own keeps it. */
const PAINTS = [
  { value: 'ink', label: 'Ink', color: 'var(--ov-icon)' },
  { value: 'success', label: 'Success', color: 'var(--ov-success-fg)' },
  { value: 'warning', label: 'Warning', color: 'var(--ov-warning-fg)' },
  { value: 'error', label: 'Error', color: 'var(--ov-error-fg)' },
] as const;
type PaintId = (typeof PAINTS)[number]['value'];

const words = (glyph: Glyph) =>
  `${glyph.name.replaceAll('-', ' ')} ${glyph.name} ${glyph.tags?.join(' ') ?? ''} ${glyph.source}`.toLowerCase();

function Dock({
  glyph,
  size,
  file,
  onClose,
}: {
  glyph: Glyph;
  size: IconSize;
  file: IconsFile;
  onClose: () => void;
}) {
  const snippet = `<Icon name="${glyph.name}" size={${size}} />`;
  const source = file.sources.find(({ id }) => id === glyph.source);
  return (
    <aside className="icon-dock" aria-label={`The icon ${glyph.name}`}>
      <span className="icon-big" aria-hidden="true">
        {isIconName(glyph.name) && <Icon name={glyph.name} size={24} />}
      </span>
      <div className="icon-facts">
        <h2>
          <code>{glyph.name}</code>
        </h2>
        <p className="icon-snippet">
          <code>{snippet}</code>
          <CopyButton text={snippet} label={`Copy ${snippet}`} />
        </p>
        <p className="muted">
          {source?.label ?? glyph.source}
          {glyph.origin ? (
            <>
              {' '}
              · <code>{glyph.origin}</code>
            </>
          ) : null}{' '}
          · {source?.license} · {glyph.box} px artboard
          {glyph.fixed ? ' · keeps its own paint' : ' · follows the colour of its text'}
        </p>
        {glyph.tags && <p className="muted">Also: {glyph.tags.join(', ')}</p>}
      </div>
      <IconButton icon="close" variant="ghost" label="Close icon details" onClick={onClose} />
    </aside>
  );
}

function Browser({ file }: { file: IconsFile }) {
  const { hash } = useLocation();
  const named = anchorName(hash, 'icon-');
  const [query, setQuery] = useState('');
  const [size, setSize] = useState<IconSize>(16);
  const [paint, setPaint] = useState<PaintId>('ink');
  const [source, setSource] = useState<'all' | IconSource>('all');
  const [selected, setSelected] = useState(named);
  const [seen, setSeen] = useState(hash);

  // A link to an icon selects it and shows every icon, so that its cell is there.
  if (hash !== seen) {
    setSeen(hash);
    if (named !== undefined) {
      setSelected(named);
      setQuery('');
      setSource('all');
    }
  }
  useAnchor(true);

  const terms = useMemo(() => query.toLowerCase().match(/[a-z0-9]+/g) ?? [], [query]);
  const shown = useMemo(
    () =>
      file.icons.filter(
        (glyph) =>
          (source === 'all' || glyph.source === source) &&
          (terms.length === 0 || terms.every((term) => words(glyph).includes(term))),
      ),
    [file, source, terms],
  );
  const glyph = file.icons.find(({ name }) => name === selected);
  const color = PAINTS.find(({ value }) => value === paint)?.color;
  const sourceOptions = [
    { value: 'all', label: 'All' },
    ...file.sources.map(({ id, count }) => ({ value: id, label: `${id} ${count}` })),
  ];

  return (
    <>
      <div className="icon-controls">
        <SearchField
          label="Filter icons"
          placeholder="Search by name or tag"
          value={query}
          onValueChange={setQuery}
        />
        <SegmentedControl
          label="Size in pixels"
          options={sizeOptions}
          value={String(size)}
          onValueChange={(value) =>
            setSize(SIZES.find((candidate) => String(candidate) === value) ?? 16)
          }
        />
        <SegmentedControl
          label="Paint"
          options={PAINTS.map(({ value, label }) => ({ value, label }))}
          value={paint}
          onValueChange={setPaint}
        />
        <SegmentedControl
          label="Source"
          options={sourceOptions}
          value={source}
          onValueChange={(value) =>
            setSource(
              value === 'all' ? 'all' : (file.sources.find(({ id }) => id === value)?.id ?? 'all'),
            )
          }
        />
      </div>
      <p className="inline-status icon-count" role="status">
        {shown.length === file.icons.length
          ? `${shown.length} icons`
          : `${shown.length} of ${file.icons.length} icons`}
      </p>
      {shown.length === 0 ? (
        <p className="inline-status">No icon matches “{query.trim()}”.</p>
      ) : (
        <RovingGroup label="Icons" wrap gap={8}>
          {shown.map((entry) => (
            <button
              key={entry.name}
              type="button"
              id={anchors.icon(entry.name)}
              className="icon-cell"
              aria-pressed={entry.name === selected}
              aria-label={entry.name}
              title={entry.name}
              style={{ color }}
              onClick={() => setSelected(entry.name === selected ? undefined : entry.name)}
            >
              {isIconName(entry.name) && <Icon name={entry.name} size={size} />}
              <span className="icon-name">{entry.name}</span>
            </button>
          ))}
        </RovingGroup>
      )}
      {glyph && (
        <Dock
          glyph={glyph}
          size={size}
          file={file}
          onClose={() => {
            setSelected(undefined);
            document.getElementById(anchors.icon(glyph.name))?.focus({ preventScroll: true });
          }}
        />
      )}
    </>
  );
}

export default function Icons({ nav, page, section }: PageProps) {
  useArrival();
  const data = usePageData<IconsFile>('foundations/icons.json', nav.revision);
  return (
    <article className="doc site-page" data-wide>
      <PageHead section={section} title={page.label} summary={page.description} />
      <PageData result={data}>{(file) => <Browser file={file} />}</PageData>
    </article>
  );
}
