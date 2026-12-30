import {
  Badge,
  Button,
  Count,
  Disclosure,
  EmptyState,
  ListRows,
  MissingValue,
  Status,
  type BadgeProps,
} from '@omniviewdev/kit';
import { useState } from 'react';
import type { GraphModel, GraphSnapshot } from '../core/model';
import {
  catalogueOf,
  replacesUnrun,
  type Catalogue as Pane,
  type CatalogueRow,
} from '../core/query';
import { problemLine } from '../core/present';
import { CATALOGUE, STATEMENT } from '../words';
import styles from './Page.module.css';
import { Screen } from './States';
import { Question } from '../../shell/Question';

// The pane beside the statement: what the history holds now, as lists a person looks a name up in, and statements to start from. Choosing an example puts its statement in the editor in place of the one that is there, and asks first when that text was edited and has not
// run (a dialog, which may say it); the lists are read, not chosen from. A list that was cut, a population that was not observed, the relationships that are not recorded and a read that could not be repeated are each a mark above the lists, and a read that
// failed is a glyph and a title. No sentence stands in the pane, and a tip is a name.

const rowsOf = (rows: readonly CatalogueRow[]) =>
  rows.map((row) => ({
    id: row.id,
    title: row.title,
    detail: row.detail,
    meta: <Count value={row.count} />,
  }));

/** What a note of the lists is drawn as: a glyph, its name, and the number it holds; its sentence is read to assistive technology, and drawn nowhere. */
function markOf(note: Pane['notes'][number]): BadgeProps {
  switch (note.id) {
    case 'cut':
      return {
        icon: 'status-warning',
        tone: 'warning',
        count: note.count,
        atLeast: true,
        label: note.title,
        description: note.message,
      };
    case 'partial':
      return { icon: 'circle-half', tone: 'warning', label: note.title, description: note.message };
    case 'unrecorded':
      return { icon: 'eye-off', count: note.count, label: note.title, description: note.message };
  }
}

function Section({
  title,
  rows,
  open,
}: {
  readonly title: string;
  readonly rows: readonly CatalogueRow[];
  readonly open: boolean;
}) {
  return (
    <Disclosure title={title} count={rows.length} defaultOpen={open}>
      <div className={styles.section}>
        {rows.length === 0 ? (
          <MissingValue name={CATALOGUE.none} />
        ) : (
          <ListRows label={title} rows={rowsOf(rows)} />
        )}
      </div>
    </Disclosure>
  );
}

export function Catalogue({
  model,
  state,
}: {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
}) {
  const { catalog } = state.query;
  // The example that waits for the person's word, while it would take the place of text that was edited and has not run.
  const [pending, setPending] = useState<string | undefined>();
  const retry = () => {
    model.retry('catalog');
  };

  switch (catalog.kind) {
    case 'idle':
    case 'loading':
      return (
        <div className={styles.scroll} data-ov-scrolls="pane">
          <Status role="progress">{CATALOGUE.loading}</Status>
        </div>
      );
    case 'failed':
      return (
        <div className={styles.scroll} data-ov-scrolls="pane">
          <Screen
            compact
            description={`${CATALOGUE.failed.description} ${problemLine(catalog.problem)}`}
          >
            <EmptyState
              compact
              icon="triangle-alert"
              title={CATALOGUE.failed.title}
              action={{ label: CATALOGUE.failed.retry, onSelect: retry }}
            />
          </Screen>
        </div>
      );
    case 'ready': {
      const pane = catalogueOf(catalog.catalog, state.query.joins, state.query.carriers, state);
      const marks: BadgeProps[] = [
        ...(catalog.stale === undefined
          ? []
          : [{ icon: 'clock' as const, tone: 'warning' as const, ...CATALOGUE.stale }]),
        ...pane.notes.map(markOf),
      ];
      return (
        <div className={styles.scroll} data-ov-scrolls="pane">
          {marks.length === 0 ? null : (
            <div className={styles.catalogueMarks} data-graph-part="catalogue-marks">
              {marks.map((mark) => (
                <Badge key={`${mark.icon ?? ''}:${mark.label}`} {...mark} />
              ))}
              {catalog.stale === undefined ? null : (
                <Button size="row" onClick={retry}>
                  {CATALOGUE.failed.retry}
                </Button>
              )}
            </div>
          )}
          <Disclosure title={CATALOGUE.examples} defaultOpen>
            <div className={styles.section}>
              <ListRows
                label={CATALOGUE.examples}
                rows={pane.examples.map((example) => ({
                  id: example.id,
                  title: example.title,
                  onActivate: () => {
                    if (replacesUnrun(state.query)) {
                      setPending(example.text);
                    } else {
                      model.setStatement(example.text);
                    }
                  },
                }))}
              />
            </div>
          </Disclosure>
          <Section title={CATALOGUE.kinds} rows={pane.kinds} open />
          <Section title={CATALOGUE.relationships} rows={pane.relationships} open={false} />
          <Section title={CATALOGUE.labelKeys} rows={pane.labelKeys} open={false} />
          {pending === undefined ? null : (
            <Question
              of="query text"
              title={STATEMENT.replace.title}
              icon="code"
              message={STATEMENT.replace.message}
              confirmLabel={STATEMENT.replace.confirm}
              onConfirm={() => {
                model.setStatement(pending);
                setPending(undefined);
              }}
              onCancel={() => {
                setPending(undefined);
              }}
            />
          )}
        </div>
      );
    }
  }
}
