import {
  Button,
  Field,
  FollowLive,
  GraphCanvas,
  Pipeline,
  PipelineTree,
  SegmentedControl,
  Stack,
  Status,
  TextArea,
  Timeline,
  usePipelineSelection,
  usePlaybackStep,
  type CanvasEdge,
  type CanvasNode,
  type GraphKind,
  type PipelineProps,
  type SegmentedOption,
} from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import {
  clock,
  frameAt,
  maxBytes,
  parseShape,
  schedule,
  type RunSchedule,
  type RunShape,
  type Stage,
} from './exampleRun';
import styles from './Pipeline.examples.module.css';

const checks: PipelineProps['columns'] = [
  [{ id: 'source', label: 'Checkout', status: 'Complete', role: 'healthy', elapsed: '0:03' }],
  [{ id: 'build', label: 'Build', status: 'Complete', role: 'healthy', elapsed: '0:29' }],
  [
    { id: 'unit', label: 'Unit tests', status: 'Passed', role: 'healthy', elapsed: '0:13' },
    {
      id: 'integration',
      label: 'Integration tests',
      status: 'Running',
      role: 'progress',
      elapsed: '0:17',
    },
  ],
  [{ id: 'publish', label: 'Publish', status: 'Queued', role: 'progress', queued: true }],
];

/** Two checks share an input and join before publication. Only the unfinished check is in motion. */
export const Default = () => {
  const [selected, setSelected] = useState('integration');
  return (
    <div className={styles.frame}>
      <Pipeline
        label="Build stages"
        columns={checks}
        selectedId={selected}
        onSelect={setSelected}
        live
      />
    </div>
  );
};

const snapshot: PipelineProps['columns'] = [
  [
    { id: 'collect', label: 'Read inputs', status: 'Complete', role: 'healthy', elapsed: '0:03' },
    {
      id: 'filter',
      label: 'Filter records',
      status: 'Partial',
      role: 'attention',
      elapsed: '0:35',
    },
  ],
  [
    {
      id: 'index',
      label: 'Index',
      status: 'In progress',
      role: 'progress',
      from: ['collect'],
      elapsed: '0:44',
    },
    {
      id: 'convert',
      label: 'Convert',
      status: 'Failed',
      role: 'error',
      from: ['filter'],
      elapsed: '0:18',
    },
    { id: 'audit', label: 'Audit stream', status: 'Connected', role: 'running', from: [] },
  ],
  [
    {
      id: 'write',
      label: 'Save results',
      status: 'Skipped',
      role: 'stopped',
      from: ['index', 'convert'],
    },
    {
      id: 'notice',
      label: 'Activity report',
      status: 'Update available',
      role: 'info',
      from: ['audit'],
    },
  ],
];

/** A still snapshot with separate paths. The audit stream starts independently in the second column. */
export const Snapshot = () => {
  const [selected, setSelected] = useState<string>();
  return (
    <div className={styles.frame}>
      <Pipeline
        label="Processing stages"
        columns={snapshot}
        selectedId={selected}
        onSelect={setSelected}
      />
    </div>
  );
};

/** Select a stage, then advance the observation. Follow live releases the pin without changing the observation. */
export function FollowSelection() {
  const [publishing, setPublishing] = useState(false);
  const { selectedId, onSelect, following, onFollowingChange } = usePipelineSelection(
    publishing ? 'publish' : 'verify',
  );
  const columns: PipelineProps['columns'] = [
    [
      {
        id: 'verify',
        label: 'Verify',
        status: publishing ? 'Passed' : 'Running',
        role: publishing ? 'healthy' : 'progress',
      },
    ],
    [
      {
        id: 'publish',
        label: 'Publish',
        status: publishing ? 'Running' : 'Queued',
        role: 'progress',
        queued: !publishing,
      },
    ],
  ];
  return (
    <div className={styles.frame}>
      <Stack gap={8}>
        <Stack direction="row" align="center" gap={8}>
          <Button
            size="compact"
            onClick={() => {
              setPublishing(!publishing);
            }}
          >
            {publishing ? 'Previous observation' : 'Next observation'}
          </Button>
          <FollowLive following={following} onFollowingChange={onFollowingChange} />
        </Stack>
        <Pipeline
          label="Observed stages"
          columns={columns}
          selectedId={selectedId}
          onSelect={onSelect}
        />
      </Stack>
    </div>
  );
}

