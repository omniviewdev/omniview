import {
  adjacentChange,
  Disclosure,
  GraphCanvas,
  GraphViewToggle,
  isRangePresetValue,
  IconButton,
  KeyValue,
  Select,
  StatusSummary,
  TabPanel,
  tip,
  TimeAxis,
  WorkspaceToolbar,
  type CanvasEdge,
  type GraphLegend,
  type GraphLegendEntry,
  type CanvasNode,
  type GraphTime,
} from '@omniviewdev/kit';
import { openResource } from '@omniviewdev/runtime/api';
import { lazy, Suspense, useId } from 'react';
import { NotLiveMark } from '../../shell/core/history/NotLive';
import { linkedResourceOf } from '../core/inspector';
import type { GraphModel, GraphSnapshot } from '../core/model';
import {
  bannersOf,
  canvasLabelOf,
  canvasOf,
  compareBannersOf,
  connectionName,
  failureRows,
  ignoredBanners,
  presetOptionsOf,
  statusLineOf,
  whereAt,
  type BannerAction,
  type CanvasPlan,
  type Say,
} from '../core/present';
import { schemaBannersOf, schemaFailureRows, schemaStatusOf } from '../core/schema';
import { LINK_MODES } from '../core/types';
import {
  AXIS,
  CANVAS,
  COMPARE,
  DETAILS_HIDDEN,
  DETAILS_PANE,
  FAILURE,
  LANDMARK,
  stateWords,
  TOOLBAR,
} from '../words';
import { Banners } from './Banners';
import { CompareToggle, RangeAxis } from './Compare';
import { GraphDetailLayer, LiveMeasures, useGraphDetail } from './GraphDetailLayer';
import { HistoryPanel } from './HistoryCentre';
import { PageMenu } from './Legend';
import styles from './Page.module.css';
import { SchemaCanvas } from './Schema';
import { AccessScreen } from './States';
import { useNarrow } from './useNarrow';
import {
  StructureContext,
  useStructure,
  useStructureCanvas,
  type StructureBinding,
} from './useStructure';
import { ViewTabs } from './ViewTabs';

// The pane with the graph: a toolbar, what the page has to say about what is drawn, the canvas, the time axis and the status line. Every sentence and every state comes from `present.ts`; a choice is a call on the model.

type CentreProps = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  readonly timeZone: string | undefined;
  readonly openSettings: ((target: string) => void) | undefined;
  /** The details pane, when the view has one. */
  readonly details?:
    | {
        readonly open: boolean;
        readonly setOpen: (open: boolean) => void;
        readonly hidden: keyof typeof DETAILS_HIDDEN | undefined;
      }
    | undefined;
};

/** The room for the whole toolbar of Explore on one line when the views and layouts are drawn with their words; below it they are glyphs. */
export const TOOLBAR_ROOM = 1080;

/** The glyph of the closed pane's toggle: its own, or the mark of what the pane holds. */
const DETAILS_ICONS = {
  none: 'panel-right-open',
  selection: 'info',
  failed: 'triangle-alert',
} as const;

/** What the key says of what is drawn. */
const LEGEND: GraphLegend = {
  title: CANVAS.key,
  entries: [
    { kind: 'node', state: 'present', label: CANVAS.keyExists },
    { kind: 'node', state: 'removed', label: CANVAS.keyRemoved },
    { kind: 'node', state: 'last-seen', label: CANVAS.keyLastSeen },
    { kind: 'node', state: 'unknown', label: CANVAS.keyUnresolved },
    { kind: 'node', state: 'unknown', label: CANVAS.keyStub },
  ],
};

/** What the key says while two times are compared: what the marks mean. */
const COMPARE_ENTRIES: readonly GraphLegendEntry[] = [
  { kind: 'node', state: 'present', mark: 'added', label: COMPARE.legend.added },
  { kind: 'node', state: 'removed', mark: 'removed', label: COMPARE.legend.removed },
  { kind: 'node', state: 'present', mark: 'changed', label: COMPARE.legend.changed },
];

/** What the key says in a time nobody observed: the hatched frame, what stands as the last known state (no clock: the frame says it), and the two states that differ from it. */
const GAP_ENTRIES: readonly GraphLegendEntry[] = [
  { kind: 'frame', label: CANVAS.keyGap },
  { kind: 'node', state: 'last-seen', label: CANVAS.keyLastKnown },
  { kind: 'node', state: 'removed', label: CANVAS.keyRemoved },
  { kind: 'node', state: 'unknown', label: CANVAS.keyUnresolved },
];

