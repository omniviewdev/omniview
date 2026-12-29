import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { Checkbox, SearchField, TabPanel, Tabs } from '@omniviewdev/kit';
import type { PropGroup } from '../scripts/props';
import { bringIntoView } from './bringIntoView';
import { Clamp } from './Clamp';
import { Inline } from './Inline';
import { anchors } from './links';
import { withoutUndefined } from './propType';
import { Section } from './Section';

type Row = PropGroup['props'][number];

/** The one row that says a part takes any `data-*` attribute: a footnote says it once instead of a row in a hundred tables. */
const DATA_ATTRIBUTES = /^\[key: `data-\$\{string\}`\]$/;

/** A description or a type is cut to two lines once it is longer than this: shorter ones fit their cell. */
const LONG = 90;

type Variant = { label: string; rows: Row[]; dataAttributes: boolean };

/**
 * A part's props, one table per variant of its props type. The checker names a variant for the type it is (`Chip — StaticChip`) or
 * numbers it (`Avatar — variant 1`); the tab keeps the part of the name that tells them apart.
 */
function variantsOf(groups: readonly PropGroup[]): Variant[] {
  return groups.map(({ name, props }) => {
    const suffix = name.split(' — ')[1];
    return {
      label: suffix ? suffix.replace(/^variant/, 'Variant') : name,
      rows: props.filter((row) => !DATA_ATTRIBUTES.test(row.name)),
      dataAttributes: props.some((row) => DATA_ATTRIBUTES.test(row.name)),
    };
  });
}

function TypeCell({ row }: { row: Row }) {
  const type = row.required ? row.type : withoutUndefined(row.type);
  return type.length > LONG ? (
    <Clamp>
      <code>{type}</code>
    </Clamp>
  ) : (
    <code>{type}</code>
  );
}

type Props = {
  groups: readonly PropGroup[];
  /** The prop the address points at (`#prop-onRowActivate`): its table opens, and its row is marked and brought into view. */
  target: string | undefined;
  /** The whole address's hash: a link to the same prop again brings its row into view again. */
  hash: string;
};

export function PropsReference({ groups, target, hash }: Props) {
  const variants = useMemo(() => variantsOf(groups), [groups]);
  const count = new Set(variants.flatMap(({ rows }) => rows.map(({ name }) => name))).size;
  const [query, setQuery] = useState('');
  const [requiredOnly, setRequiredOnly] = useState(false);
  const home =
    target === undefined
      ? -1
      : variants.findIndex(({ rows }) => rows.some(({ name }) => name === target));
  const [active, setActive] = useState(Math.max(home, 0));
  const [arrived, setArrived] = useState(`${home}|${hash}`);
  const tabsId = useId();
  const brought = useRef('');
  const settle = useRef<(() => void) | undefined>(undefined);

  // A link to a prop opens the variant it is in, and shows all of it.
  if (arrived !== `${home}|${hash}`) {
    setArrived(`${home}|${hash}`);
    if (home >= 0) {
      setActive(home);
      setQuery('');
      setRequiredOnly(false);
    }
  }

  const variant = variants[Math.min(active, variants.length - 1)];
  const needle = query.trim().toLowerCase();
  const matches = (row: Row) =>
    (!requiredOnly || row.required) &&
    (needle === '' || `${row.name} ${row.type} ${row.description}`.toLowerCase().includes(needle));
  const shown = variant?.rows.filter(matches) ?? [];
  // A prop that several variants have is anchored where it first appears.
  const firstOf = (name: string) =>
    variants.findIndex(({ rows }) => rows.some((row) => row.name === name));
  const hasDefault = shown.some(({ defaultValue }) => defaultValue);

  // The row is in the table once its variant is open, which is after this renders; it is brought once for each address.
  useLayoutEffect(() => {
    if (target === undefined || brought.current === hash) return;
    const row = document.getElementById(anchors.prop(target));
    if (!row) return;
    brought.current = hash;
    settle.current?.();
    settle.current = bringIntoView(row, 'center');
  });
  useEffect(() => () => settle.current?.(), []);

  const table = (
    <div className="props-table-scroll" role="region" aria-label="Props" tabIndex={0}>
      <table className="props-table">
        <thead>
          <tr>
            <th scope="col" className="col-prop">
              Prop
            </th>
            <th scope="col" className="col-type">
              Type
            </th>
            {hasDefault && (
              <th scope="col" className="col-default">
                Default
              </th>
            )}
            <th scope="col">Description</th>
          </tr>
        </thead>
        <tbody>
          {shown.map((row) => {
            const anchored = firstOf(row.name) === variants.indexOf(variant!);
            return (
              <tr
                key={row.name}
                id={anchored ? anchors.prop(row.name) : undefined}
                data-target={anchored && row.name === target ? '' : undefined}
              >
                <th scope="row">
                  {anchored ? (
                    <a href={`#${anchors.prop(row.name)}`}>
                      <code>{row.name}</code>
                    </a>
                  ) : (
                    <code>{row.name}</code>
                  )}
                  {row.required && (
                    <span className="required" role="img" aria-label="required">
                      ●
                    </span>
                  )}
                </th>
                <td>
                  <TypeCell row={row} />
                </td>
                {hasDefault && <td>{row.defaultValue ? <code>{row.defaultValue}</code> : null}</td>}
                <td className="description">
                  {row.description.length > LONG ? (
                    <Clamp>
                      <Inline text={row.description} />
                    </Clamp>
                  ) : (
                    <Inline text={row.description} />
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );

  return (
    <Section
      id="props"
      title="Props"
      count={count}
      tools={
        count > 0 && (
          <>
            <SearchField
              size="row"
              label="Filter props"
              placeholder="Filter props"
              value={query}
              onValueChange={setQuery}
            />
            <span className="tool">
              <Checkbox
                label="Required only"
                checked={requiredOnly}
                onCheckedChange={setRequiredOnly}
              />
            </span>
          </>
        )
      }
    >
      {count === 0 || !variant ? (
        <p className="inline-status">No props.</p>
      ) : (
        <>
          {variants.length > 1 && (
            <Tabs
              id={tabsId}
              label="Variants"
              tabs={variants.map(({ label, rows }, index) => ({
                id: String(index),
                label,
                count: index === active ? shown.length : rows.filter(matches).length,
              }))}
              selected={String(active)}
              onSelect={(id) => setActive(Number(id))}
            />
          )}
          {shown.length === 0 ? (
            <p className="inline-status" role="status">
              {needle ? `No props match “${query.trim()}”.` : 'No required props.'}
            </p>
          ) : variants.length > 1 ? (
            <TabPanel id={tabsId} selected={String(active)}>
              {table}
            </TabPanel>
          ) : (
            table
          )}
          <p className="props-note">
            {variant.rows.some(({ required }) => required) && (
              <>
                <span className="required" aria-hidden="true">
                  ●
                </span>{' '}
                Required.{' '}
              </>
            )}
            {variant.dataAttributes && (
              <>
                Accepts <code>data-*</code> attributes.
              </>
            )}
          </p>
        </>
      )}
    </Section>
  );
}
