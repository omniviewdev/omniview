import {
  Badge,
  Button,
  CellView,
  Chip,
  Count,
  ErrorBody,
  GraphViewToggle,
  Icon,
  IconButton,
  KeyValue,
  Line,
  ListRows,
  menuTrigger,
  Popover,
  ResourceRef,
  SectionCard,
  Text,
  type GraphFlowDirection,
  type GraphView,
  type KeyValueRow,
  type ListRow,
} from '@omniviewdev/kit';
import type { GraphShowResultV1 } from '@omniviewdev/runtime/ui/v2';
import { useGraphBinding } from '@omniviewdev/runtime/api';
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { NotLiveMark } from '../../../shell/core/history/NotLive';
import { RELATIONSHIPS_LAYOUTS } from '../../../page/columnLayout/pageLayouts';
import { usePageLayout } from '../../../page/columnLayout/usePageLayout';
import { useLinkedActions } from './LinkedActions';
import { leftOutOf, type Group, type Relationships, type Row, type RowLink } from './model';
import type { RelationshipsPort } from './port';
import {
  useRelationships,
  type Counting,
  type Relisting,
  type RelationshipGraphData,
  type RelationshipsRequest,
} from './read';
import type { Refreshes } from './refreshes';
import { RelationshipGraph } from './RelationshipGraph';
import styles from './RelationshipsSection.module.css';
import { SECTION_ID, TITLE } from './section';
import {
  ACTIONS,
  FAILED,
  GRAPH,
  INDEX,
  LEFT_OUT,
  LINKS,
  MARKS,
  MORE,
  NOT_READ,
  NO_PAGE,
  ROW_MARKS,
  STUBS,
  type MarkWords,
} from './words';

// The Relationships section of a detail page (`host/relationships`): what the object is related to, from the hub, grouped by relationship and by which way it reads from the object, with how many of each. It draws only when it has something to say: an object
// that is related to nothing, as far as could be read, has no section, and an answer that could not read everything says what it did not read and why, by marks, so that "nothing is related" is never told of a read that could not see. A row is a reference to the resource
// it names (the kit's `ResourceRef`): the mark of its kind, its kind and its name, and a link to the page that shows it, whatever plugin serves it, when the window has such a page. The window finds the page (`../pages/resources.ts`); the section only names the resource. A resource that
// is gone is plain text, and one that no page shows says so by a mark and opens nothing. The host keeps what the section draws current, by a watch of the hub that it holds for the window; the section follows nothing itself, and never by the clock. How it reads is
// `read.ts`; what it says is `model.ts`; the words are `words.ts`. A row that names one object also offers that object's actions (`LinkedActions.tsx`), which reads it once, when its menu is opened.

/** How many rows of a group show before "Show all". */
const FIRST = 5;

type Props = {
  readonly port: RelationshipsPort;
  readonly request: RelationshipsRequest;
  /** The page's Refresh. */
  readonly refreshes: Refreshes;
  /** The page shows its object now. */
  readonly present?: boolean | undefined;
  /** The window's history grant for this page's original object, never for a selected neighbour. */
  readonly openInGraph?: (() => GraphShowResultV1) | undefined;
};

/** A section for ONE object: another object is another section (the caller keys it by the object's identity), so each reads once when it is drawn. It needs a `LinkProvider`, whose handler opens the resources its rows name. */
export function RelationshipsSection({ port, request, refreshes, present, openInGraph }: Props) {
  const { state, live, refresh, relisting } = useRelationships(port, request, refreshes, present);
  switch (state.kind) {
    case 'loading':
    case 'waiting':
    // The object is there, on the page: what is recorded has nothing to add yet.
    case 'unlisted':
    case 'missing':
    // A kind the host has no live relationships for has no section: there is nothing to draw, and a card that says so is one a person reads for nothing.
    case 'outside':
      return null;
    case 'failed':
      return (
        <SectionCard title={TITLE} pad data-detail-section={SECTION_ID}>
          <ErrorBody
            title={FAILED.title}
            message={FAILED.message(state.problem.code, state.problem.detail, state.problem.reason)}
            action={
              state.problem.retry
                ? { label: FAILED.retry, onSelect: refresh, busy: state.busy }
                : undefined
            }
          />
        </SectionCard>
      );
    case 'ready':
      return state.relationships.visible ? (
        <Said
          port={port}
          refreshes={refreshes}
          relationships={state.relationships}
          graph={state.graph}
          counting={state.counting}
          live={live}
          relisting={relisting}
          openInGraph={openInGraph}
        />
      ) : null;
  }
}

