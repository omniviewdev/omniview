import { useMemo, useState } from 'react';
import { Chip, Count, Popover, SearchField } from '@omniviewdev/kit';
import type { FoundationToken, TokenGroup, TokensFile } from '../../scripts/foundations';
import { useAppearance, type Appearance } from '../appearance';
import { useAnchor, useArrival } from '../arrival';
import { usePageData } from '../data';
import { anchorName, anchors, componentPath } from '../links';
import { PageLink } from '../PageLink';
import { useLocation } from '../router';
import { siteHref } from '../site';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';
import { useCopy } from './useCopy';

/** The value of a token for the page's theme, or its density: a colour role is a literal in each theme, a row token differs by density. */
export function valueIn(
  token: FoundationToken,
  { theme, density }: Pick<Appearance, 'theme' | 'density'>,
): string {
  if (token.by === 'none') return token.value;
  return token.values[token.by === 'theme' ? theme : density] ?? '';
}

/** What WCAG calls a ratio: AAA from 7, AA from 4.5, AA for large text from 3. */
export const wcagLevel = (ratio: number) =>
  ratio >= 7 ? 'AAA' : ratio >= 4.5 ? 'AA' : ratio >= 3 ? 'AA large' : 'Below AA';

type Names = { slugs: ReadonlyMap<string, string>; labels: ReadonlyMap<string, string> };

function UsedBy({ token, slugs, labels }: { token: FoundationToken } & Names) {
  const count = token.usedBy.length;
  if (count === 0)
    return (
      <span className="muted" title="No component's styles read it">
        —
      </span>
    );
  return (
    <Popover
      label={`${token.name} is read by`}
      description={`${count} ${count === 1 ? 'component' : 'components'}`}
      face={<>{count}</>}
      width="narrow"
    >
      <ul className="used-by" role="list">
        {token.usedBy.map((part) => (
          <li key={part}>
            <PageLink to={componentPath(slugs.get(part) ?? part, anchors.token(token.name))}>
              {labels.get(part) ?? part}
            </PageLink>
          </li>
        ))}
      </ul>
    </Popover>
  );
}

function ThemeStrip({
  token,
  file,
}: {
  token: Extract<FoundationToken, { by: 'theme' }>;
  file: TokensFile;
}) {
  return (
    <span
      className="theme-strip"
      role="img"
      aria-label={`${token.name} in each of the ${file.themes.length} themes`}
    >
      {file.themes.map(({ id, name }) => (
        <span
          key={id}
          className="strip-cell"
          data-ov-theme={id}
          title={`${name}: ${token.values[id]}`}
        >
          <i style={{ background: token.values[id] }} />
        </span>
      ))}
    </span>
  );
}

function Contrast({
  token,
  theme,
  themeName,
}: {
  token: FoundationToken;
  theme: string;
  themeName: string;
}) {
  const ratio = token.contrast?.ratios[theme];
  if (token.contrast === undefined || ratio === undefined) return null;
  const level = wcagLevel(ratio);
  return (
    <span
      className="contrast"
      data-level={level === 'Below AA' ? 'fail' : level === 'AA large' ? 'large' : 'pass'}
      title={`Contrast of ${token.name} over --ov-${token.contrast.against} in ${themeName}`}
    >
      <span>{ratio.toFixed(1)}:1</span> <small>{level}</small>
    </span>
  );
}

type RowProps = {
  token: FoundationToken;
  file: TokensFile;
  appearance: Appearance;
  /** The token the address points at: its row is marked. */ target: string | undefined;
  onCopy: (name: string) => void;
} & Names;

function TokenRow({ token, file, appearance, target, onCopy, ...names }: RowProps) {
  const value = valueIn(token, appearance);
  const themeName = file.themes.find(({ id }) => id === appearance.theme)?.name ?? appearance.theme;
  return (
    <tr id={anchors.token(token.name)} data-target={target === token.name ? '' : undefined}>
      <th scope="row">
        <button
          type="button"
          className="copy-name"
          onClick={() => onCopy(token.name)}
          title={`Copy var(${token.name})`}
        >
          {token.by === 'theme' && (
            <span className="swatch" style={{ background: value }} aria-hidden="true" />
          )}
          <code>{token.name}</code>
        </button>
      </th>
      <td className="value">
        <code title={value}>{value}</code>
      </td>
      <td>{token.by === 'theme' ? <ThemeStrip token={token} file={file} /> : null}</td>
      <td>
        <Contrast token={token} theme={appearance.theme} themeName={themeName} />
      </td>
      <td className="used">
        <UsedBy token={token} {...names} />
      </td>
    </tr>
  );
}

