import { Button, Disclosure, ListRows, Notice, Status } from '@omniviewdev/kit';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { catalogueOf, type CatalogueRow } from '../core/advanced';
import { problemLine } from '../core/present';
import { CATALOGUE } from '../words';
import styles from './Page.module.css';

// The pane beside the statement: what the history holds now, as lists a person looks a name up in, and statements to start from. A count is for now. Choosing an example puts its statement in the editor in place of the one that is there; the lists
// are read, not chosen from. A list that was cut, a population that was not observed, a read that failed and one that could not be repeated are each said.

const rowsOf = (rows: readonly CatalogueRow[]) => rows.map((row) => ({ id: row.id, title: row.title, detail: row.detail, meta: String(row.count) }));

function Section({ title, rows, open }: { readonly title: string; readonly rows: readonly CatalogueRow[]; readonly open: boolean }) {
  return (
    <Disclosure title={title} meta={String(rows.length)} defaultOpen={open}>
      <div className={styles.section}>{rows.length === 0 ? <p className={styles.note}>{CATALOGUE.none}</p> : <ListRows label={title} rows={rowsOf(rows)} />}</div>
    </Disclosure>
  );
}

export function Catalogue({ model, state }: { readonly model: GraphModel; readonly state: GraphSnapshot }) {
  const { catalog } = state.advanced;
  switch (catalog.kind) {
    case 'idle':
    case 'loading':
      return (
        <div className={styles.scroll}>
          <Status role="progress">{CATALOGUE.loading}</Status>
        </div>
      );
    case 'failed':
      return (
        <div className={styles.scroll}>
          <Notice
            tone="error"
            title={CATALOGUE.failed.title}
            actions={
              <Button
                size="row"
                onClick={() => {
                  model.retry('catalog');
                }}
              >
                {CATALOGUE.failed.retry}
              </Button>
            }
          >
            {problemLine(catalog.problem)}
          </Notice>
        </div>
      );
    case 'ready': {
      const pane = catalogueOf(catalog.catalog, state.advanced.joins, state.advanced.carriers, state);
      return (
        <div className={styles.scroll}>
          <p className={styles.note}>{CATALOGUE.note}</p>
          {catalog.stale === undefined ? null : (
            <Notice
              tone="warning"
              actions={
                <Button
                  size="row"
                  onClick={() => {
                    model.retry('catalog');
                  }}
                >
                  {CATALOGUE.failed.retry}
                </Button>
              }
            >
              {CATALOGUE.stale}
            </Notice>
          )}
          {pane.notes.map((note) => (
            <Notice key={note.id} tone={note.tone}>
              {note.message}
            </Notice>
          ))}
          <Disclosure title={CATALOGUE.examples} defaultOpen>
            <div className={styles.section}>
              <ListRows
                label={CATALOGUE.examples}
                rows={pane.examples.map((example) => ({
                  id: example.id,
                  title: example.title,
                  detail: example.detail,
                  onActivate: () => {
                    model.setStatement(example.text);
                  },
                }))}
              />
            </div>
          </Disclosure>
          <Section title={CATALOGUE.kinds} rows={pane.kinds} open />
          <Section title={CATALOGUE.relationships} rows={pane.relationships} open={false} />
          <Section title={CATALOGUE.labelKeys} rows={pane.labelKeys} open={false} />
        </div>
      );
    }
  }
}