const LEGENDS = {
  live: LEGEND,
  compare: { title: CANVAS.key, entries: COMPARE_ENTRIES },
  gap: { title: CANVAS.key, entries: GAP_ENTRIES },
  compareGap: {
    title: CANVAS.key,
    entries: [{ kind: 'frame', label: CANVAS.keyGap }, ...COMPARE_ENTRIES],
  },
} as const satisfies Record<string, GraphLegend>;

const STEPS = [1, 2, 3, 4, 5].map((count) => ({
  value: String(count),
  label: TOOLBAR.stepOption(count),
}));
const LINKS = LINK_MODES.map((mode) => ({ value: mode, label: TOOLBAR.links[mode] }));

function Toolbar({
  model,
  state,
  controls,
}: {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly controls: StructureBinding;
}) {
  const [lane, narrow] = useNarrow<HTMLDivElement>(TOOLBAR_ROOM);
  return (
    <div ref={lane}>
      <WorkspaceToolbar
        label={LANDMARK.toolbar}
        end={
          <>
            <GraphViewToggle
              view={controls.view}
              onViewChange={controls.onViewChange}
              label={TOOLBAR.view}
              compact={narrow}
              {...(state.schema.shown ? {} : { structure: controls.structure })}
            />
            <PageMenu />
          </>
        }
      >
        {state.schema.shown ? null : (
          <>
            <Select
              label={TOOLBAR.stepsLabel}
              value={String(state.depth)}
              options={STEPS}
              onValueChange={(value) => {
                model.setDepth(Number(value));
              }}
            />
            <Select
              label={TOOLBAR.linksLabel}
              value={state.ui.links}
              options={LINKS}
              onValueChange={(value) => {
                const chosen = LINK_MODES.find((mode) => mode === value);
                if (chosen !== undefined) {
                  model.setLinks(chosen);
                }
              }}
            />
            <CompareToggle model={model} state={state} />
            <LiveMeasures valuesOn={state.valuesOn} />
          </>
        )}
      </WorkspaceToolbar>
    </div>
  );
}

/**
 * A time nobody observed (and one before the history starts) draws the last state that was recorded, and says so once on the canvas itself: the frame is hatched in the warning colour (`time="gap"`), and what stands is drawn as last seen (hatched, its
 * connections dotted, as the nodes of a kind that was not observed are) with no clock, which the kit leaves out in a gap because it would be on every node. A view that is not an observed one is never drawn as one.
 */
const LAST_KNOWN = stateWords.label('live', true);
const lastSeenNodes = (nodes: readonly CanvasNode[]): readonly CanvasNode[] =>
  nodes.map((node) =>
    node.state === 'present'
      ? { ...node, state: 'last-seen' as const, stateLabel: LAST_KNOWN }
      : node,
  );
const lastSeenEdges = (edges: readonly CanvasEdge[]): readonly CanvasEdge[] =>
  edges.map((edge) => (edge.state === 'present' ? { ...edge, state: 'last-seen' as const } : edge));
type CanvasProps = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  readonly plan: CanvasPlan;
  readonly time: GraphTime;
  readonly run: (action: BannerAction) => void;
  readonly controls: StructureBinding;
  readonly details: CentreProps['details'];
};

