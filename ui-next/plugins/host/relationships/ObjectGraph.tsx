import {
  EmptyBody,
  ErrorBody,
  formatUnit,
  GraphCanvas,
  ListRows,
  LoadingRegion,
  Notice,
  parseInstant,
  type GraphFlowDirection,
  type GraphView,
} from '@omniviewdev/kit';
import { openResource, sceneOf, visualOf } from '@omniviewdev/runtime/api';
import type { GraphNode } from '@omniviewdev/runtime/models';
import type { GraphShowResultV1 } from '@omniviewdev/runtime/ui/v2';
import { useMemo, useState } from 'react';
import type { GraphAsk } from '../../../page';
import { CANVAS, SCENE_WORDS, STATUS_LINE } from '../../../graph/words';
import { idOf, kindNamesOf, nodeRowsOf, type Relationships, type Row } from './model';
import { relationshipsPortOf, type RelationshipsSlotProps } from './port';
import {
  useRelationships,
  type Counting,
  type RelationshipGraphData,
  type Relisting,
} from './read';
import { OF_OBJECT } from './lenses';
import { canContinue, cardsOf, useStatuses, type Statuses } from './RelationshipGraph';
import {
  LeftOutKinds,
  Mark,
  Marks,
  NotReadKinds,
  RelistMarks,
  rowOf,
} from './RelationshipsSection';
import styles from './RelationshipsSection.module.css';
import { graphOf } from './section';
import { FAILED, GRAPH, OBJECT_GRAPH, OUTSIDE } from './words';

// The graph of a page's own object in a tab of the page (`DetailTabContent` of kind `graph`): the object, what its relationships reach in the steps the page asks for, and the relationships between them. It is read as the Relationships section is (`read.ts`: one binding that the
// host keeps current, read again with the page's Refresh, the probable links only for a person who turned them on) and says what it could not read in the section's words. The section draws one step and the rows of it; this draws every step, so a card is made from the
// resource and not from a relationship of the centre.

const NONE: ReadonlySet<string> = new Set();
/** Why a key of a resource is not known, where a link could have come of it. One that names nothing (`unresolved`) could not. */
const KEYS_NOT_KNOWN: ReadonlySet<string> = new Set(['unread', 'overCap', 'tooLong', 'withheld']);

type Props = RelationshipsSlotProps & { readonly asked: GraphAsk };

export default function ObjectGraph({ source, request, refreshes, present, show, asked }: Props) {
  const { state, live, refresh, relistAndRead, relisting } = useRelationships(
    relationshipsPortOf(source),
    request,
    refreshes,
    present,
  );
  switch (state.kind) {
    case 'loading':
      return <LoadingRegion label={graphOf(asked.name)} />;
    case 'waiting':
      return <EmptyBody busy {...OBJECT_GRAPH.waiting} />;
    case 'unlisted':
      return <Unlisted relisting={relisting} onRetry={relistAndRead} />;
    case 'missing':
      return <EmptyBody {...OBJECT_GRAPH.missing} />;
    case 'outside':
      return <EmptyBody title={OBJECT_GRAPH.outside} hint={OUTSIDE} />;
    case 'failed':
      return (
        <ErrorBody
          title={OBJECT_GRAPH.failed}
          message={FAILED.message(state.problem.code, state.problem.detail, state.problem.reason)}
          action={
            state.problem.retry
              ? { label: FAILED.retry, onSelect: refresh, busy: state.busy }
              : undefined
          }
        />
      );
    case 'ready':
      return state.graph === undefined ? (
        <Unlisted relisting={relisting} onRetry={relistAndRead} />
      ) : (
        <Drawn
          data={state.graph}
          relationships={state.relationships}
          counting={state.counting}
          live={live}
          onRetry={relistAndRead}
          relisting={relisting}
          refreshes={refreshes}
          openInGraph={show === undefined ? undefined : () => show(request.reference)}
          asked={asked}
        />
      );
  }
}

