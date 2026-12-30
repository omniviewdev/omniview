import { useMemo, useState } from 'react';
import { SearchField, SegmentedControl } from '@omniviewdev/kit';
import type { FoundationToken, TokensFile } from '../../scripts/foundations';
import { useArrival } from '../arrival';
import { usePageData } from '../data';
import { ThemeSwatch } from '../ThemeSwatch';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';
import { useCopy } from './useCopy';
import { useRovingGrid } from './useRovingGrid';

type Role = Extract<FoundationToken, { by: 'theme' }>;
type Copy = 'hex' | 'var';

const copyOptions = [
  { value: 'hex', label: 'Hex' },
  { value: 'var', label: 'var()' },
] as const;

function Matrix({ file }: { file: TokensFile }) {
  const [copyAs, setCopyAs] = useState<Copy>('hex');
  const [query, setQuery] = useState('');
  const { copy, toast } = useCopy();
  const needle = query.trim().toLowerCase();
  const { groups, total } = useMemo(() => {
    const groups = [];
    let total = 0;
    for (const group of file.groups) {
      if (group.kind !== 'color') continue;
      const roles = group.tokens.filter(
        (token): token is Role =>
          token.by === 'theme' &&
          (needle === '' || `${token.name} ${group.label}`.toLowerCase().includes(needle)),
      );
      if (!roles.length) continue;
      groups.push({ group, roles, offset: total });
      total += roles.length;
    }
    return { groups, total };
  }, [file, needle]);
  // The name is the first cell of a row, and the themes follow it.
  const { root, onKeyDown, cell } = useRovingGrid<HTMLTableElement>(total, file.themes.length + 1);

  return (
    <>
      <div className="color-controls">
        <SearchField
          label="Filter colour roles"
          placeholder="Filter roles"
          value={query}
          onValueChange={setQuery}
          count={needle ? `${total} found` : undefined}
        />
        <SegmentedControl
          label="A click on a value copies"
          options={copyOptions}
          value={copyAs}
          onValueChange={setCopyAs}
        />
      </div>
      {total === 0 && (
        <p className="inline-status" role="status">
          No colour roles match “{query.trim()}”.
        </p>
      )}
      <div className="matrix-scroll" role="region" aria-label="Colour roles by theme" tabIndex={-1}>
        <table
          className="color-matrix"
          role="grid"
          aria-label="Colour roles in each theme"
          ref={root}
          onKeyDown={onKeyDown}
        >
          <thead>
            <tr role="row">
              <th scope="col" className="role-head">
                Role
              </th>
              {file.themes.map(({ id, name, scheme }) => (
                <th key={id} scope="col" className="theme-head">
                  <ThemeSwatch id={id} />
                  <span>{name}</span>
                  <small>{scheme}</small>
                </th>
              ))}
            </tr>
          </thead>
          {groups.map(({ group, roles, offset }) => (
            <tbody key={group.id} id={`colors-${group.id}`}>
              <tr className="group-row" role="row">
                <th scope="colgroup" colSpan={file.themes.length + 1}>
                  <h2>{group.label}</h2>
                  <p>{group.description}</p>
                </th>
              </tr>
              {roles.map((token, index) => {
                const at = offset + index;
                return (
                  <tr key={token.name} role="row">
                    <th scope="row" role="rowheader">
                      <button
                        type="button"
                        className="copy-name"
                        {...cell(at, 0)}
                        onClick={() => copy(`var(${token.name})`)}
                        title={`Copy var(${token.name})`}
                      >
                        <code>{token.name}</code>
                      </button>
                    </th>
                    {file.themes.map(({ id, name }, column) => {
                      const hex = token.values[id]!;
                      return (
                        <td key={id} role="gridcell">
                          <button
                            type="button"
                            className="color-cell"
                            data-ov-theme={id}
                            {...cell(at, column + 1)}
                            aria-label={`${token.name} in ${name}: ${hex}`}
                            onClick={() => copy(copyAs === 'hex' ? hex : `var(${token.name})`)}
                          >
                            <span
                              className="swatch"
                              style={{ background: hex }}
                              aria-hidden="true"
                            />
                            <span className="hex">{hex}</span>
                          </button>
                        </td>
                      );
                    })}
                  </tr>
                );
              })}
            </tbody>
          ))}
        </table>
      </div>
      {toast}
    </>
  );
}

export default function Colors({ nav, page, section }: PageProps) {
  useArrival();
  const data = usePageData<TokensFile>('foundations/tokens.json', nav.revision);
  return (
    <article className="doc site-page" data-wide>
      <PageHead
        section={section}
        title={page.label}
        summary={`${page.description} Each cell is painted by its own theme.`}
      />
      <PageData result={data}>{(file) => <Matrix file={file} />}</PageData>
    </article>
  );
}
