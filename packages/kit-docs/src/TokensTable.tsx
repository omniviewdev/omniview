import { Fragment, useEffect, useMemo, useRef, useState } from 'react';
import {
  Button,
  Guide,
  GuideHeading,
  GuideRow,
  IconButton,
  SearchField,
  TextInput,
  type TokenName,
} from '@omniviewdev/kit';
import type { PartExample } from '../scripts/partFile';
import type { TokenUse } from '../scripts/tokenUsage';
import type { Appearance } from './appearance';
import { CopyButton } from './CopyButton';
import { anchors } from './links';
import { LivePreview } from './LivePreview';
import type { TokenValues } from './Preview';
import { Section } from './Section';

/** What a token is set on, which is what a value for it is checked as. A stylesheet may use a token as one part of a shorthand, so the token is checked, not the declaration that uses it. */
export function tokenValueProperty(name: TokenName) {
  if (name === '--ov-font-features') return 'font-feature-settings';
  if (name.startsWith('--ov-font-')) return 'font-family';
  if (name === '--ov-text-scale') return 'scale';
  if (name.startsWith('--ov-fs-')) return 'font-size';
  if (name.startsWith('--ov-lh-')) return 'line-height';
  if (name.startsWith('--ov-radius-')) return 'border-top-left-radius';
  if (name.startsWith('--ov-shadow-')) return 'box-shadow';
  if (name.startsWith('--ov-spacing-') || name === '--ov-row-pad') return 'padding-top';
  if (name.endsWith('-height') || name === '--ov-row-target') return 'height';
  return 'color';
}

const kindLabels: Record<TokenUse['kind'], string> = {
  direct: 'Direct',
  shared: 'Shared',
  composed: 'Composed',
};
const kindRank: Record<TokenUse['kind'], number> = { direct: 0, shared: 1, composed: 2 };

type TokenRow = { name: TokenName; uses: TokenUse[] };

/** One row per token, the tokens the part's own styles set first. */
function rowsOf(uses: readonly TokenUse[]): TokenRow[] {
  const byName = new Map<TokenName, TokenUse[]>();
  for (const use of uses) byName.set(use.name, [...(byName.get(use.name) ?? []), use]);
  const best = (row: TokenRow) => Math.min(...row.uses.map(({ kind }) => kindRank[kind]));
  return [...byName]
    .map(([name, list]) => ({ name, uses: list }))
    .sort((a, b) => best(a) - best(b));
}

/** A token with more than a few uses is a long table: a filter appears at this many. */
const FILTER_AT = 12;

type Props = {
  tokenUsage: readonly TokenUse[];
  revision: string;
  /** The values the page reads from a frame: what each token is in the theme on screen. */
  resolved: TokenValues;
  overrides: TokenValues;
  onOverrides: (values: TokenValues) => void;
  /** The token the address points at (`#token-ov-accent`): its row is marked. */
  target: string | undefined;
  /** The example the overrides are seen on while the person is looking at the table, and everything it needs to run. */
  preview: { part: string; example: PartExample; appearance: Appearance };
};

const sourceUrl = (revision: string, path: string) =>
  `https://github.com/omniviewdev/omniview/blob/${revision}/packages/kit/${path.split('/').map(encodeURIComponent).join('/')}`;