/** The scene of a walk, with a row for each of its resources but the centre, which is the page's own and opens nothing. */
function drawingOf(
  { request, answer, names, others, called, recorded, packs }: RelationshipGraphData,
  statuses: Statuses,
  centreName: string,
  live: boolean,
) {
  const kindOf = kindNamesOf(answer, names, others);
  const held = new Map<string, GraphNode>();
  const facts = new Map(
    recorded?.nodes.flatMap((node) =>
      node.stub === undefined ? [[idOf(node), node] as const] : [],
    ),
  );
  // Two connections can hold a resource of one address each: a card is of one resource of one connection.
  const nodes = answer.nodes.map((node) => {
    if (node.stub !== undefined) {
      return node;
    }

    const id = idOf(node);
    held.set(id, node);
    const known = facts.get(id);
    return {
      ...node,
      attributes: known?.attributes,
      // The facts are of a read of their own. What one says is missing may be named by them only while they are of an answer that says so too.
      unanswered: node.unanswered?.filter((one) => known?.unanswered?.includes(one) === true),
      resource: { ...node.resource, addressKey: id },
    };
  });
  const scene = sceneOf(
    { ...answer, nodes },
    {
      hiddenKinds: NONE,
      hiddenRelationships: NONE,
      showRemoved: true,
      kindName: (type) => names.get(type) ?? type,
      words: SCENE_WORDS,
      layout: 'flow',
      lens: OF_OBJECT,
      graphVisuals: packs,
      formatUnit,
      parseInstant,
      pictureAt: recorded?.settled,
      missing: live,
    },
  );
  const rows = new Map<string, Row>();
  for (const [index, row] of nodeRowsOf(answer, kindOf, called).entries()) {
    const node = answer.nodes[index];
    if (row !== undefined && node !== undefined && index > 0) {
      rows.set(idOf(node), row);
    }
  }

  const cards = cardsOf(scene, rows, statuses, { dock: false });
  return {
    drawing: {
      nodes: cards.nodes.map((card) => {
        const node = held.get(card.id);
        const stub = scene.stubs.get(card.id);
        return {
          ...card,
          width: 'wide' as const,
          ...(node === undefined ? {} : { visual: visualOf(node.resource) }),
          ...(stub === undefined ? {} : { label: kindOf(stub.plugin, undefined, stub.type) }),
          ...(card.id === scene.centreId && centreName !== ''
            ? {
                label: centreName,
                identifier:
                  request.reference.address.id === centreName
                    ? undefined
                    : request.reference.address.id,
              }
            : {}),
        };
      }),
      kinds: cards.kinds,
      edges: scene.edges,
      groups: scene.groups,
      boundaries: scene.boundaries,
      lanes: scene.lanes,
      spine: scene.spine,
      centreId: scene.centreId,
    },
    direction: scene.direction,
    steps: scene.steps,
    cards: scene.nodes.length - scene.missing.size,
    lines: scene.shown.relationships,
    rows,
  };
}

/** The object is not in what is recorded, and what came of the ask to list it. */
function Unlisted({
  relisting,
  onRetry,
}: {
  readonly relisting: Relisting;
  readonly onRetry: () => void;
}) {
  const { title, hint, listing, none } = OBJECT_GRAPH.unlisted;
  const isListing = relisting.own === 'listing';
  return (
    <div className={styles.object}>
      <div className={styles.actions}>
        <RelistMarks relisting={relisting} worded />
      </div>
      <EmptyBody
        title={title}
        hint={isListing ? listing : relisting.own === 'none' ? none : hint}
        busy={relisting.busy || isListing}
        action={{ label: FAILED.retry, onSelect: onRetry }}
      />
    </div>
  );
}

/** Why an object that stands alone may not be all there is: what is still to come first, then what could not be read. */
function whyAlone(
  { exact, notRead, indexing }: Relationships,
  left: boolean,
): keyof typeof OBJECT_GRAPH.alone {
  if (
    notRead.some(({ reason }) => reason === 'pending') ||
    indexing.some(({ state }) => state === 'building')
  ) {
    return 'pending';
  }

  return exact && !left ? 'unmatched' : 'unread';
}

