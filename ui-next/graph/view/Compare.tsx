import { adjacentChange, Button, ChangeList, Chip, DiffView, EmptyState, InspectorPanel, isRangePresetValue, Notice, Status, TimeRange, Toggle, type InspectorPanelRow } from '@omniviewdev/kit';
import { versionsCompare } from '../core/history';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { presetOptionsOf, problemLine, typeDetailsOf, type Say } from '../core/present';
import { CANVAS, COMPARE, dimensionLabel, HISTORY, INSPECTOR, relationshipTitle, relationshipWord } from '../words';
import styles from './Page.module.css';

// The comparison of the graph at two times, a mode of Explore: the switch that turns it on, what it counts, the list of the changes between the two times, the strip that chooses the times, and the pane that says how one resource stands at both. What the two reads make of
// each other is `core/compare.ts`; the sentences are `words.ts`; this lays kit parts out.

type Props = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say; readonly timeZone: string | undefined };

/** The switch of the toolbar: Compare two times. */
export function CompareToggle({ model, state }: { readonly model: GraphModel; readonly state: GraphSnapshot }) {
  return (
    <label className={styles.switch}>
      <Toggle label={COMPARE.toggle} checked={state.request.compare !== undefined} onCheckedChange={model.setCompare} />
      <span>{COMPARE.toggle}</span>
    </label>
  );
}

/** What a comparison compares, in one line with the rest behind "More", over the graph: the person can close it, and it stays closed in this tab. It is a note and not a banner, so it takes no more than a line of the pane's height. */
export function CompareNote({ model, state }: { readonly model: GraphModel; readonly state: GraphSnapshot }) {
  if (state.ui.compareNoteDismissed) {
    return null;
  }

  return (
    <div className={styles.banners}>
      <Notice details={{ label: COMPARE.note.more, text: COMPARE.note.details }} dismiss={{ label: COMPARE.note.dismiss, onDismiss: model.dismissCompareNote }}>
        {COMPARE.note.message}
      </Notice>
    </div>
  );
}

/** What the comparison found, as the toolbar counts it: only what the reads let it say, and only once they are read. */
export function CompareCounts({ state }: { readonly state: GraphSnapshot }) {
  const { view } = state.compare;
  if (view.kind !== 'ready') {
    return null;
  }

  const { counts } = view.data;
  return (
    <>
      <Chip tone="neutral">{COMPARE.counts.added(counts.added)}</Chip>
      <Chip tone="neutral">{COMPARE.counts.removed(counts.removed)}</Chip>
      <Chip tone="neutral">{COMPARE.counts.changed(counts.changed)}</Chip>
    </>
  );
}

/** The two times as a sentence for a name: the later is now while the page follows it. */
const laterOf = (state: GraphSnapshot, say: Say): string => (state.request.compare === undefined || state.request.compare === 'live' ? say.moment(state.now) : say.moment(state.request.compare));