function Canvas({ model, state, say, plan, time, run, controls, details }: CanvasProps) {
  const { scene } = state;
  const structured = useStructureCanvas(controls, scene);
  const gap = time === 'gap';
  const legendKey =
    state.request.compare === undefined ? (gap ? 'gap' : 'live') : gap ? 'compareGap' : 'compare';
  const detail = useGraphDetail();
  switch (plan.kind) {
    case 'loading':
      return <GraphCanvas state="loading" label={LANDMARK.canvas} time={time} />;
    case 'empty': {
      const { action } = plan;
      return (
        <GraphCanvas
          state="empty"
          label={LANDMARK.canvas}
          time={time}
          icon={plan.icon}
          title={plan.title}
          action={
            action === undefined
              ? undefined
              : {
                  label: action === 'live' ? AXIS.backToLive : AXIS.startOfHistory,
                  onSelect: () => {
                    run(action);
                  },
                }
          }
        />
      );
    }

    case 'failed':
      return (
        <GraphCanvas
          state="failed"
          label={LANDMARK.canvas}
          time={time}
          title={plan.title}
          onRetry={() => {
            model.retry('graph');
          }}
        />
      );
    case 'ready':
      return scene === undefined ? null : (
        <GraphCanvas
          state="ready"
          {...structured}
          label={canvasLabelOf(state, say)}
          time={time}
          animate={state.animate}
          nodes={time === 'gap' ? lastSeenNodes(scene.nodes) : scene.nodes}
          edges={time === 'gap' ? lastSeenEdges(scene.edges) : scene.edges}
          kinds={scene.kinds}
          nouns={{ node: CANVAS.nodes, edge: CANVAS.edges }}
          {...detail}
          centreId={scene.centreId}
          selectedId={state.selection?.kind === 'node' ? state.selection.id : undefined}
          selectedEdgeId={state.selection?.kind === 'edge' ? state.selection.id : undefined}
          steps={state.depth}
          fit={controls.fit ?? String(state.depth)}
          legend={LEGENDS[legendKey]}
          view={controls.view}
          onSelect={(id) => {
            if (id === undefined) {
              model.deselect('node');
            } else {
              model.select({ kind: 'node', id });
            }
          }}
          onSelectEdge={(id) => {
            if (id === undefined) {
              model.deselect('edge');
            } else {
              model.select({ kind: 'edge', id });
            }
          }}
          onActivate={(id) => {
            // The page that shows a resource, whichever plugin it is of: the window opens it as it opens a link. A resource with no page is selected, and its inspector says there is none.
            const resource = linkedResourceOf(scene, id);
            if (resource !== undefined && openResource(resource) === 'unavailable') {
              model.select({ kind: 'node', id });
              if (details?.open === false) {
                details.setOpen(true);
              }
            }
          }}
          onViewChange={controls.onViewChange}
        />
      );
  }
}

/** `marked`: the banner over the graph already says, with its own glyph beside the time, what is known about it (not observed, before the history, partly observed), so the readout under the canvas draws no mark for it. */
function Axis({
  model,
  state,
  timeZone,
  say,
  marked,
}: {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly timeZone: string | undefined;
  readonly say: Say;
  readonly marked: boolean;
}) {
  const { axis, request, graph, ui } = state;
  const following = state.following && graph.kind === 'ready';
  return (
    <TimeAxis
      label={AXIS.label}
      coverageMark={!marked}
      range={axis.range}
      bands={axis.bands}
      density={axis.density}
      bucketMinutes={axis.bucketMinutes}
      value={request.at ?? 'live'}
      now={state.now}
      zone={ui.zone}
      timeZone={timeZone}
      busy={graph.kind === 'loading'}
      disabled={request.resource === undefined ? { reason: AXIS.chooseResource } : undefined}
      loading={
        (axis.coverage === 'loading' && axis.bands === undefined) ||
        (axis.changes === 'loading' && axis.density === undefined)
      }
      collapsed={ui.axisHidden}
      onCollapsedChange={model.setAxisHidden}
      liveDetail={following ? AXIS.followingTip(say.moment(state.now)) : undefined}
      changeAt={
        axis.changes === 'ready' && !axis.changesCut
          ? (from, direction) => adjacentChange(axis.changeTimes, from, direction)
          : undefined
      }
      rangePreset={axis.preset}
      rangePresets={presetOptionsOf(state)}
      onRangeChange={(preset) => {
        if (isRangePresetValue(preset)) {
          model.setPreset(preset);
        }
      }}
      onZoneChange={model.setZone}
      onRetry={() => {
        model.retry('coverage');
      }}
      onCommit={(_end, at) => {
        model.setInstant(at);
      }}
    />
  );
}

