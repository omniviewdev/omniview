import { Badge, Button, CellView, Count, ErrorBody, Line, ListRows, ResourceRef, SectionCard, Text, type ListRow } from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import { NotLive } from '../../../shell/core/history/NotLive';
import type { Group, Relationships, Row } from './model';
import type { RelationshipsPort } from './port';
import { createRelationshipsRead, type RelationshipsRequest } from './read';
import type { Refreshes } from './refreshes';
import styles from './RelationshipsSection.module.css';
import { SECTION_ID, TITLE } from './section';
import { FAILED, MARKS, MORE, NOT_READ, NO_PAGE, ROW_MARKS } from './words';

// The Relationships section of a detail page (`host/relationships`): what the object is related to, from the hub, grouped by relationship and by which way it reads from the object, with how many of each. It draws only when it has something to say: an object
// that is related to nothing, as far as could be read, has no section, and an answer that could not read everything says what it did not read and why, by marks, so that "nothing is related" is never told of a read that could not see. A row is a reference to the resource
// it names (the kit's `ResourceRef`): the mark of its kind, its kind and its name, and a link to the page that shows it, whatever plugin serves it, when the window has such a page. The window finds the page (`../resources.ts`); the section only names the resource. A resource that
// is gone is plain text, and one that no page shows says so by a mark and opens nothing. The section follows the history of the connection by the window's follower, as every page does, and never by the clock. How it reads is `read.ts`; what it says is `model.ts`; the words are
// `words.ts`.

/** How many rows of a group show before "Show all". */
const FIRST = 5;

type Props = {
  readonly port: RelationshipsPort;
  readonly request: RelationshipsRequest;
  /** The page's Refresh. */
  readonly refreshes: Refreshes;
};

/** A section for ONE object: another object is another section (the caller keys it by the object's identity), so each reads once when it is drawn. It needs a `LinkProvider`, whose handler opens the resources its rows name. */
export function RelationshipsSection({ port, request, refreshes }: Props) {
  const [read] = useState(() => createRelationshipsRead(port, request));
  useEffect(() => read.start(), [read]);
  useEffect(() => refreshes.subscribe(read.refresh), [refreshes, read]);
  const state = useSyncExternalStore(read.subscribe, read.getSnapshot);
  switch (state.kind) {
    case 'loading':
    case 'missing':
      return null;
    case 'failed':
      return (
        <SectionCard title={TITLE} data-detail-section={SECTION_ID}>
          <ErrorBody
            title={FAILED.title}
            message={state.problem.detail === '' ? undefined : state.problem.detail}
            action={state.problem.retry ? { label: FAILED.retry, onSelect: read.refresh, busy: state.busy } : undefined}
          />
        </SectionCard>
      );
    case 'ready':
      return state.relationships.visible ? <Said relationships={state.relationships} port={port} request={request} /> : null;
  }
}

/** The marks of the section as a whole, in its heading: how it was read, how far to trust it, and whether it is told of changes. */
function Marks({ relationships, port, request }: { readonly relationships: Relationships } & Pick<Props, 'port' | 'request'>) {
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
      <NotLive changes={port.changes} target={{ pluginID: request.plugin, connectionID: request.connection }} />
    </>
  );
}

function Said({ relationships, port, request }: { readonly relationships: Relationships } & Pick<Props, 'port' | 'request'>) {
  const { groups, count, exact, notRead, notReadAtLeast } = relationships;
  return (
    <SectionCard title={TITLE} count={exact ? count : undefined} actions={<Marks relationships={relationships} port={port} request={request} />} data-detail-section={SECTION_ID}>
      {groups.length === 0 && notRead.length === 0 ? null : (
        <div className={styles.body}>
          {groups.map((group) => (
            <GroupRows key={group.id} group={group} atLeast={!exact} />
          ))}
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
function GroupRows({ group, atLeast }: { readonly group: Group; readonly atLeast: boolean }) {
  const [all, setAll] = useState(false);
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