function GroupTable({
  group,
  tokens,
  ...rest
}: { group: TokenGroup; tokens: readonly FoundationToken[] } & Omit<RowProps, 'token'>) {
  return (
    <section
      className="token-group"
      id={`group-${group.id}`}
      aria-labelledby={`group-${group.id}-title`}
    >
      <h2 id={`group-${group.id}-title`}>
        {group.label}
        <Count value={tokens.length} />
      </h2>
      <p className="section-intro">{group.description}</p>
      <div
        className="tokens-table-scroll"
        role="region"
        aria-label={`${group.label} tokens`}
        tabIndex={0}
      >
        <table className="tokens-table token-index">
          <thead>
            <tr>
              <th scope="col">Token</th>
              <th scope="col">{group.kind === 'color' ? 'Value in this theme' : 'Value'}</th>
              <th scope="col">
                {group.kind === 'color' ? (
                  'In each theme'
                ) : (
                  <span className="sr-only">In each theme</span>
                )}
              </th>
              <th scope="col">Contrast</th>
              <th scope="col">Used by</th>
            </tr>
          </thead>
          <tbody>
            {tokens.map((token) => (
              <TokenRow key={token.name} token={token} {...rest} />
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}

function TokenBrowser({ file, names }: { file: TokensFile; names: Names }) {
  const appearance = useAppearance();
  const { hash } = useLocation();
  const { copy, toast } = useCopy();
  const named = anchorName(hash, 'token-');
  const target = named === undefined ? undefined : `--${named}`;
  const [group, setGroup] = useState('all');
  const [query, setQuery] = useState('');
  const [seen, setSeen] = useState(hash);

  // A link to a token shows every token, so that its row is there: the state is set while the page renders, so that the row is in the page when the address is read.
  if (hash !== seen) {
    setSeen(hash);
    if (named !== undefined) {
      setGroup('all');
      setQuery('');
    }
  }
  useAnchor(true);

  const needle = query.trim().toLowerCase();
  const shown = useMemo(
    () =>
      file.groups
        .filter(({ id }) => group === 'all' || id === group)
        .map((entry) => ({
          entry,
          tokens:
            needle === ''
              ? entry.tokens
              : entry.tokens.filter((token) => {
                  const values =
                    token.by === 'none' ? token.value : Object.values(token.values).join(' ');
                  return `${token.name} ${entry.label} ${values}`.toLowerCase().includes(needle);
                }),
        }))
        .filter(({ tokens }) => tokens.length > 0),
    [file, group, needle],
  );
  const count = shown.reduce((sum, { tokens }) => sum + tokens.length, 0);
  const kinds = [
    { kind: 'color', label: 'Colours' },
    { kind: 'scale', label: 'Scales' },
  ] as const;

  return (
    <>
      <div className="token-filters">
        <SearchField
          label="Filter tokens"
          placeholder="Filter by name or value"
          value={query}
          onValueChange={setQuery}
          count={needle ? `${count} found` : undefined}
        />
        <div className="chip-groups" role="group" aria-label="Group">
          <Chip
            pressed={group === 'all'}
            onClick={() => setGroup('all')}
            count={file.groups.reduce((sum, { tokens }) => sum + tokens.length, 0)}
          >
            All
          </Chip>
          {kinds.map(({ kind, label }) => (
            <span key={kind} className="chip-kind">
              <span className="chip-kind-label">{label}</span>
              {file.groups
                .filter((entry) => entry.kind === kind)
                .map((entry) => (
                  <Chip
                    key={entry.id}
                    pressed={group === entry.id}
                    onClick={() => setGroup(entry.id)}
                    count={entry.tokens.length}
                  >
                    {entry.label}
                  </Chip>
                ))}
            </span>
          ))}
        </div>
      </div>
      {count === 0 && (
        <p className="inline-status" role="status">
          No tokens match “{query.trim()}”.
        </p>
      )}
      {shown.map(({ entry, tokens }) => (
        <GroupTable
          key={entry.id}
          group={entry}
          tokens={tokens}
          file={file}
          appearance={appearance}
          target={target}
          onCopy={(name) => copy(`var(${name})`)}
          {...names}
        />
      ))}
      {toast}
    </>
  );
}

export default function Tokens({ nav, page, section, placements, directory }: PageProps) {
  useArrival();
  const data = usePageData<TokensFile>('foundations/tokens.json', nav.revision);
  const names = useMemo(
    (): Names => ({
      slugs: directory.slugs,
      labels: new Map([...placements].map(([part, { label }]) => [part, label])),
    }),
    [directory, placements],
  );
  return (
    <article className="doc site-page" data-wide>
      <PageHead
        section={section}
        title={page.label}
        summary={`${page.description} Click a name to copy var(--ov-…); the values are the literals Kit sets in each theme.`}
        links={
          <>
            <a href={siteHref(`revisions/${nav.revision}/tokens.json`)}>tokens.json</a>
            <a href={siteHref(`revisions/${nav.revision}/tokens.md`)}>Markdown</a>
          </>
        }
      />
      <PageData result={data}>{(file) => <TokenBrowser file={file} names={names} />}</PageData>
    </article>
  );
}