const presets = {
  checks: [
    [{ id: 'build', label: 'Build', seconds: 3 }],
    [
      { id: 'unit', label: 'Unit tests', seconds: 3 },
      { id: 'ui', label: 'UI tests', seconds: 6 },
    ],
    [{ id: 'publish', label: 'Publish', seconds: 2 }],
  ],
  split: [
    [
      { id: 'text', label: 'Read text', seconds: 2 },
      { id: 'images', label: 'Load images', seconds: 4 },
    ],
    [
      { id: 'index', label: 'Index', seconds: 3, from: ['text'] },
      { id: 'pages', label: 'Format pages', seconds: 5, from: ['text'] },
      { id: 'resize', label: 'Resize', seconds: 4, from: ['images'] },
    ],
    [
      { id: 'book', label: 'Export book', seconds: 2 },
      { id: 'cover', label: 'Cover', seconds: 3, from: ['resize'] },
    ],
  ],
  failure: [
    [{ id: 'read', label: 'Read inputs', seconds: 2 }],
    [
      { id: 'check', label: 'Validate', seconds: 3, fail: true },
      { id: 'stats', label: 'Count rows', seconds: 5 },
    ],
    [
      { id: 'save', label: 'Save results', seconds: 2 },
      { id: 'report', label: 'Report', seconds: 2, from: ['stats'] },
    ],
  ],
} satisfies Record<string, RunShape>;

type Preset = keyof typeof presets;
const choices: ReadonlyArray<SegmentedOption<Preset>> = [
  { value: 'checks', label: 'Parallel checks' },
  { value: 'split', label: 'Split inputs' },
  { value: 'failure', label: 'Failed check' },
];

type Edit = { readonly text: string; readonly shape: RunShape };

function ShapeEditor({
  preset,
  edit,
  onApply,
}: {
  readonly preset: Preset;
  readonly edit: Edit | undefined;
  readonly onApply: (edit: Edit | undefined) => void;
}) {
  // One stage per line, with the column brackets visible even in a short editor.
  const original = useMemo(
    () =>
      '[\n' +
      presets[preset]
        .map((column) => `  [${column.map((stage) => JSON.stringify(stage)).join(',\n   ')}]`)
        .join(',\n') +
      '\n]',
    [preset],
  );
  const saved = edit?.text ?? original;
  const [text, setText] = useState(saved);
  const draft = useMemo(() => (text === saved ? undefined : parseShape(text)), [text, saved]);
  const error = draft && 'error' in draft ? draft.error : undefined;

  function apply() {
    if (draft && 'shape' in draft) {
      onApply(text === original ? undefined : { text, shape: draft.shape });
    }
  }

  return (
    <div className={styles.editor}>
      <Field
        label="Run JSON"
        layout="stacked"
        message={
          error
            ? { kind: 'error', text: error }
            : {
                kind: 'hint',
                text: draft
                  ? 'Valid JSON. Apply to start the new run at zero.'
                  : 'The preview uses this JSON.',
              }
        }
      >
        <TextArea
          mono
          rows={7}
          maxBytes={maxBytes}
          value={text}
          onValueChange={setText}
          dirty={text !== saved}
          onCommit={apply}
          onRevert={() => {
            setText(saved);
          }}
        />
      </Field>
      <div className={styles.hint}>
        Use 1–6 columns of 1–4 stages. Give each a unique id and 1–30 whole seconds. Label is
        optional. Set fail to true to fail a stage. Omit from to wait for the whole previous column,
        list its input ids in from, or use [] to start independently.
      </div>
      <div className={styles.row}>
        <Button
          size="compact"
          variant="primary"
          onClick={apply}
          disabledReason={error ?? (draft ? undefined : 'No changes to apply.')}
        >
          Apply JSON
        </Button>
        <Button
          size="compact"
          onClick={() => {
            setText(original);
            if (edit) {
              onApply(undefined);
            }
          }}
        >
          Restore preset
        </Button>
      </div>
    </div>
  );
}