function Drawn({
  data,
  relationships,
  counting,
  live,
  relisting,
  onRetry,
  refreshes,
  openInGraph,
  asked,
}: Pick<Props, 'refreshes' | 'asked'> & {
  readonly data: RelationshipGraphData;
  readonly relationships: Relationships;
  readonly counting: Counting | undefined;
  readonly live: boolean;
  readonly relisting: Relisting;
  readonly onRetry: () => void;
  readonly openInGraph: (() => GraphShowResultV1) | undefined;
}) {
  const { answer } = data;
  const { name, empty, walk } = asked;
  const statuses = useStatuses(data.states, refreshes);
  const { drawing, direction, steps, cards, lines, rows } = useMemo(
    () => drawingOf(data, statuses, name, live),
    [data, statuses, name, live],
  );
  const [view, setView] = useState<GraphView>('graph');
  const [turned, setTurned] = useState<GraphFlowDirection>();
  const [selectedId, setSelectedId] = useState<string>();
  const [selectedEdgeId, setSelectedEdgeId] = useState<string>();
  const [refusal, setRefusal] = useState<string>();
  const selected = selectedId === undefined ? undefined : rows.get(selectedId);
  // What is missing is no resource and in no count. The section counts the first step and says whether that was read live. Here both are of the whole walk.
  const said = useMemo(
    () => ({
      ...relationships,
      count: cards,
      live: answer.edges.length > 0 && answer.edges.every(({ origin }) => origin === 'live'),
    }),
    [relationships, cards, answer],
  );
  const openElsewhere =
    openInGraph !== undefined && canContinue(data)
      ? {
          label: GRAPH.open,
          onOpen: () => {
            const result = openInGraph();
            setRefusal(result.ok ? undefined : result.reason);
          },
        }
      : undefined;
  const left = answer.coverage.keysLeft?.some(({ reason }) => KEYS_NOT_KNOWN.has(reason)) === true;
  const beyond = answer.truncation.causes.includes('depth');
  // The plugin's words say that there is nothing. They are said only of a read that saw everything it asked for.
  const isAlone = drawing.nodes.length <= 1;
  const isWhole = relationships.exact && relationships.unmatched === 0 && !left;
  const nothing = isAlone && isWhole && !beyond;
  const alone = isAlone && !isWhole ? OBJECT_GRAPH.alone[whyAlone(relationships, left)] : undefined;
  return (
    <div className={styles.object} data-object-graph="">
      <div className={styles.actions}>
        <Marks
          relationships={left ? { ...said, partial: true } : said}
          live={live}
          relisting={relisting}
          worded
        />
        {beyond ? (
          <Mark
            icon="waypoints"
            {...STATUS_LINE.marks.moreBeyond(Math.max(walk.up, walk.down))}
            worded
          />
        ) : null}
      </div>
      {openElsewhere !== undefined && refusal !== undefined ? (
        <Notice tone="warning" live="alert" title={GRAPH.open}>
          {refusal}
        </Notice>
      ) : null}
      {nothing ? (
        <EmptyBody title={empty?.title ?? OBJECT_GRAPH.empty} hint={empty?.hint} />
      ) : alone !== undefined ? (
        <EmptyBody
          {...alone}
          busy={relisting.busy}
          action={{ label: FAILED.retry, onSelect: onRetry }}
        />
      ) : (
        <div className={styles.drawing} data-graph-seat="">
          <GraphCanvas
            {...drawing}
            state="ready"
            layout="flow"
            firstFit="readable"
            label={CANVAS.label({
              resources: cards,
              relationships: lines,
              centre: name,
              steps,
              when: live && said.live ? CANVAS.showingNow : '',
            }).trim()}
            nouns={GRAPH.nouns}
            direction={turned ?? direction}
            onDirectionChange={setTurned}
            view={view}
            onViewChange={setView}
            selectedId={selectedId}
            onSelect={setSelectedId}
            selectedEdgeId={selectedEdgeId}
            onSelectEdge={setSelectedEdgeId}
            onActivate={(id) => {
              const resource = rows.get(id)?.resource;
              if (resource !== undefined && openResource(resource) === 'unavailable') {
                // The selected row's ResourceRef says “No page”.
                setSelectedId(id);
              }
            }}
            openElsewhere={openElsewhere}
            // Over the drawing, not under it: a seat that changed its size would fit the drawing again.
            overlay={
              selected === undefined ? undefined : (
                <ListRows label={GRAPH.selected} rows={[rowOf(selected, undefined)]} />
              )
            }
            overlayAt="bottom"
          />
        </div>
      )}
      {counting === undefined && relationships.notRead.length === 0 ? null : (
        <div className={styles.body}>
          {counting === undefined ? null : (
            <LeftOutKinds counting={counting} shown={relationships.shown} refreshes={refreshes} />
          )}
          <NotReadKinds notRead={relationships.notRead} atLeast={relationships.notReadAtLeast} />
        </div>
      )}
    </div>
  );
}