export function TokensTable({
  tokenUsage,
  revision,
  resolved,
  overrides,
  onOverrides,
  target,
  preview,
}: Props) {
  const rows = useMemo(() => rowsOf(tokenUsage), [tokenUsage]);
  const [query, setQuery] = useState('');
  const [editing, setEditing] = useState<TokenName>();
  const [draft, setDraft] = useState('');
  const [error, setError] = useState('');
  const [open, setOpen] = useState<ReadonlySet<TokenName>>(new Set());
  const [copied, setCopied] = useState(false);
  const editor = useRef<HTMLDivElement>(null);
  const [linked, setLinked] = useState(target);

  const edits = rows.flatMap(({ name }) =>
    overrides[name] === undefined ? [] : [`  ${name}: ${overrides[name]};`],
  );
  const css = `[data-kit-preview] {\n${edits.join('\n')}\n}\n`;
  const needle = query.trim().toLowerCase();
  const shown = needle
    ? rows.filter(({ name, uses }) =>
        `${name} ${uses.map(({ property, selector }) => `${property} ${selector}`).join(' ')}`
          .toLowerCase()
          .includes(needle),
      )
    : rows;

  // A link to a token shows all the tokens, so that its row is there.
  if (linked !== target) {
    setLinked(target);
    if (target !== undefined) setQuery('');
  }

  useEffect(() => {
    if (editing) editor.current?.querySelector('input')?.focus();
  }, [editing]);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 1800);
    return () => window.clearTimeout(timer);
  }, [copied]);

  function edit(name: TokenName) {
    setEditing(name);
    setDraft(overrides[name] ?? '');
    setError('');
  }

  function stop() {
    setEditing(undefined);
    setError('');
  }

  function commit(name: TokenName) {
    const next = draft.trim();
    const property = tokenValueProperty(name);
    // Nothing is no override: the token goes back to what the theme says.
    if (next === '') {
      reset(name);
      return;
    }
    if (/[;{}]/.test(next) || !CSS.supports(property, next)) {
      setError(`Enter a valid CSS ${property} value.`);
      return;
    }
    onOverrides({ ...overrides, [name]: next });
    stop();
  }

  function reset(name: TokenName) {
    const next = { ...overrides };
    delete next[name];
    onOverrides(next);
    stop();
  }

  return (
    <Section
      id="tokens"
      title="Tokens"
      count={rows.length}
      tools={
        rows.length > FILTER_AT && (
          <SearchField
            size="row"
            label="Filter tokens"
            placeholder="Filter tokens"
            value={query}
            onValueChange={setQuery}
          />
        )
      }
    >
      {edits.length > 0 && (
        <div className="overrides-dock">
          <div className="overrides-bar" role="group" aria-label="Overrides">
            <span className="overrides-count">Overrides ({edits.length})</span>
            <Button
              variant="ghost"
              size="compact"
              icon={copied ? 'check' : 'copy'}
              onClick={() =>
                navigator.clipboard.writeText(css).then(
                  () => setCopied(true),
                  () => undefined,
                )
              }
            >
              {copied ? 'Copied' : 'Copy CSS'}
            </Button>
            <Button
              variant="ghost"
              size="compact"
              icon="rotate-ccw"
              onClick={() => {
                onOverrides({});
                stop();
              }}
            >
              Reset
            </Button>
          </div>
          <LivePreview
            part={preview.part}
            example={preview.example}
            built
            appearance={preview.appearance}
            overrides={overrides}
            maxHeight={200}
          />
        </div>
      )}
      <div className="tokens-table-scroll" role="region" aria-label="Tokens" tabIndex={0}>
        <table className="tokens-table">
          <thead>
            <tr>
              <th scope="col" className="col-token">
                Token
              </th>
              <th scope="col" className="col-value">
                Value
              </th>
              <th scope="col">Property</th>
              <th scope="col" className="col-selector">
                Selector
              </th>
              <th scope="col" className="col-kind">
                Kind
                <Guide label="About the Kind column" width="standard" align="start">
                  <GuideHeading>Kind</GuideHeading>
                  <GuideRow
                    mark={
                      <span className="token-kind" data-kind="direct">
                        Direct
                      </span>
                    }
                  >
                    The part’s own styles use it.
                  </GuideRow>
                  <GuideRow
                    mark={
                      <span className="token-kind" data-kind="shared">
                        Shared
                      </span>
                    }
                  >
                    It comes from shared rules the part uses.
                  </GuideRow>
                  <GuideRow
                    mark={
                      <span className="token-kind" data-kind="composed">
                        Composed
                      </span>
                    }
                  >
                    It comes from other Kit parts that it renders.
                  </GuideRow>
                </Guide>
              </th>
              <th scope="col" className="col-actions">
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {shown.map(({ name, uses }) => {
              const [first] = uses;
              if (!first) return null;
              const property = tokenValueProperty(name);
              const override = overrides[name];
              const value = override ?? resolved[name];
              const swatch =
                property === 'color' &&
                value !== undefined &&
                value !== '' &&
                CSS.supports('color', value);
              const expanded = open.has(name);
              const more = uses.length - 1;
              return (
                <Fragment key={name}>
                  <tr
                    id={anchors.token(name)}
                    data-target={name === target ? '' : undefined}
                    data-overridden={override === undefined ? undefined : ''}
                  >
                    <th scope="row">
                      <code>{name}</code>
                    </th>
                    <td>
                      {editing === name ? (
                        <div
                          ref={editor}
                          className="token-editor"
                          onKeyDown={(event) => {
                            if (event.key !== 'Escape') return;
                            event.stopPropagation();
                            stop();
                          }}
                        >
                          <TextInput
                            label={`Override ${name}`}
                            mono
                            value={draft}
                            placeholder={`CSS ${property} value`}
                            invalid={error !== ''}
                            onValueChange={(next) => {
                              setDraft(next);
                              setError('');
                            }}
                            onCommit={() => commit(name)}
                            onRevert={stop}
                            onBlur={stop}
                          />
                          {error && (
                            <p className="field-error" role="alert">
                              {error}
                            </p>
                          )}
                        </div>
                      ) : (
                        <span className="token-value">
                          {swatch && (
                            <span
                              className="swatch"
                              style={{ backgroundColor: value }}
                              aria-hidden="true"
                            />
                          )}
                          <code>{value || '—'}</code>
                          {override !== undefined && (
                            <span className="override-dot" role="img" aria-label="overridden" />
                          )}
                        </span>
                      )}
                    </td>
                    <td>
                      <code>{first.property}</code>
                      {more > 0 && (
                        <button
                          type="button"
                          className="more-uses"
                          aria-expanded={expanded}
                          onClick={() =>
                            setOpen((current) => {
                              const next = new Set(current);
                              if (!next.delete(name)) next.add(name);
                              return next;
                            })
                          }
                        >
                          +{more} more
                        </button>
                      )}
                    </td>
                    <td className="selector">
                      <code title={first.selector}>{first.selector.replace(/\s+/g, ' ')}</code>
                    </td>
                    <td>
                      <span className="token-kind" data-kind={first.kind}>
                        {kindLabels[first.kind]}
                      </span>
                    </td>
                    <td className="actions">
                      <CopyButton text={`var(${name})`} label={`Copy var(${name})`} />
                      <IconButton
                        icon="pencil"
                        label={`Override ${name}`}
                        variant="ghost"
                        size="row"
                        onClick={() => edit(name)}
                      />
                      {override !== undefined && (
                        <IconButton
                          icon="rotate-ccw"
                          label={`Reset ${name}`}
                          variant="ghost"
                          size="row"
                          onClick={() => reset(name)}
                        />
                      )}
                    </td>
                  </tr>
                  {expanded && (
                    <tr className="uses-row">
                      <td colSpan={6}>
                        <ul className="token-uses" role="list">
                          {uses.map(({ kind, path, selector, property: used }) => (
                            <li key={`${kind}:${path}:${selector}:${used}`}>
                              <span className="token-kind" data-kind={kind}>
                                {kindLabels[kind]}
                              </span>
                              <code>{used}</code>
                              <code className="selector" title={selector}>
                                {selector.replace(/\s+/g, ' ')}
                              </code>
                              <a href={sourceUrl(revision, path)}>{path}</a>
                            </li>
                          ))}
                        </ul>
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
      </div>
      {shown.length === 0 && (
        <p className="inline-status" role="status">
          No tokens match “{query.trim()}”.
        </p>
      )}
    </Section>
  );
}