const kinds: Record<string, GraphKind> = {
  stage: { label: 'Stage', hue: 'blue', glyph: 'workflow' },
};
const nouns = {
  node: { noun: 'stage', plural: 'stages' },
  edge: { noun: 'dependency', plural: 'dependencies' },
};

function RunGraph({
  run,
  columns,
  live,
  selectedId,
  onSelect,
}: {
  readonly run: RunSchedule;
  readonly columns: ReadonlyArray<readonly Stage[]>;
  readonly live: boolean;
  readonly selectedId: string;
  readonly onSelect: (id: string | undefined) => void;
}) {
  const edges = useMemo(
    () =>
      run.columns.flatMap((column) =>
        column.flatMap((stage) =>
          stage.from.map((from): CanvasEdge => ({
            id: `${from}>${stage.id}`,
            from,
            to: stage.id,
            role: 'flow',
            state: 'present',
          })),
        ),
      ),
    [run],
  );
  const nodes = useMemo(
    () =>
      columns.flatMap((column, tier) =>
        column.map((stage): CanvasNode => ({
          id: stage.id,
          label: stage.label,
          kind: 'stage',
          tier,
          step: tier,
          state: 'present',
          sublabel: stage.elapsed ? `${stage.status} · ${stage.elapsed}` : stage.status,
          stateLabel: stage.status,
          activity: stage.queued === true || stage.role === 'stopped' ? undefined : stage.role,
        })),
      ),
    [columns],
  );
  return (
    <div className={styles.graph}>
      <GraphCanvas
        state="ready"
        label="Run dependencies"
        layout="flow"
        time={live ? 'live' : 'past'}
        nodes={nodes}
        edges={edges}
        kinds={kinds}
        nouns={nouns}
        selectedId={selectedId}
        onSelect={onSelect}
      />
    </div>
  );
}

type Diagram = 'pipeline' | 'graph';
const diagrams: ReadonlyArray<SegmentedOption<Diagram>> = [
  { value: 'pipeline', label: 'Pipeline' },
  { value: 'graph', label: 'Graph' },
];