/** What the Explore view shows under the strip of views: the toolbar, what the page says of what is drawn, the canvas, the time axis and the status line. */
function ExplorePanel({ model, state, say, timeZone, details }: CentreProps) {
  const controls = useStructure('explore');
  const plan = canvasOf(state, say);
  // The first open: with nothing centred the canvas draws the map of the kinds, and there is no time to move, no steps and nothing to compare yet.
  const mapped = state.schema.shown;
  const comparing = state.request.compare !== undefined;
  const banners = mapped
    ? [...schemaBannersOf(state.schema), ...ignoredBanners(state)]
    : comparing
      ? compareBannersOf(state, say)
      : bannersOf(state, say);
  const marked = banners.some((banner) => banner.id === 'past' && banner.icon !== undefined);
  const line = mapped ? schemaStatusOf(state.schema) : statusLineOf(state, say);
  const where = whereAt(state.axis.bands, state.request.at);
  const time: GraphTime =
    state.request.at === undefined
      ? 'live'
      : where.state === 'not-observed' || where.state === 'before-start'
        ? 'gap'
        : 'past';
  const run = (action: BannerAction): void => {
    switch (action) {
      case 'live':
        model.setInstant('live');
        break;
      case 'retry-graph':
        model.retry('graph');
        break;
      case 'retry-changes':
        model.retry('changes');
        break;
      case 'retry-coverage':
        model.retry('coverage');
        break;
      case 'retry-catalog':
        model.retry('catalog');
        break;
      case 'start-of-history':
        model.setInstant(state.access.kind === 'ready' ? state.access.historyStart : 'live');
        break;
    }
  };

  return (
    <>
      <div className={styles.toolbar}>
        <Toolbar model={model} state={state} controls={controls} />
      </div>
      <Banners banners={banners} run={run} />
      <div className={styles.canvas}>
        {mapped ? (
          <SchemaCanvas model={model} state={state} />
        ) : (
          <Canvas
            model={model}
            state={state}
            say={say}
            plan={plan}
            time={time}
            run={run}
            controls={controls}
            details={details}
          />
        )}
      </div>
      {plan.kind === 'failed' ? (
        <div className={styles.failure}>
          <Disclosure title={FAILURE.title}>
            <KeyValue
              rows={failureRows(state, 'graph', connectionName(state)).map((row) => ({
                label: row.label,
                value: row.value,
                mono: row.mono,
              }))}
            />
          </Disclosure>
        </div>
      ) : mapped && state.schema.view.kind === 'failed' ? (
        <div className={styles.failure}>
          <Disclosure title={FAILURE.title}>
            <KeyValue
              rows={schemaFailureRows(state.schema.view.problem, connectionName(state)).map(
                (row) => ({ label: row.label, value: row.value, mono: row.mono }),
              )}
            />
          </Disclosure>
        </div>
      ) : null}
      {mapped ? null : (
        <div className={styles.axis}>
          {comparing ? (
            <RangeAxis model={model} state={state} timeZone={timeZone} />
          ) : (
            <Axis model={model} state={state} timeZone={timeZone} say={say} marked={marked} />
          )}
        </div>
      )}
      {(comparing || line.length === 0) && state.live ? null : (
        <div className={styles.status}>
          {comparing || line.length === 0 ? (
            <span />
          ) : (
            <StatusSummary label={LANDMARK.status} items={line} />
          )}
          <NotLiveMark live={state.live} />
        </div>
      )}
    </>
  );
}

// The statement editor, its language and the result tools are not needed to explore a graph.
const QueryPanel = lazy(async () =>
  import('./QueryCentre').then(({ QueryPanel: Panel }) => ({ default: Panel })),
);

/** The panel of the view that is shown, and the name of the landmark it is. */
const LANDMARKS = {
  explore: LANDMARK.canvas,
  history: LANDMARK.history,
  query: LANDMARK.query,
} as const;

function Panel(props: CentreProps) {
  switch (props.state.request.view) {
    case 'history':
      return (
        <HistoryPanel
          model={props.model}
          state={props.state}
          say={props.say}
          timeZone={props.timeZone}
        />
      );
    case 'query':
      return (
        <Suspense fallback={null}>
          <QueryPanel model={props.model} state={props.state} say={props.say} />
        </Suspense>
      );
    case 'explore':
      return (
        <GraphDetailLayer model={props.model} state={props.state} timeZone={props.timeZone}>
          <ExplorePanel {...props} />
        </GraphDetailLayer>
      );
  }
}

export function Centre(props: CentreProps) {
  const tabs = useId();
  const { model, state, details } = props;
  if (state.access.kind !== 'ready') {
    return (
      <section className={styles.centre} aria-label={LANDMARK.canvas}>
        <AccessScreen
          model={model}
          state={state}
          say={props.say}
          openSettings={props.openSettings}
        />
      </section>
    );
  }

  const { view } = state.request;
  return (
    <section className={styles.centre} aria-label={LANDMARKS[view]}>
      <div className={styles.views}>
        <ViewTabs id={tabs} model={model} state={state} />
        {details === undefined ? null : (
          <IconButton
            {...tip(details.hidden === undefined ? DETAILS_PANE : DETAILS_HIDDEN[details.hidden])}
            data-graph-details-toggle=""
            icon={DETAILS_ICONS[details.hidden ?? 'none']}
            label={details.hidden === undefined ? DETAILS_PANE : DETAILS_HIDDEN[details.hidden]}
            pressed={details.open}
            onClick={() => {
              details.setOpen(!details.open);
            }}
          />
        )}
      </div>
      <TabPanel id={tabs} selected={view} data-graph-panel="">
        <StructureContext.Provider value={props}>
          <Panel {...props} />
        </StructureContext.Provider>
      </TabPanel>
    </section>
  );
}