/** One mark: a glyph whose name is its tip, or, `worded`, the glyph with its name. */
export function Mark({
  worded,
  ...badge
}: MarkWords & {
  readonly worded: boolean | undefined;
  readonly tone?: 'warning' | undefined;
  readonly count?: number | undefined;
  readonly atLeast?: boolean | undefined;
  readonly spin?: boolean | undefined;
}) {
  const { label, icon, tone, count, atLeast } = badge;
  return worded === true ? (
    <Chip icon={icon} tone={tone ?? 'neutral'}>
      {count === undefined ? label : `${label}: ${String(count)}${atLeast === true ? '+' : ''}`}
    </Chip>
  ) : (
    <Badge {...badge} />
  );
}

/** The marks of the section as a whole, in its heading: how it was read, how far to trust it, and whether it is told of changes. */
export function Marks({
  relationships,
  live: current,
  relisting,
  worded,
}: {
  readonly relationships: Relationships;
  readonly live: boolean;
  readonly relisting: Relisting;
  /** The names of the marks are drawn: where there is room for them, and no card that stands around them. */
  readonly worded?: boolean | undefined;
}) {
  const { live, cut, partial, skipped, count, gone } = relationships;
  return (
    <>
      <IndexMarks relationships={relationships} relisting={relisting} worded={worded} />
      {gone === undefined ? null : <Mark {...ROW_MARKS[gone]} worded={worded} tone="warning" />}
      {live ? <Mark {...MARKS.live} worded={worded} /> : null}
      {cut.length === 0 ? null : (
        <Mark {...MARKS.cut(cut)} worded={worded} tone="warning" count={count} atLeast />
      )}
      {partial ? <Mark {...MARKS.partial} worded={worded} tone="warning" /> : null}
      {skipped.map(({ reason, connections }) => (
        <Mark
          key={reason}
          {...MARKS.skipped[reason]}
          worded={worded}
          tone="warning"
          count={connections}
        />
      ))}
      <NotLiveMark live={current} />
    </>
  );
}

/** What came of the ask to list again: when it runs, where the host keeps it, or that a call failed. */
export function RelistMarks({
  relisting,
  worded,
}: {
  readonly relisting: Relisting;
  readonly worded: boolean | undefined;
}) {
  return (
    <>
      {relisting.scheduled === undefined ? null : (
        <span className={styles.meta} data-relist="scheduled">
          <Mark {...INDEX.scheduled} worded={worded} />
          {relisting.scheduled.until === undefined ? null : (
            <CellView cell={relisting.scheduled.until} />
          )}
        </span>
      )}
      {relisting.failed ? <Mark {...INDEX.failed} worded={worded} tone="warning" /> : null}
    </>
  );
}

/**
 * What the host's index of keys says of the types whose links the section may be missing, and the person's ask to list them again. The keys of a connection are not all listed yet, or the last list failed (`Links incomplete`), or a type that nothing keeps current is as
 * of a time (`Links as of`); the references that matched no resource the caller may read are counted and never named. A connection with such a type may be asked to list again, once for each press: what came of it is said beside them (`RelistMarks`).
 */
function IndexMarks({
  relationships,
  relisting,
  worded,
}: {
  readonly relationships: Relationships;
  readonly relisting: Relisting;
  readonly worded: boolean | undefined;
}) {
  const { indexing, relistable, unmatched } = relationships;
  return (
    <>
      {indexing.map((mark) => (
        <span key={mark.key} className={styles.meta} data-index-state={mark.state}>
          <Mark
            {...(mark.resources === true ? INDEX.asOf : INDEX.states[mark.state])}
            worded={worded}
            tone={mark.state === 'failed' || mark.stale ? 'warning' : undefined}
            spin={mark.state === 'building'}
          />
          {mark.listedAt === undefined || mark.state !== 'as-of' ? null : (
            <CellView cell={mark.listedAt} />
          )}
        </span>
      ))}
      {unmatched === 0 ? null : <Mark {...INDEX.unmatched} worded={worded} count={unmatched} />}
      <RelistMarks relisting={relisting} worded={worded} />
      {relistable.length === 0 ? null : (
        <IconButton
          icon="refresh"
          label={INDEX.refresh}
          size="row"
          busy={relisting.busy}
          onClick={() => {
            void relisting.ask(relistable);
          }}
        />
      )}
    </>
  );
}

