import {
  adjacentChange,
  Badge,
  Button,
  ChangeList,
  Chip,
  DiffView,
  EmptyState,
  InspectorPanel,
  isRangePresetValue,
  Notice,
  Pending,
  Status,
  TimeRange,
  Toggle,
  type BadgeProps,
  type InspectorPanelRow,
} from '@omniviewdev/kit';
import { calledOf, versionsCompare } from '@omniviewdev/runtime/api';
import { nameOf } from '../core/inspector';
import type { GraphModel, GraphSnapshot } from '../core/model';
import {
  compareMarksOf,
  detailsKnownOf,
  presetOptionsOf,
  typeDetailsOf,
  type Say,
} from '../core/present';
import { GRAPH_KIT } from '../kit';
import {
  CANVAS,
  COMPARE,
  dimensionLabel,
  HISTORY,
  INSPECTOR,
  relationshipTitle,
  relationshipWord,
  VERSION_WORDS,
} from '../words';
import { StubDetails } from './Inspector';
import { Marks } from './Marks';
import styles from './Page.module.css';

// The comparison of the graph at two times, a mode of Explore: the switch that turns it on, what it counts, the list of the changes between the two times, the strip that chooses the times, and the pane that says how one resource stands at both. What the two reads make of
// each other is `core/compare.ts`; the words are `words.ts`; this lays kit parts out. It carries no sentence and no note: what a comparison compares, what it could not see and what it leaves out are marks beside the counts and the marks on the canvas, each with a name for its tip, and the Legend.

type Props = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  readonly timeZone: string | undefined;
};

/** The switch of the toolbar: Compare two times. */
export function CompareToggle({
  model,
  state,
}: {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
}) {
  return (
    <label className={styles.switch}>
      <Toggle
        label={COMPARE.toggle}
        checked={state.request.compare !== undefined}
        onCheckedChange={model.setCompare}
      />
      <span>{COMPARE.toggle}</span>
    </label>
  );
}

/** What the comparison found, as the toolbar counts it: only what the reads let it say, and only once they are read, and a mark for each thing the person should know of how far to trust them. */
export function CompareCounts({
  state,
  say,
}: {
  readonly state: GraphSnapshot;
  readonly say: Say;
}) {
  const { view } = state.compare;
  if (view.kind !== 'ready') {
    return null;
  }

  const { counts } = view.data;
  return (
    <>
      {counts.added === 0 ? null : <Chip tone="neutral">{COMPARE.counts.added(counts.added)}</Chip>}
      {counts.removed === 0 ? null : (
        <Chip tone="neutral">{COMPARE.counts.removed(counts.removed)}</Chip>
      )}
      {counts.changed === 0 ? null : (
        <Chip tone="neutral">{COMPARE.counts.changed(counts.changed)}</Chip>
      )}
      {counts.replaced === 0 ? null : (
        <Chip tone="neutral">{COMPARE.counts.replaced(counts.replaced)}</Chip>
      )}
      <Marks marks={compareMarksOf(state, say)} />
    </>
  );
}

/** The two times as a name: the later is now while the page follows it. */
const laterOf = (state: GraphSnapshot, say: Say): string =>
  state.request.compare === undefined || state.request.compare === 'live'
    ? say.moment(state.now)
    : say.moment(state.request.compare);

/** The list of the changes between the two times: every state of it is drawn, and an empty list says by its glyph whether everything was seen. */
export function ChangesPane({ model, state, say, timeZone }: Props) {
  const { compare, request } = state;
  if (request.at === undefined || request.compare === undefined) {
    return null;
  }

  const frame = {
    'aria-label': COMPARE.list(say.moment(request.at), laterOf(state, say)),
    zone: state.ui.zone,
    timeZone,
  } as const;
  const { view, rows } = compare;
  switch (view.kind) {
    case 'off':
    case 'loading':
      return <ChangeList {...frame} state="loading" />;
    case 'failed':
      return (
        <ChangeList
          {...frame}
          state="failed"
          onRetry={() => {
            model.retry('graph');
          }}
        />
      );
    case 'absent':
      return (
        <ChangeList {...frame} state="empty" why="not-observed" title={CANVAS.noRecord.title} />
      );
    case 'ready': {
      if (rows === undefined) {
        return <ChangeList {...frame} state="loading" />;
      }

      if (rows.rows.every((row) => row.kind !== 'change')) {
        const { data } = view;
        const whole =
          !data.changesCut &&
          compare.gaps?.length === 0 &&
          data.truncation.a.length === 0 &&
          data.truncation.b.length === 0 &&
          data.counts.unknown === 0 &&
          !data.linksIncomplete;
        // A link to a resource that the window may not read that was added or removed has no row in the changes (they are of resources and of relationships between those it may read) and a mark on the canvas: it is a change.
        // Only when all of it was seen and no resource is marked: otherwise the line says no more than that nothing was found, and the marks beside the counts say what is not known.
        const linked = data.marks.edges.size > 0;
        const onlyLinks = linked && whole && data.marks.nodes.size === 0;
        return (
          <ChangeList
            {...frame}
            state="empty"
            why={whole && !linked ? 'observed' : 'not-observed'}
            title={
              onlyLinks
                ? COMPARE.empty.links
                : whole && !linked
                  ? COMPARE.empty.observed
                  : COMPARE.empty.unknown
            }
          />
        );
      }

      return (
        <ChangeList
          {...frame}
          state="ready"
          rows={rows.rows}
          selectedId={compare.selectedRowId}
          onSelect={(id) => {
            model.selectChange(id);
          }}
        />
      );
    }
  }
}

