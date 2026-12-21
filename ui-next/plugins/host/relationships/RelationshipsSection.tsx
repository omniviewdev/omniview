import { Badge, Button, CellView, Count, ErrorBody, GraphViewToggle, Line, ListRows, ResourceRef, SectionCard, Text, type GraphFlowDirection, type GraphView, type ListRow } from '@omniviewdev/kit';
import type { HistoryShowResultV1 } from '@omniviewdev/runtime/ui/v2';
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { NotLiveMark } from '../../../shell/core/history/NotLive';
import type { Group, Relationships, Row } from './model';
import type { RelationshipsPort } from './port';
import { useRelationships, type RelationshipGraphData, type RelationshipsRequest } from './read';
import type { Refreshes } from './refreshes';
import { RelationshipGraph } from './RelationshipGraph';
import styles from './RelationshipsSection.module.css';
import { SECTION_ID, TITLE } from './section';
import { FAILED, GRAPH, MARKS, MORE, NOT_READ, NO_PAGE, ROW_MARKS } from './words';

// The Relationships section of a detail page (`host/relationships`): what the object is related to, from the hub, grouped by relationship and by which way it reads from the object, with how many of each. It draws only when it has something to say: an object
// that is related to nothing, as far as could be read, has no section, and an answer that could not read everything says what it did not read and why, by marks, so that "nothing is related" is never told of a read that could not see. A row is a reference to the resource
// it names (the kit's `ResourceRef`): the mark of its kind, its kind and its name, and a link to the page that shows it, whatever plugin serves it, when the window has such a page. The window finds the page (`../resources.ts`); the section only names the resource. A resource that
// is gone is plain text, and one that no page shows says so by a mark and opens nothing. The host keeps what the section draws current, by a watch of the hub that it holds for the window; the section follows nothing itself, and never by the clock. How it reads is
// `read.ts`; what it says is `model.ts`; the words are `words.ts`.

/** How many rows of a group show before "Show all". */
const FIRST = 5;

type Props = {
  readonly port: RelationshipsPort;
  readonly request: RelationshipsRequest;
  /** The page's Refresh. */
  readonly refreshes: Refreshes;
  /** The window's history grant for this page's original object, never for a selected neighbour. */
  readonly openInGraph?: (() => HistoryShowResultV1) | undefined;
};

/** A section for ONE object: another object is another section (the caller keys it by the object's identity), so each reads once when it is drawn. It needs a `LinkProvider`, whose handler opens the resources its rows name. */
export function RelationshipsSection({ port, request, refreshes, openInGraph }: Props) {
  const { state, live, refresh } = useRelationships(port, request, refreshes);
  switch (state.kind) {
    case 'loading':
    case 'missing':
      return null;
    case 'failed':
      return (
        <SectionCard title={TITLE} data-detail-section={SECTION_ID}>
          <ErrorBody
            title={FAILED.title}
            message={FAILED.message(state.problem.code, state.problem.detail, state.problem.reason)}
            action={state.problem.retry ? { label: FAILED.retry, onSelect: refresh, busy: state.busy } : undefined}
          />
        </SectionCard>
      );
    case 'ready':
      return state.relationships.visible ? <Said relationships={state.relationships} graph={state.graph} live={live} openInGraph={openInGraph} /> : null;
  }
}

/** The marks of the section as a whole, in its heading: how it was read, how far to trust it, and whether it is told of changes. */
function Marks({ relationships, live: current }: { readonly relationships: Relationships; readonly live: boolean }) {
  const { live, cut, partial, skipped, count, gone } = relationships;
  return (
    <>
      {gone === undefined ? null : <Badge {...ROW_MARKS[gone]} tone="warning" />}
      {live ? <Badge {...MARKS.live} /> : null}
      {cut.length === 0 ? null : <Badge {...MARKS.cut(cut)} tone="warning" count={count} atLeast />}
      {partial ? <Badge {...MARKS.partial} tone="warning" /> : null}
      {skipped.map(({ reason, connections }) => (
        <Badge key={reason} {...MARKS.skipped[reason]} tone="warning" count={connections} />
      ))}
      <NotLiveMark live={current} />
    </>
  );
}

type SaidProps = Pick<Props, 'openInGraph'> & {
  readonly relationships: Relationships;
  readonly graph: RelationshipGraphData | undefined;
  readonly live: boolean;
};

