import {
  Badge,
  Chip,
  GraphCanvas,
  InspectorPanel,
  parseInstant,
  ResourceChip,
  Text,
  type GraphLegend,
  type IconName,
  type InspectorPanelProps,
  type InspectorPanelRow,
} from '@omniviewdev/kit';
import type { GraphHistoryTypeState } from '@omniviewdev/runtime/models';
import { connectionVisualKey, typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { useMaybeNotices } from '../../shell/notices/context';
import { copyToClipboard } from '../../shell/panel/logs/clipboard';
import { bytesText } from '../../shell/settings/view/compactionCost';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { connectionName, type Say } from '../core/present';
import {
  factsOf,
  joinsOfKind,
  labelKeysOf,
  MORE_KINDS,
  ringLabelsOf,
  type KindJoin,
  type SchemaKind,
  type SchemaMap,
} from '../core/schema';
import { spanText } from '../core/time';
import { GRAPH_PAGE, paramsOf } from '../route';
import {
  ACCESS,
  CANVAS,
  CONNECTION,
  relationshipSense,
  relationshipTitle,
  SCHEMA,
  typeStateLabel,
} from '../words';
import { Recording, RecordingStatus } from './Explorer';
import { Marks } from './Marks';
import styles from './Page.module.css';

// The first open of Explore: the map of the kinds of a connection on the canvas, and in the pane beside it the card of the connection (nothing chosen) or of the kind that is chosen on the map. Every value comes from `core/schema.ts`; a choice is a call on the model.
// The kind chosen on the map is the kind the finder looks through, so its resources are listed by the finder's own read, 50 to a page, and choosing one centres Explore as it does in the left pane. Nothing here is a sentence: a count, a name, a glyph with its name.

type Props = { readonly model: GraphModel; readonly state: GraphSnapshot };

/** What the key of the map says: a sample of a kind, of a kind that is starting, of one that is only named, and of a relationship with its head and without. */
const LEGEND: GraphLegend = {
  title: CANVAS.key,
  entries: [
    { kind: 'node', state: 'present', label: SCHEMA.key.kind },
    { kind: 'node', state: 'unavailable', label: SCHEMA.key.starting },
    { kind: 'node', state: 'unknown', label: SCHEMA.key.referred },
    { kind: 'edge', state: 'present', label: SCHEMA.key.joined },
    { kind: 'edge', state: 'present', directed: false, label: SCHEMA.key.undirected },
    { kind: 'more', label: SCHEMA.key.itself },
  ],
};

/** The map of the connection's kinds, drawn in the canvas the graph is drawn in: a node for each kind (its glyph, its name and how many there are), a line for each way two kinds are joined (its word and how many). The states of reading are the canvas's own. */
export function SchemaCanvas({ model, state }: Props) {
  const { schema } = state;
  const { view } = schema;
  switch (view.kind) {
    case 'idle':
    case 'loading':
      return <GraphCanvas state="loading" label={SCHEMA.label(0, 0)} />;
    case 'failed':
      return (
        <GraphCanvas
          state="failed"
          label={SCHEMA.label(0, 0)}
          title={CANVAS.failed}
          onRetry={() => {
            model.retry('catalog');
          }}
        />
      );
    case 'ready': {
      const { map } = view;
      if (map.nodes.length === 0) {
        return (
          <GraphCanvas
            state="empty"
            label={SCHEMA.label(0, 0)}
            icon={ACCESS.starting.icon}
            title={ACCESS.starting.title}
          />
        );
      }

      return (
        <GraphCanvas
          state="ready"
          label={SCHEMA.label(map.totals.kinds, map.edges.length)}
          nodes={map.nodes}
          edges={map.edges}
          kinds={map.kindStyles}
          nouns={SCHEMA.nouns}
          centreId={map.centreId}
          selectedId={schema.selected}
          steps={map.steps}
          ringLabels={ringLabelsOf(map)}
          legend={LEGEND}
          view={state.ui.display}
          viewToggle="external"
          onSelect={(id) => {
            // The node that stands for the kinds the map leaves out is no kind: choosing it chooses nothing.
            if (id !== MORE_KINDS) {
              model.setFinderType(id);
            }
          }}
          onViewChange={model.setDisplay}
        />
      );
    }
  }
}

// ---- The card of the connection ----

/** The rows of the card of the connection: what is known of it, as values. A row is left out until its value is known. */
function connectionRows(state: GraphSnapshot, say: Say): readonly InspectorPanelRow[] {
  const { access, schema } = state;
  if (access.kind !== 'ready') {
    return [];
  }

  const facts = factsOf({
    recording: access.recording,
    historyStart: access.historyStart,
    map: schema.view.kind === 'ready' ? schema.view.map : undefined,
    usedBytes: schema.usedBytes,
    updates: schema.updates,
  });
  const counted = (
    held: { readonly count: number; readonly atLeast: boolean } | undefined,
  ): string | undefined =>
    held === undefined ? undefined : `${SCHEMA.count(held.count)}${held.atLeast ? '+' : ''}`;
  const start = facts.since === undefined ? undefined : parseInstant(facts.since);
  const now = parseInstant(state.now);
  const rows: Array<readonly [string, string | undefined]> = [
    [
      SCHEMA.connection.since,
      facts.since === undefined
        ? undefined
        : start === undefined || now === undefined || now < start
          ? say.moment(facts.since)
          : SCHEMA.connection.sinceValue(say.moment(facts.since), spanText(now - start)),
    ],
    [SCHEMA.connection.kinds, facts.kinds === undefined ? undefined : SCHEMA.count(facts.kinds)],
    [SCHEMA.connection.resources, counted(facts.resources)],
    [SCHEMA.connection.relationships, counted(facts.relationships)],
    [
      SCHEMA.connection.disk,
      facts.usedBytes === undefined ? undefined : bytesText(facts.usedBytes),
    ],
    [
      SCHEMA.connection.updates,
      facts.updates === undefined ? undefined : SCHEMA.connection[facts.updates].label,
    ],
  ];
  return rows.flatMap(([label, value]) => (value === undefined ? [] : [{ label, value }]));
}

/** The resources centred earlier in this window, as chips that open them: each is a link to Explore on the resource, as a resource in the Query view's answer is. */
function Recent({ state }: { readonly state: GraphSnapshot }) {
  const { recent } = state.schema;
  if (recent.length === 0) {
    return null;
  }

  return (
    <div className={styles.block}>
      <Text as="h3" variant="title">
        {SCHEMA.connection.recent}
      </Text>
      <ul className={styles.chips}>
        {recent.map(({ address, addressKey }) => (
          <li key={addressKey}>
            <ResourceChip
              kind={state.kindName(address.type)}
              type={typeVisualKey(address.provider, address.type)}
              icon="box"
              to={{
                page: GRAPH_PAGE,
                params: paramsOf({
                  plugin: state.request.plugin,
                  connection: state.request.connection,
                  resource: address,
                  at: undefined,
                  depth: undefined,
                  compare: undefined,
                  view: 'explore',
                }),
              }}
            >
              {address.id}
            </ResourceChip>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** What is known of the connection, with nothing chosen on the map: its name and glyph, what the host records of it, and the values of what is recorded. */
function ConnectionCard({ state, say }: { readonly state: GraphSnapshot; readonly say: Say }) {
  const { access, connections } = state;
  if (access.kind !== 'ready') {
    return null;
  }

  const current = connections.kind === 'ready' ? connections.current : undefined;
  return (
    <InspectorPanel
      title={connectionName(state)}
      icon="server"
      {...(current === undefined
        ? {}
        : {
            visual: {
              visual: connectionVisualKey(current.plugin, current.key),
              fallback: 'server' as const,
            },
          })}
      stateMark={<RecordingStatus state={state} />}
      rows={connectionRows(state, say)}
    >
      <Recent state={state} />
    </InspectorPanel>
  );
}

// ---- The card of a kind ----

/** What a kind is doing, as the role of the status under its name: starting is progress, and the rest are as the rail's list of what is recorded draws them. A kind that is recorded has the dot, as the rail's connection has, and is not here. */
const KIND_ROLES: Readonly<
  Record<Exclude<GraphHistoryTypeState, 'recording'>, 'progress' | 'attention' | 'stopped'>
> = {
  starting: 'progress',
  interrupted: 'attention',
  stopped: 'stopped',
  incomplete: 'attention',
  noEnvironment: 'stopped',
  overLimit: 'stopped',
  unsupportedScope: 'stopped',
};

const JOIN_GLYPHS: Readonly<Record<KindJoin['direction'], IconName>> = {
  out: 'arrow-right',
  in: 'arrow-left',
  none: 'minus',
};

/** One way the kind is joined to another: which end of the relationship the kind is (a glyph with its name), the relationship in the words of that end, the other kind and how many there are. */
function JoinRow({
  join,
  state,
  map,
}: {
  readonly join: KindJoin;
  readonly state: GraphSnapshot;
  readonly map: SchemaMap;
}) {
  const other = map.byToken.get(join.other);
  const name = other?.name ?? state.kindName(join.other);
  const word =
    join.direction === 'none'
      ? relationshipTitle(join.type)
      : relationshipSense(join.type, join.direction === 'out' ? 'out' : 'up');
  const { provider } = state.query;
  return (
    <li className={styles.relation}>
      <Badge
        icon={JOIN_GLYPHS[join.direction]}
        label={SCHEMA.kind[join.direction]}
        focusable={false}
      />
      <span className={styles.relationWord}>{word}</span>
      <ResourceChip
        kind={SCHEMA.key.kind}
        {...(provider === '' ? {} : { type: typeVisualKey(provider, join.other) })}
        icon="box"
      >
        {name}
      </ResourceChip>
      <span
        className={styles.joinCount}
      >{`${SCHEMA.count(join.count)}${join.atLeast ? '+' : ''}`}</span>
    </li>
  );
}

function KindCard({
  model,
  state,
  kind,
  map,
}: Props & { readonly kind: SchemaKind; readonly map: SchemaMap }) {
  const { schema } = state;
  const announce = useMaybeNotices()?.announcer.polite.announce;
  const joins = joinsOfKind(map.joins, kind.token);
  const keys = labelKeysOf(schema.labelKeys.carriers, kind.token);
  const { provider } = state.query;
  const status: InspectorPanelProps['status'] =
    kind.referred || kind.state === undefined || kind.state === 'recording'
      ? undefined
      : { role: KIND_ROLES[kind.state], label: typeStateLabel(kind.state) };
  // The dot is Recording, and the dotted ring a kind that a relationship only names, as on the map; every other state is a status.
  const mark = kind.referred ? (
    <Marks marks={[{ icon: 'circle-dashed', label: SCHEMA.referred }]} />
  ) : kind.state === 'recording' ? (
    <Recording>{CONNECTION.recording}</Recording>
  ) : undefined;
  const rows: InspectorPanelRow[] = [
    { label: SCHEMA.kind.token, value: kind.token, mono: true, copyLabel: SCHEMA.kind.copyToken },
    ...(kind.referred || kind.state === 'starting'
      ? []
      : [{ label: SCHEMA.kind.count, value: SCHEMA.count(kind.count) }]),
  ];
  return (
    <InspectorPanel
      title={kind.name}
      icon="box"
      {...(provider === ''
        ? {}
        : { visual: { type: typeVisualKey(provider, kind.token), fallback: 'box' as const } })}
      status={status}
      stateMark={mark}
      rows={rows}
      onClose={() => {
        model.setFinderType(undefined);
      }}
      onCopy={(value) => {
        void copyToClipboard(value).then((copied) => {
          announce?.(copied ? SCHEMA.kind.copied : SCHEMA.kind.copyFailed);
        });
      }}
    >
      {joins.length === 0 ? null : (
        <div className={styles.block}>
          <Text as="h3" variant="title">
            {SCHEMA.kind.relationships}
          </Text>
          <ul className={styles.relations}>
            {joins.map((join) => (
              <JoinRow key={join.id} join={join} state={state} map={map} />
            ))}
          </ul>
        </div>
      )}
      {keys.length === 0 && schema.labelKeys.read !== 'failed' ? null : (
        <div className={styles.block}>
          <Text as="h3" variant="title">
            {SCHEMA.kind.labelKeys}
          </Text>
          {schema.labelKeys.read === 'failed' ? (
            <Marks marks={[{ icon: 'circle-dashed', tone: 'warning', ...SCHEMA.kind.notRead }]} />
          ) : (
            <ul className={styles.chips}>
              {keys.map(({ key, count }) => (
                <li key={key}>
                  <Chip count={count}>{key}</Chip>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </InspectorPanel>
  );
}

/** The pane beside the map: the card of the kind that is chosen on it, else the card of the connection. */
export function SchemaCards({ model, state, say }: Props & { readonly say: Say }) {
  const { schema } = state;
  const map = schema.view.kind === 'ready' ? schema.view.map : undefined;
  const kind =
    map === undefined || schema.selected === undefined
      ? undefined
      : map.byToken.get(schema.selected);
  return map === undefined || kind === undefined ? (
    <ConnectionCard state={state} say={say} />
  ) : (
    <KindCard model={model} state={state} kind={kind} map={map} />
  );
}