/** What the popover of one link says: the key that joined the two resources, its value when the host tells it, the second key of a rule of a pair, the rule, how sure the link is and since when. It is the link's own edge, as the answer holds it. */
function whyOf(link: RowLink): KeyValueRow[] {
  const { also } = link;
  return [
    { id: 'reason', label: LINKS.parts.reason, value: LINKS.reason },
    { id: 'key', label: LINKS.parts.key, value: link.kind, mono: true },
    ...(link.value === undefined
      ? []
      : [{ id: 'value', label: LINKS.parts.value, value: link.value, mono: true }]),
    ...(also === undefined
      ? []
      : [
          {
            id: 'also',
            label: LINKS.parts.also,
            value: also.value === undefined ? also.kind : `${also.kind} · ${also.value}`,
            mono: true,
          },
        ]),
    { id: 'rule', label: LINKS.parts.rule, value: link.rule, mono: true },
    { id: 'strength', label: LINKS.parts.strength, value: LINKS.strength[link.strength] },
    ...(link.since === undefined
      ? []
      : [{ id: 'since', label: LINKS.parts.since, value: <CellView cell={link.since} /> }]),
  ];
}

/** How a row that keys made matched: the mark of the key that joined it (and how many more), which opens why, and whether it is only probable or the resources it is the same as disagree. */
function LinkMarks({ row }: { readonly row: Row }) {
  const [first, ...rest] = row.links;
  if (first === undefined) {
    return null;
  }

  return (
    <>
      {row.probable ? <Badge {...LINKS.probable} tone="warning" /> : null}
      {row.links.some((one) => one.conflict) ? <Badge {...LINKS.conflict} tone="warning" /> : null}
      <Popover
        label={LINKS.whyOf(first.kind)}
        face={
          <>
            <Icon name="link" size={12} />
            {first.kind}
            {rest.length === 0 ? null : ` +${String(rest.length)}`}
          </>
        }
      >
        {row.links.map((one) => (
          <div key={`${one.kind}\u0000${one.rule}\u0000${one.also?.kind ?? ''}`}>
            <KeyValue rows={whyOf(one)} />
            {one.strength === 'weak' ? (
              <Text as="p" variant="caption" tone="muted">
                {LINKS.probableSentence}
              </Text>
            ) : null}
          </div>
        ))}
      </Popover>
    </>
  );
}

type SaidProps = Pick<Props, 'openInGraph' | 'port' | 'refreshes'> & {
  readonly relationships: Relationships;
  readonly graph: RelationshipGraphData | undefined;
  readonly counting: Counting | undefined;
  readonly live: boolean;
  readonly relisting: Relisting;
};