/** The list of the changes between the two times: every state of it is said, and an empty list says whether everything was seen. */
export function ChangesPane({ model, state, say, timeZone }: Props) {
  const { compare, request } = state;
  if (request.at === undefined || request.compare === undefined) {
    return null;
  }

  const frame = { 'aria-label': COMPARE.list(say.moment(request.at), laterOf(state, say)), zone: state.ui.zone, timeZone } as const;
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
          message={problemLine(view.problem)}
          onRetry={() => {
            model.retry('graph');
          }}
        />
      );
    case 'absent':
      return <ChangeList {...frame} state="empty" why="not-observed" title={CANVAS.noRecord.title} text={CANVAS.noRecord.hint} />;
    case 'ready': {
      if (rows === undefined) {
        return <ChangeList {...frame} state="loading" />;
      }

      if (rows.rows.every((row) => row.kind !== 'change')) {
        const { data } = view;
        const whole = !data.changesCut && compare.gaps?.length === 0 && data.truncation.a.length === 0 && data.truncation.b.length === 0 && data.counts.unknown === 0;
        const words = whole ? COMPARE.empty.observed : COMPARE.empty.unknown;
        return <ChangeList {...frame} state="empty" why={whole ? 'observed' : 'not-observed'} title={words.title} text={words.text} />;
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
export function RangeAxis({ model, state, now, timeZone }: { readonly model: GraphModel; readonly state: GraphSnapshot; readonly now: string; readonly timeZone: string | undefined }) {
  const { axis, request, graph, ui } = state;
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
      loading={(axis.coverage === 'loading' && axis.bands === undefined) || (axis.changes === 'loading' && axis.density === undefined)}
      collapsed={ui.axisHidden}
      onCollapsedChange={model.setAxisHidden}
      changeAt={axis.changes === 'ready' && !axis.changesCut ? (at, direction) => adjacentChange(axis.changeTimes, at, direction) : undefined}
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

/** What the mark of a node says, in a sentence: a resource without one says that none was found, and one that could not be marked says why. */
function markWord(state: GraphSnapshot, id: string): string {
  const { view } = state.compare;
  if (view.kind !== 'ready') {
    return '';
  }

  const mark = view.data.marks.nodes.get(id);
  if (mark === undefined) {
    return view.data.unknown.has(id) ? COMPARE.pane.unknown : COMPARE.pane.unchanged;
  }

  return mark === 'added' ? COMPARE.pane.added : mark === 'removed' ? COMPARE.pane.removed : COMPARE.pane.changed;
}

/** The two versions of a resource that changed, side by side: what was recorded of it at each time. */
function Versions({ model, state, timeZone, type }: Omit<Props, 'say'> & { readonly type: string }) {
  const { detail } = state.compare;
  const { request } = state;
  if (detail.kind === 'idle' || request.at === undefined || request.compare === undefined) {
    return null;
  }

  if (detail.kind === 'loading') {
    return <Status role="progress">{INSPECTOR.loading}</Status>;
  }

  if (detail.kind === 'failed') {
    return (
      <Notice
        tone="warning"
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
      >
        {COMPARE.pane.versionsFailed}
      </Notice>
    );
  }

  if (detail.before === undefined || detail.after === undefined) {
    return <p className={styles.note}>{COMPARE.pane.versionsMissing}</p>;
  }

  const compare = versionsCompare(detail.before, detail.after, { a: request.at, b: request.compare }, typeDetailsOf(state, type));
  if (compare.kind === 'sensitive') {
    return <p className={styles.note}>{HISTORY.pane.sensitive}</p>;
  }

  if (compare.kind !== 'diff') {
    return null;
  }

  const resource = request.resource;
  return (
    <div className={styles.diff}>
      <DiffView
        state="ready"
        aria-label={HISTORY.compare(resource === undefined ? '' : `${state.kindName(resource.type)} ${resource.id}`)}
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
    return <EmptyState compact icon="target" title={COMPARE.pane.empty.title} hint={COMPARE.pane.empty.hint} />;
  }

  if (inspector.kind === 'node') {
    const { node } = inspector;
    const { address } = node.resource.reference;
    const rows: InspectorPanelRow[] = [{ label: INSPECTOR.kind, value: state.kindName(address.type) }, ...address.scope.map((entry) => ({ label: dimensionLabel(entry.dimension), value: entry.value }))];
    const mark = state.compare.view.kind === 'ready' ? state.compare.view.data.marks.nodes.get(node.id) : undefined;
    return (
      <InspectorPanel
        title={address.id}
        visual={inspector.visual}
        meta={state.kindName(address.type)}
        status={mark === undefined ? undefined : { role: mark === 'added' ? 'healthy' : mark === 'removed' ? 'stopped' : 'attention', label: COMPARE.mark[mark] }}
        rows={rows}
        notice={{ tone: 'info', message: markWord(state, node.id) }}
        onClose={() => {
          model.deselect('node');
        }}
      >
        {mark === 'changed' ? <Versions model={model} state={state} timeZone={timeZone} type={address.type} /> : null}
      </InspectorPanel>
    );
  }

  const { edge, source, target } = inspector;
  const rows: InspectorPanelRow[] = [
    { label: INSPECTOR.from, value: `${state.kindName(source.type)} ${source.name}` },
    { label: INSPECTOR.to, value: `${state.kindName(target.type)} ${target.name}` },
    { label: INSPECTOR.relationship, value: relationshipTitle(edge.edge.type) },
  ];
  const mark = state.compare.view.kind === 'ready' ? state.compare.view.data.marks.edges.get(edge.id) : undefined;
  return (
    <InspectorPanel
      title={INSPECTOR.edgeTitle(source.name, relationshipWord(edge.edge.type), target.name)}
      icon="network"
      meta={INSPECTOR.relationship}
      rows={rows}
      notice={{ tone: 'info', message: mark === 'added' ? COMPARE.pane.added : mark === 'removed' ? COMPARE.pane.removed : COMPARE.pane.unchanged }}
      onClose={() => {
        model.deselect('edge');
      }}
    />
  );
}