/** The strip that chooses the two times: the same coverage and change bars as the time axis, with two grips. */
export function RangeAxis({
  model,
  state,
  timeZone,
}: {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly timeZone: string | undefined;
}) {
  const { axis, request, graph, ui, now } = state;
  const from = request.at ?? axis.range.from;
  const to = request.compare === undefined || request.compare === 'live' ? now : request.compare;
  return (
    <TimeRange
      label={COMPARE.range}
      title={COMPARE.window}
      range={axis.range}
      bands={axis.bands}
      density={axis.density}
      bucketMinutes={axis.bucketMinutes}
      window={{ from, to }}
      now={now}
      zone={ui.zone}
      timeZone={timeZone}
      busy={graph.kind === 'loading'}
      loading={
        (axis.coverage === 'loading' && axis.bands === undefined) ||
        (axis.changes === 'loading' && axis.density === undefined)
      }
      collapsed={ui.axisHidden}
      onCollapsedChange={model.setAxisHidden}
      changeAt={
        axis.changes === 'ready' && !axis.changesCut
          ? (at, direction) => adjacentChange(axis.changeTimes, at, direction)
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
      onWindowCommit={(window) => {
        model.setWindow(window.from, window.to);
      }}
    />
  );
}

/**
 * What a mark of a node says, as a mark and its tip: a resource without one says that none was found, and one that could not be marked says that it is not known. A node that changed has its status and the two versions, and no mark; one that was replaced has its status
 * and a mark that says its name holds another object now, and no versions, since what was recorded of the earlier object is not an earlier version of the later one.
 */
function markOf(state: GraphSnapshot, id: string): BadgeProps | undefined {
  const { view } = state.compare;
  if (view.kind !== 'ready') {
    return undefined;
  }

  if (view.data.replaced.has(id)) {
    return { icon: 'repeat', label: COMPARE.mark.replaced, description: COMPARE.pane.replaced };
  }

  const mark = view.data.marks.nodes.get(id);
  if (mark === undefined) {
    return view.data.unknown.has(id)
      ? {
          icon: 'circle-dashed',
          label: COMPARE.pane.unknownLabel,
          description: COMPARE.pane.unknown,
        }
      : {
          icon: 'circle-check',
          label: COMPARE.pane.unchangedLabel,
          description: COMPARE.pane.unchanged,
        };
  }

  return mark === 'added'
    ? { icon: 'plus', tone: 'success', label: COMPARE.mark.added, description: COMPARE.pane.added }
    : mark === 'removed'
      ? {
          icon: 'minus',
          tone: 'error',
          label: COMPARE.mark.removed,
          description: COMPARE.pane.removed,
        }
      : undefined;
}

/** The two versions of a resource that changed, side by side: what was recorded of it at each time. */
function Versions({
  model,
  state,
  timeZone,
  type,
}: Omit<Props, 'say'> & { readonly type: string }) {
  const { detail } = state.compare;
  const { request } = state;
  if (detail.kind === 'idle' || request.at === undefined || request.compare === undefined) {
    return null;
  }

  if (detail.kind === 'loading') {
    return (
      <Pending>
        <Status role="progress">{INSPECTOR.loading}</Status>
      </Pending>
    );
  }

  if (detail.kind === 'failed') {
    return (
      <Notice
        tone="warning"
        title={INSPECTOR.failed}
        description={COMPARE.pane.versionsFailed}
        actions={
          <Button
            size="row"
            onClick={() => {
              model.retry('details');
            }}
          >
            {INSPECTOR.retry}
          </Button>
        }
      />
    );
  }

  if (detail.before === undefined || detail.after === undefined) {
    return (
      <Marks
        marks={[
          {
            icon: 'circle-dashed',
            label: COMPARE.pane.versionsMissingLabel,
            description: COMPARE.pane.versionsMissing,
          },
        ]}
      />
    );
  }

  const compare = versionsCompare(
    detail.before,
    detail.after,
    { a: request.at, b: request.compare },
    typeDetailsOf(state, type),
    VERSION_WORDS,
    GRAPH_KIT,
  );
  if (compare.kind === 'sensitive') {
    return <Marks marks={[{ icon: 'shield', ...INSPECTOR.marks.sensitive }]} />;
  }

  if (compare.kind !== 'diff') {
    return null;
  }

  const resource = request.resource;
  return (
    <div className={styles.diff}>
      <DiffView
        state="ready"
        aria-label={HISTORY.compare(
          resource === undefined ? '' : `${state.kindName(resource.type)} ${resource.id}`,
        )}
        before={compare.before}
        after={compare.after}
        groups={compare.groups}
        zone={state.ui.zone}
        timeZone={timeZone}
      />
    </div>
  );
}

/** The pane at the end while a comparison is shown: the resource or the relationship that is selected, how it stands at the two times, and for a resource that changed what was recorded of it at each. */
export function ComparePane({ model, state, timeZone }: Omit<Props, 'say'>) {
  const { inspector } = state;
  if (inspector === undefined) {
    return <EmptyState compact icon={COMPARE.pane.empty.icon} title={COMPARE.pane.empty.title} />;
  }

  if (inspector.kind === 'node') {
    const { node } = inspector;
    const { address } = node.resource.reference;
    const called = calledOf(node);
    const rows: InspectorPanelRow[] = [
      { label: INSPECTOR.kind, value: state.kindName(address.type) },
      ...(called.id === undefined ? [] : [{ label: INSPECTOR.id, value: called.id }]),
      ...address.scope.map((entry) => ({
        label: dimensionLabel(entry.dimension),
        value: entry.value,
      })),
    ];
    const { view } = state.compare;
    const mark = view.kind === 'ready' ? view.data.marks.nodes.get(node.id) : undefined;
    const replaced = view.kind === 'ready' && view.data.replaced.has(node.id);
    const shown = markOf(state, node.id);
    return (
      <InspectorPanel
        title={called.name}
        visual={inspector.visual}
        meta={state.kindName(address.type)}
        status={
          mark === undefined
            ? undefined
            : {
                role: mark === 'added' ? 'healthy' : mark === 'removed' ? 'stopped' : 'attention',
                label: replaced ? COMPARE.mark.replaced : COMPARE.mark[mark],
              }
        }
        rows={rows}
        onClose={() => {
          model.deselect('node');
        }}
      >
        {shown === undefined ? null : <Marks marks={[shown]} />}
        {mark !== 'changed' ? null : detailsKnownOf(state, node.resource) ? (
          <Versions model={model} state={state} timeZone={timeZone} type={address.type} />
        ) : (
          <Marks marks={[{ icon: 'lock', ...INSPECTOR.marks.detailsWithheld }]} />
        )}
      </InspectorPanel>
    );
  }

  if (inspector.kind === 'stub') {
    return (
      <StubDetails
        state={state}
        inspector={inspector}
        onClose={() => {
          model.deselect('node');
        }}
      />
    );
  }

  // A comparison draws nothing that is missing.
  if (inspector.kind === 'missing') {
    return null;
  }

  const { edge, source, target } = inspector;
  const sourceName = nameOf(source, state.kindName);
  const targetName = nameOf(target, state.kindName);
  const rows: InspectorPanelRow[] = [
    {
      label: INSPECTOR.from,
      value: source.stub ? sourceName : `${state.kindName(source.type)} ${source.name}`,
    },
    {
      label: INSPECTOR.to,
      value: target.stub ? targetName : `${state.kindName(target.type)} ${target.name}`,
    },
    { label: INSPECTOR.relationship, value: relationshipTitle(edge.edge.type) },
  ];
  const mark =
    state.compare.view.kind === 'ready'
      ? state.compare.view.data.marks.edges.get(edge.id)
      : undefined;
  return (
    <InspectorPanel
      title={INSPECTOR.edgeTitle(sourceName, relationshipWord(edge.edge.type), targetName)}
      icon="network"
      meta={INSPECTOR.relationship}
      rows={rows}
      onClose={() => {
        model.deselect('edge');
      }}
    >
      {mark === 'added' ? (
        <Badge
          icon="plus"
          tone="success"
          label={COMPARE.mark.added}
          description={COMPARE.pane.added}
        />
      ) : mark === 'removed' ? (
        <Badge
          icon="minus"
          tone="error"
          label={COMPARE.mark.removed}
          description={COMPARE.pane.removed}
        />
      ) : (
        <Badge
          icon="circle-check"
          label={COMPARE.pane.unchangedLabel}
          description={COMPARE.pane.unchanged}
        />
      )}
    </InspectorPanel>
  );
}