function Said({
  port,
  refreshes,
  relationships,
  live,
  graph,
  counting,
  relisting,
  openInGraph,
}: SaidProps) {
  const { groups, count, exact, notRead, notReadAtLeast, stubs } = relationships;
  const linked = useLinkedActions(port, groups);
  // Graph or List is the person's, kept for every such section. L and the canvas's reductions ask for the full text alternative, including rows beyond "Show all": that is this section's, and changes nothing that is kept.
  const { layout, choose } = usePageLayout(RELATIONSHIPS_LAYOUTS);
  const [expanded, setExpanded] = useState(false);
  const view = expanded ? 'expanded' : layout;
  const setView = (next: GraphView) => {
    setExpanded(false);
    choose(next);
  };

  const [direction, setDirection] = useState<GraphFlowDirection>();
  // The graph is withheld for a moment while the answer is paused or read again (the window out of sight, a resynchronisation). Once there was one, the switch stays and the list that stands in for the drawn graph takes its seat, so that the card keeps its size.
  const [graphed, setGraphed] = useState(false);
  if (graph !== undefined && !graphed) {
    setGraphed(true);
  }

  // Nothing related is nothing to draw, now or in a moment: no switch and no seat is kept for it.
  const kept = graphed && groups.length > 0;

  const actions = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (view === 'expanded') {
      actions.current?.querySelector<HTMLElement>('[role="radio"][aria-checked="true"]')?.focus();
    }
  }, [view]);

  const controls = (
    <div className={styles.actions} ref={actions}>
      <Marks relationships={relationships} live={live} relisting={relisting} />
      {view === undefined || (graph === undefined && !kept && view === 'list') ? null : (
        <GraphViewToggle
          label={GRAPH.view}
          view={view === 'graph' ? 'graph' : 'list'}
          onViewChange={setView}
        />
      )}
    </div>
  );
  const lists = groups.map((group) => (
    <GroupRows
      key={group.id}
      group={group}
      atLeast={!exact}
      expanded={view === 'expanded'}
      menu={linked.menu}
    />
  ));
  return (
    <SectionCard
      title={TITLE}
      count={exact ? count : undefined}
      actions={controls}
      data-detail-section={SECTION_ID}
    >
      {view === undefined ||
      (groups.length === 0 && notRead.length === 0 && stubs.length === 0) ? null : (
        <div className={styles.body}>
          {/* The graph is withheld while the answer is paused or being read again, never the relationships: the list stands in, and the choice of the person is kept for when the graph can be drawn. */}
          {view !== 'graph' || (graph === undefined && !kept) ? (
            lists
          ) : graph === undefined ? (
            <div className={styles.standIn} data-graph-seat="">
              {lists}
            </div>
          ) : (
            <RelationshipGraph
              data={graph}
              refreshes={refreshes}
              direction={direction}
              onDirectionChange={setDirection}
              onViewChange={(next) => {
                setExpanded(next === 'list');
              }}
              openInGraph={openInGraph}
              rowOf={(row) => rowOf(row, linked.menu)}
            />
          )}
          {stubs.length === 0 ? null : (
            <section className={styles.group} aria-label={STUBS.title} data-relationship="stubs">
              <Line as="div" gap={8}>
                <Text as="h3" variant="title">
                  {STUBS.title}
                </Text>
              </Line>
              <ListRows
                label={STUBS.title}
                rows={stubs.map((stub): ListRow => ({
                  id: stub.key,
                  title: <ResourceRef kind={stub.kind} type={stub.type} state="stub" />,
                  meta: <Badge {...STUBS.mark} />,
                }))}
              />
            </section>
          )}
          {counting === undefined ? null : (
            <LeftOutKinds counting={counting} shown={relationships.shown} refreshes={refreshes} />
          )}
          <NotReadKinds notRead={notRead} atLeast={notReadAtLeast} />
        </div>
      )}
      {linked.reader}
    </SectionCard>
  );
}

/** The kinds that were not read, each with why: nothing where every one was. */
export function NotReadKinds({
  notRead,
  atLeast,
}: {
  readonly notRead: Relationships['notRead'];
  readonly atLeast: boolean;
}) {
  return notRead.length === 0 ? null : (
    <section className={styles.group} aria-label={NOT_READ.title}>
      <Line as="div" gap={8}>
        <Text as="h3" variant="title">
          {NOT_READ.title}
        </Text>
        <Count value={notRead.length} atLeast={atLeast} />
      </Line>
      <ListRows
        label={NOT_READ.title}
        rows={notRead.map((item): ListRow => ({
          id: item.key,
          title: item.name,
          meta: <Badge {...NOT_READ.reasons[item.reason]} tone="warning" />,
        }))}
      />
    </section>
  );
}

