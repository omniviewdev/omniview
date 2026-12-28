import {
  PagedPicker,
  Text,
  type PagedPickerDimension,
  type PagedPickerLimit,
  type PagedPickerRaise,
  type PagedPickerResult,
  type PagedPickerSelection,
  type PagedPickerState,
} from '@omniviewdev/kit';
import { useState } from 'react';
import { DIMENSIONS, STATES, makeCatalog, makeRows, type Catalog } from './exampleCatalog';
import styles from './PagedPicker.examples.module.css';

// Each example is a picker written the way a consumer writes it: the caller holds the selection, the catalog answers the picker's calls (here it is in memory, and pages like a provider's does), and what Apply
// reports becomes the selection. The selection starts as one rule, "the defaults". Open the button to use it.

/** The selection of a consumer that has chosen nothing but the defaults. */
const DEFAULTS: PagedPickerSelection = {
  rules: [{ defaultsOnly: true }],
  include: [],
  exclude: [],
};

const say = (result: PagedPickerResult): string => {
  const { rules, include, exclude } = result.selection;
  return `${rules.length} rules, ${include.length} named, ${exclude.length} left out${result.limit === undefined ? '' : `, limit ${result.limit}`}`;
};

type ExampleProps = {
  readonly catalog: Catalog;
  readonly dimensions?: readonly PagedPickerDimension[];
  readonly states?: readonly PagedPickerState[];
  readonly limit?: PagedPickerLimit;
  readonly raiseLimit?: PagedPickerRaise;
};

/** What every example is: the picker, and a line that says what was applied. */
function Example({ catalog, dimensions, states, limit, raiseLimit }: ExampleProps) {
  const [selection, setSelection] = useState(DEFAULTS);
  const [applied, setApplied] = useState('nothing yet');
  const [footer, setFooter] = useState(`${catalog.count(DEFAULTS)} selected`);
  return (
    <div className={styles.scene}>
      <PagedPicker
        label="Items"
        trigger={`${catalog.count(selection)} of ${catalog.size} items`}
        selection={selection}
        loadPage={catalog.loadPage}
        loadFacetValues={catalog.loadFacetValues}
        dimensions={dimensions}
        states={states}
        limit={limit}
        raiseLimit={raiseLimit}
        footer={footer}
        onDraftChange={(draft) => {
          setFooter(`${catalog.count(draft.selection)} selected, not applied yet`);
        }}
        onApply={(result) => {
          setSelection(result.selection);
          setApplied(say(result));
          setFooter(`${catalog.count(result.selection)} selected`);
        }}
        onOpenChange={(open) => {
          if (open) {
            setFooter(`${catalog.count(selection)} selected`);
          }
        }}
      />
      <output className={styles.applied}>
        <Text variant="caption" tone="muted">
          Applied: {applied}
        </Text>
      </output>
    </div>
  );
}

/**
 * A catalog of 340 rows that pages 50 at a time. Type to search (the catalog is asked 150 ms after the last key), narrow by a group or a zone (each lists its values with counts; the zone has sixty, so it
 * offers more), filter by state, tick rows, "Select all N matching" adds the search as one rule, and Apply reports the draft.
 */
export const Facets = () => {
  const [catalog] = useState(() => makeCatalog(makeRows(340, 60), 50));
  return <Example catalog={catalog} dimensions={DIMENSIONS} states={STATES} />;
};

/** A catalog that has not answered: the list says it is loading, and has no row. The request is aborted when the dialog closes. */
export const Loading = () => {
  const [catalog] = useState<Catalog>(() => ({
    size: 340,
    count: () => 0,
    ids: () => [],
    loadFacetValues: async () => ({ values: [] }),
    loadPage: async (_request, signal) =>
      new Promise((_resolve, reject) => {
        signal.addEventListener('abort', () => {
          reject(new DOMException('Aborted', 'AbortError'));
        });
      }),
  }));
  return <Example catalog={catalog} dimensions={DIMENSIONS} states={STATES} />;
};

/** A catalog of 5,000 rows: the list holds 2,000 and the row after them says "Showing 2,000 of 5,000, refine the search". Scroll to the end of the list. */
export const Capped = () => {
  const [catalog] = useState(() => makeCatalog(makeRows(5000, 60), 2000));
  return <Example catalog={catalog} dimensions={DIMENSIONS} />;
};

/** A catalog that fails: the list says why and offers to ask again. */
export const Failed = () => {
  const [catalog] = useState<Catalog>(() => ({
    size: 340,
    count: () => 0,
    ids: () => [],
    loadFacetValues: async () => ({ values: [] }),
    loadPage: async () => {
      throw new Error('The catalog did not answer.');
    },
  }));
  return <Example catalog={catalog} />;
};

/** A catalog with no row: the list says "No matches". */
export const Empty = () => {
  const [catalog] = useState(() => makeCatalog([], 50));
  return <Example catalog={catalog} />;
};

/** A choice that is held to a number: a field with its bounds that takes what was typed on Enter or when it is left, and an action that raises it. Apply reports the number with the selection. */
export const LimitField = () => {
  const [catalog] = useState(() => makeCatalog(makeRows(40, 8), 50));
  return (
    <Example
      catalog={catalog}
      dimensions={DIMENSIONS}
      limit={{ label: 'Active at once', value: 20, min: 1, max: 100 }}
      raiseLimit={{ label: 'Raise limit to 100', value: 100 }}
    />
  );
};

/** Rows in four states, each with its glyph and its word, and the state filter. With a state filter set, "Select all matching" says it cannot (a rule cannot match by state) and "Select the N shown" names the rows. */
export const States = () => {
  const [catalog] = useState(() => makeCatalog(makeRows(40, 8), 50));
  return <Example catalog={catalog} states={STATES} />;
};