function Said({ relationships, live, graph, openInGraph }: SaidProps) {
  const { groups, count, exact, notRead, notReadAtLeast } = relationships;
  // L and the canvas's reductions ask for the full text alternative, including rows beyond "Show all".
  const [view, setView] = useState<GraphView | 'expanded'>('list');
  const [direction, setDirection] = useState<GraphFlowDirection>();
  const actions = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (view === 'expanded') {
      actions.current?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]')?.focus();
    }
  }, [view]);

  const controls = (
    <div className={styles.actions} ref={actions}>
      <Marks relationships={relationships} live={live} />
      {graph === undefined && view === 'list' ? null : <GraphViewToggle label={GRAPH.view} view={view === 'graph' ? 'graph' : 'list'} onViewChange={setView} />}
    </div>
  );
  return (
    <SectionCard title={TITLE} count={exact ? count : undefined} actions={controls} data-detail-section={SECTION_ID}>
      {groups.length === 0 && notRead.length === 0 ? null : (
        <div className={styles.body}>
          {/* The graph is withheld while the answer is paused or being read again, never the relationships: the list stands in, and the choice of the person is kept for when the graph can be drawn. */}
          {view !== 'graph' || graph === undefined ? groups.map((group) => (
            <GroupRows key={group.id} group={group} atLeast={!exact} expanded={view === 'expanded'} />
          )) : (
            <RelationshipGraph
              data={graph}
              direction={direction}
              onDirectionChange={setDirection}
              onViewChange={(next) => {
                setView(next === 'list' ? 'expanded' : next); 
              }}
              openInGraph={openInGraph}
              rowOf={rowOf}
            />
          )}
          {notRead.length === 0 ? null : (
            <section className={styles.group} aria-label={NOT_READ.title}>
              <Line as="div" gap={8}>
                <Text as="h3" variant="title">
                  {NOT_READ.title}
                </Text>
                <Count value={notRead.length} atLeast={notReadAtLeast} />
              </Line>
              <ListRows
                label={NOT_READ.title}
                rows={notRead.map((item): ListRow => ({ id: item.key, title: item.name, meta: <Badge {...NOT_READ.reasons[item.reason]} tone="warning" /> }))}
              />
            </section>
          )}
        </div>
      )}
    </SectionCard>
  );
}

/** What stands in by the levels a resource is drawn under its owners: each level is a wrapper inside the one above it, and each wrapper is one step in (`.indent`). A resource of no owner has none. */
function Indented({ depth, children }: { readonly depth: number; readonly children: ReactNode }): ReactNode {
  return depth === 0 ? (
    children
  ) : (
    <span className={styles.indent} data-indent>
      <Indented depth={depth - 1}>{children}</Indented>
    </span>
  );
}

/**
 * A row of the kit's list: a reference to the resource (the mark of its kind, its kind and its name, a link to its page when the window has one), over where it is and how it is related, and, at the end, what stands of it and since when. Every cell but the reference is the
 * kit's `CellView`, which keeps an age current by the page's one age clock. The reference is the row's one control, and the marks after it are Tab stops of their own, so that what they say can be reached.
 */
function rowOf(row: Row): ListRow {
  return {
    id: row.key,
    title: (
      <Indented depth={row.depth}>
        <ResourceRef kind={row.kind} name={row.name} visual={row.visual.visual} type={row.visual.type} target={row.resource === undefined ? undefined : { resource: row.resource }} unavailable={NO_PAGE} />
      </Indented>
    ),
    detail:
      row.detail === undefined ? undefined : (
        <Indented depth={row.depth}>
          <CellView cell={row.detail} />
        </Indented>
      ),
    meta:
      row.states.length === 0 && !row.live && row.since === undefined ? undefined : (
        <span className={styles.meta}>
          {row.live ? <Badge {...MARKS.live} /> : null}
          {row.states.map((state) => (
            <Badge key={state} {...ROW_MARKS[state]} />
          ))}
          {row.since === undefined ? null : <CellView cell={row.since} />}
        </span>
      ),
    removed: row.removed,
  };
}

/** One relationship read one way: its words and its count over its first rows, and the button that shows the rest. */
function GroupRows({ group, atLeast, expanded }: { readonly group: Group; readonly atLeast: boolean; readonly expanded: boolean }) {
  const [all, setAll] = useState(expanded);
  const more = group.rows.length > FIRST;
  return (
    <section className={styles.group} aria-label={group.label} data-relationship={group.type} data-reading={group.reading}>
      <div className={styles.head}>
        <Line as="div" gap={8}>
          <Text as="h3" variant="title">
            {group.label}
          </Text>
          <Count value={group.count} atLeast={atLeast} />
        </Line>
      </div>
      <ListRows label={group.label} rows={(all ? group.rows : group.rows.slice(0, FIRST)).map(rowOf)} />
      {more ? (
        <span className={styles.more}>
          <Button
            variant="ghost"
            size="row"
            aria-expanded={all}
            onClick={() => {
              setAll(!all);
            }}
          >
            {all ? MORE.fewer : MORE.show(group.count)}
          </Button>
        </span>
      ) : null}
    </section>
  );
}