function Playback({ shape }: { readonly shape: RunShape }) {
  const run = useMemo(() => schedule(shape), [shape]);
  const [time, setTime] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [diagram, setDiagram] = useState<Diagram>('pipeline');
  const [collapsedIds, setCollapsedIds] = useState<readonly string[]>([]);
  const frame = useMemo(() => frameAt(run, time), [run, time]);
  const { selectedId, onSelect, following, onFollowingChange } = usePipelineSelection(
    frame.currentId,
  );
  const selected = frame.byId.get(selectedId)!;
  const finished = frame.next === undefined;
  const live = playing && !finished;

  const [attempt, setAttempt] = useState(0);
  const step = usePlaybackStep({
    id: `${attempt}:${time}`,
    playing: live,
    durationMs: 1000,
    onAdvance: () => {
      setTime(time + 1);
    },
  });

  function restart(play: boolean) {
    setAttempt((previous) => previous + 1);
    setTime(0);
    setPlaying(play);
    setCollapsedIds([]);
    onFollowingChange(true);
  }

  return (
    <div className={styles.preview}>
      <div className={styles.bar}>
        <div className={styles.row}>
          <Button
            size="compact"
            variant="primary"
            icon={live ? 'pause' : 'play'}
            onClick={() => {
              if (finished) {
                restart(true);
              } else {
                setPlaying(!live);
              }
            }}
          >
            {finished ? 'Replay' : live ? 'Pause' : 'Play'}
          </Button>
          <Button
            size="compact"
            description="Pause at the next event"
            disabledReason={finished ? 'No more events.' : undefined}
            onClick={() => {
              setPlaying(false);
              setTime(frame.next!);
            }}
          >
            Step
          </Button>
          <Button
            size="compact"
            icon="rotate-ccw"
            onClick={() => {
              restart(false);
            }}
          >
            Reset
          </Button>
        </div>
        <div className={styles.row}>
          <span className={styles.clock}>
            {clock(time)} / {clock(run.duration)}
          </span>
          <Status
            role={finished ? (frame.failed ? 'error' : 'healthy') : live ? 'running' : 'stopped'}
          >
            {finished ? (frame.failed ? 'Failed' : 'Complete') : live ? 'Playing' : 'Paused'}
          </Status>
        </div>
        <FollowLive following={following} onFollowingChange={onFollowingChange} />
      </div>
      <div className={styles.bar}>
        <SegmentedControl
          label="Diagram"
          options={diagrams}
          value={diagram}
          onValueChange={setDiagram}
        />
        <span className={styles.selection}>
          {following ? 'Following' : 'Pinned'} <strong>{selected.label}</strong> · {selected.status}{' '}
          {selected.elapsed}
        </span>
      </div>
      {diagram === 'pipeline' ? (
        <Pipeline
          label="Run stages"
          columns={frame.columns}
          selectedId={selectedId}
          onSelect={onSelect}
          live={live}
        />
      ) : (
        <RunGraph
          run={run}
          columns={frame.columns}
          selectedId={selectedId}
          onSelect={onSelect}
          live={live}
        />
      )}
      <div className={styles.event} role="status">
        <span className={styles.clock}>{clock(frame.event.at)}</span>
        <span>{frame.event.text}</span>
      </div>
      <div className={styles.views}>
        <div className={styles.tree}>
          <div className={styles.title}>Stage tree</div>
          <PipelineTree
            label="Stage tree"
            rows={frame.tree}
            selectedId={selectedId}
            onSelect={onSelect}
            live={live}
            collapsedIds={collapsedIds}
            onCollapsedIdsChange={setCollapsedIds}
          />
        </div>
        <div className={styles.timing}>
          <div className={styles.axis}>
            <Timeline
              label="Run timing"
              caption="Run timing"
              domain={[0, run.duration]}
              format={String}
              unit="s"
              rows={frame.timeline}
              now={{ at: time, label: `Playhead at ${clock(time)}`, tone: 'info' }}
              playback={finished ? undefined : { clock: step, to: time + 1 }}
              selectedId={selectedId}
              onSelect={onSelect}
              live={live}
            />
          </div>
        </div>
      </div>
    </div>
  );
}

function RunPlayground() {
  const [preset, setPreset] = useState<Preset>('checks');
  const [editing, setEditing] = useState(false);
  const [edits, setEdits] = useState<Partial<Record<Preset, Edit | undefined>>>({});
  const [revision, setRevision] = useState(0);
  const edit = edits[preset];
  return (
    <>
      <div className={styles.bar}>
        <SegmentedControl
          label="Run preset"
          options={choices}
          value={preset}
          onValueChange={setPreset}
        />
        <div className={styles.row}>
          {edit && <span className={styles.hint}>Edited</span>}
          <Button
            size="compact"
            icon="braces"
            aria-expanded={editing}
            onClick={() => {
              setEditing(!editing);
            }}
          >
            {editing ? 'Close editor' : 'Edit JSON'}
          </Button>
        </div>
      </div>
      {editing && (
        <ShapeEditor
          key={preset}
          preset={preset}
          edit={edit}
          onApply={(value) => {
            setEdits({ ...edits, [preset]: value });
            setRevision(revision + 1);
          }}
        />
      )}
      <Playback key={`${preset}:${revision}`} shape={edit?.shape ?? presets[preset]} />
    </>
  );
}

/**
 * Play a fork and join, follow separate paths or see which stages a failure skips. Select a stage in any view to pin it.
 * Edit a preset as JSON to try your own dependencies, timings and outcomes.
 * @layout padded
 */
export function LivePlayground() {
  const [open, setOpen] = useState(false);
  return (
    <div className={styles.playground}>
      <div className={styles.bar}>
        <span className={styles.hint}>
          {open
            ? 'Step to the next event. Select a stage to pin it across views.'
            : 'Try three runs or edit the stages and dependencies as JSON.'}
        </span>
        <Button
          size="compact"
          variant={open ? 'ghost' : 'primary'}
          aria-expanded={open}
          onClick={() => {
            setOpen(!open);
          }}
        >
          {open ? 'Close playground' : 'Open playground'}
        </Button>
      </div>
      {open && <RunPlayground />}
    </div>
  );
}