/** The kinds that a bound cut from what is listed, with how many there are of each: the host counts them apart, once the answer says that it was cut. Nothing is said until it has answered. */
export function LeftOutKinds({
  counting,
  shown,
  refreshes,
}: {
  readonly counting: Counting;
  readonly shown: Relationships['shown'];
  readonly refreshes: Refreshes;
}) {
  const { data, state, refresh } = useGraphBinding(counting.binding);
  useEffect(
    () =>
      refreshes.subscribe(() => {
        void refresh().catch(() => undefined);
      }),
    [refreshes, refresh],
  );
  if (data === undefined && (state.phase === 'loading' || state.phase === 'idle')) {
    return null;
  }

  // While the view is read again it holds the count that it had.
  const counts =
    state.phase === 'ready' || state.phase === 'loading' || state.phase === 'idle'
      ? data?.counts
      : undefined;
  const kinds = leftOutOf(shown, counts, counting.names, counting.walk);
  return (
    <section className={styles.group} aria-label={LEFT_OUT.title}>
      <Line as="div" gap={8}>
        <Text as="h3" variant="title">
          {LEFT_OUT.title}
        </Text>
      </Line>
      {kinds === undefined ? (
        <Text tone="muted">{LEFT_OUT.unknown}</Text>
      ) : (
        <ListRows
          label={LEFT_OUT.title}
          rows={kinds.map((kind): ListRow => ({
            id: kind.type,
            title: kind.name,
            meta: <Text tone="muted">{LEFT_OUT.of(kind)}</Text>,
          }))}
        />
      )}
      {kinds !== undefined && counts?.total?.atLeast === true ? (
        <Text tone="muted">{LEFT_OUT.more}</Text>
      ) : null}
    </section>
  );
}

/** What stands in by the levels a resource is drawn under its owners: each level is a wrapper inside the one above it, and each wrapper is one step in (`.indent`). A resource of no owner has none. */
function Indented({
  depth,
  children,
}: {
  readonly depth: number;
  readonly children: ReactNode;
}): ReactNode {
  return depth === 0 ? (
    children
  ) : (
    <span className={styles.indent} data-indent>
      <Indented depth={depth - 1}>{children}</Indented>
    </span>
  );
}

/**
 * A row of the kit's list: a reference to the resource (the mark of its kind, its kind and its name, a link to its page when the window has one), then where it is and how it is related, on the same line, and, at the end, what stands of it and since when. Every cell but the reference is the
 * kit's `CellView`, which keeps an age current by the page's one age clock. The reference is the row's one control, and the marks after it are Tab stops of their own, so that what they say can be reached.
 */
export function rowOf(row: Row, menu: string | undefined): ListRow {
  return {
    id: row.key,
    aside:
      menu === undefined || !row.acts ? undefined : (
        <IconButton
          icon="ellipsis"
          label={ACTIONS.of(row.name)}
          variant="ghost"
          size="row"
          {...menuTrigger(menu, row.key)}
        />
      ),
    title: (
      <Indented depth={row.depth}>
        <span className={styles.title}>
          <ResourceRef
            kind={row.kind}
            name={row.name}
            visual={row.visual.visual}
            type={row.visual.type}
            target={row.resource === undefined ? undefined : { resource: row.resource }}
            unavailable={NO_PAGE}
          />
          {row.detail === undefined ? null : (
            <span className={styles.detail} data-relationship-detail="">
              <CellView cell={row.detail} />
            </span>
          )}
        </span>
      </Indented>
    ),
    meta:
      row.states.length === 0 &&
      !row.live &&
      row.since === undefined &&
      row.links.length === 0 ? undefined : (
        <span className={styles.meta}>
          <LinkMarks row={row} />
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
function GroupRows({
  group,
  atLeast,
  expanded,
  menu,
}: {
  readonly group: Group;
  readonly atLeast: boolean;
  readonly expanded: boolean;
  readonly menu: string | undefined;
}) {
  const [all, setAll] = useState(expanded);
  const more = group.rows.length > FIRST;
  return (
    <section
      className={styles.group}
      aria-label={group.label}
      data-relationship={group.type}
      data-reading={group.reading}
    >
      <div className={styles.head}>
        <Line as="div" gap={8}>
          <Text as="h3" variant="title">
            {group.label}
          </Text>
          <Count value={group.count} atLeast={atLeast} />
        </Line>
      </div>
      <ListRows
        label={group.label}
        rows={(all ? group.rows : group.rows.slice(0, FIRST)).map((row) => rowOf(row, menu))}
      />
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
