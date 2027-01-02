import {
  Badge,
  Button,
  EmptyState,
  InspectorPanel,
  Notice,
  Pending,
  ResourceRef,
  Status,
  Text,
  type InspectorPanelRow,
} from '@omniviewdev/kit';
import {
  nameOf,
  type Details,
  type EdgeInspector,
  type NodeInspector,
  type MissingInspector,
  type StubInspector,
} from '../core/inspector';
import { calledOf } from '@omniviewdev/runtime/api';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { detailsKnownOf, inspectorMark, typeDetailsOf, whenText, type Say } from '../core/present';
import {
  dimensionLabel,
  INSPECTOR,
  LANDMARK,
  MISSING,
  NO_PAGE,
  relationshipSense,
  relationshipTitle,
  relationshipWord,
} from '../words';
import { EdgeFactsView, NodeFactsView } from './Facts';
import type { DetailsPaneProps } from './GraphPage';
import { Marks } from './Marks';
import { RecordedFacts } from './RecordedFacts';
import styles from './Page.module.css';
import { SchemaCards } from './Schema';

// The details of what is selected: a resource (its identity, the labels and the details that were recorded at the time shown, and the relationships it has in the graph) or a relationship (its two ends, and since when). A resource that is gone, last known or only referred to
// says so with a mark and a status, and a tip is a name. Reading the details is the model's; this draws what it holds. No sentence stands in it.

type Props = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say };

function DetailsState({
  model,
  details,
}: {
  readonly model: GraphModel;
  readonly details: Details | undefined;
}) {
  if (details === undefined || details.kind === 'loading') {
    return (
      <Pending>
        <Status role="progress">{INSPECTOR.loading}</Status>
      </Pending>
    );
  }

  if (details.kind === 'failed') {
    return (
      <Notice
        tone="error"
        title={INSPECTOR.failed}
        description={INSPECTOR.failedWhy}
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

  return details.kind === 'absent' ? (
    <Marks marks={[{ icon: 'circle-dashed', ...INSPECTOR.marks.absent }]} />
  ) : null;
}

function Relationships({
  state,
  inspector,
}: {
  readonly state: GraphSnapshot;
  readonly inspector: NodeInspector;
}) {
  const unrecorded =
    state.access.kind === 'ready' ? state.access.recording.unrecordedRelationships : [];
  if (inspector.relations.length === 0 && unrecorded.length === 0) {
    return null;
  }

  return (
    <div className={styles.block}>
      <div className={styles.heading}>
        <Text as="h3" variant="title">
          {INSPECTOR.relationships}
        </Text>
        {unrecorded.length === 0 ? null : (
          <Badge
            icon="eye-off"
            {...INSPECTOR.marks.unrecordedRelationships(unrecorded.map(relationshipTitle))}
          />
        )}
      </div>
      {inspector.relations.length === 0 ? null : (
        <ul className={styles.relations}>
          {inspector.relations.map((relation) => (
            <li key={relation.id} className={styles.relation}>
              <span className={styles.relationWord}>
                {relationshipSense(relation.type, relation.direction)}
              </span>
              {relation.other.stub ? (
                <>
                  <ResourceRef
                    kind={state.kindName(relation.other.type)}
                    type={relation.other.visual.type}
                    state="stub"
                  />
                  <Badge icon="shield-off" {...INSPECTOR.marks.stub} focusable={false} />
                </>
              ) : (
                <ResourceRef
                  kind={state.kindName(relation.other.type)}
                  name={relation.other.name}
                  visual={relation.other.visual.visual}
                  type={relation.other.visual.type}
                  state={relation.other.state === 'live' ? undefined : 'removed'}
                  target={
                    relation.other.resource === undefined
                      ? undefined
                      : { resource: relation.other.resource }
                  }
                  unavailable={NO_PAGE}
                />
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function NodeDetails({
  model,
  state,
  say,
  inspector,
}: Props & { readonly inspector: NodeInspector }) {
  const { node } = inspector;
  const { address } = node.resource.reference;
  const called = calledOf(node);
  const { details } = state;
  const ready = details?.kind === 'ready' ? details : undefined;
  const rows: InspectorPanelRow[] = [
    { label: INSPECTOR.kind, value: state.kindName(address.type) },
    ...(called.id === undefined ? [] : [{ label: INSPECTOR.id, value: called.id }]),
    ...address.scope.map((entry) => ({
      label: dimensionLabel(entry.dimension),
      value: entry.value,
    })),
    ...(ready === undefined
      ? []
      : [{ label: INSPECTOR.began, value: whenText(ready.recorded.began, say, 'row') }]),
  ];
  const mark = inspectorMark(
    { unresolved: node.unresolved, unobserved: node.unobserved, removed: ready?.removed?.when },
    say,
  );
  return (
    <InspectorPanel
      title={called.name}
      visual={inspector.visual}
      meta={state.kindName(address.type)}
      status={
        node.unresolved
          ? { role: 'attention', label: INSPECTOR.onlyReferenced }
          : node.unobserved
            ? { role: 'attention', label: INSPECTOR.lastKnown }
            : node.state === 'live'
              ? { role: 'healthy', label: INSPECTOR.stateExists }
              : {
                  role: 'stopped',
                  label: node.state === 'historical' ? INSPECTOR.replaced : INSPECTOR.removedTitle,
                }
      }
      rows={rows}
      onClose={
        state.selection === undefined
          ? undefined
          : () => {
              model.select(undefined);
            }
      }
    >
      <NodeFactsView facts={inspector.facts} say={say} />
      {mark === undefined ? null : <Marks marks={[mark]} />}
      {node.unresolved || state.selection === undefined ? null : (
        <DetailsState model={model} details={details} />
      )}
      {ready?.scanCut === true ? (
        <Marks marks={[{ icon: 'circle-half', tone: 'warning', ...INSPECTOR.marks.timesScan }]} />
      ) : null}
      {ready === undefined ? null : detailsKnownOf(state, node.resource) ? (
        <RecordedFacts recorded={ready.recorded} kindDetails={typeDetailsOf(state, address.type)} />
      ) : (
        <Marks marks={[{ icon: 'lock', ...INSPECTOR.marks.detailsWithheld }]} />
      )}
      <Relationships state={state} inspector={inspector} />
    </InspectorPanel>
  );
}

/** What is selected when it is a resource that a link reaches and this window may not read: the kind, the mark of its plugin's kind and that it is not readable. No name, no link, no fact, no version and no relationship is listed: none is known. */
export function StubDetails({
  state,
  inspector,
  onClose,
}: Pick<Props, 'state'> & { readonly inspector: StubInspector; readonly onClose: () => void }) {
  const kind = state.kindName(inspector.stub.type);
  return (
    <InspectorPanel
      title={kind}
      visual={inspector.visual}
      rows={[{ label: INSPECTOR.kind, value: kind }]}
      onClose={onClose}
    >
      <ResourceRef kind={kind} type={inspector.visual.type} state="stub" />
      <Marks marks={[{ icon: 'shield-off', ...INSPECTOR.marks.stub }]} />
    </InspectorPanel>
  );
}

/** What is selected when it is something that a resource leads to and the connection does not have: its name, its kind and that it is not found. */
export function MissingDetails({
  inspector,
  onClose,
}: {
  readonly inspector: MissingInspector;
  readonly onClose: () => void;
}) {
  return (
    <InspectorPanel
      title={inspector.missing.name}
      visual={inspector.visual}
      rows={[{ label: INSPECTOR.kind, value: inspector.missing.kind }]}
      onClose={onClose}
    >
      <Marks marks={[{ icon: 'triangle-alert', tone: 'warning', ...MISSING }]} />
    </InspectorPanel>
  );
}

function EdgeDetails({
  model,
  state,
  say,
  inspector,
}: Props & { readonly inspector: EdgeInspector }) {
  const { edge, source, target } = inspector;
  const ended = edge.edge.to === '' ? undefined : edge.edge.to;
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
  ];
  return (
    <InspectorPanel
      title={INSPECTOR.edgeTitle(sourceName, relationshipWord(edge.edge.type), targetName)}
      icon="network"
      meta={INSPECTOR.relationship}
      status={
        ended === undefined
          ? { role: 'healthy', label: INSPECTOR.stateExists }
          : { role: 'stopped', label: INSPECTOR.stateEnded }
      }
      rows={rows}
      onClose={() => {
        model.select(undefined);
      }}
    >
      {ended === undefined ? null : (
        <Marks
          marks={[{ icon: 'circle-minus', ...INSPECTOR.marks.edgeEnded(say.moment(ended)) }]}
        />
      )}
      <EdgeFactsView facts={inspector.facts} say={say} id={edge.id} explain={state.explainEdge} />
    </InspectorPanel>
  );
}

export function Inspector({
  model,
  state,
  say,
  pane,
}: Props & { readonly pane?: DetailsPaneProps }) {
  const { inspector, schema } = state;
  return (
    <aside {...pane} className={styles.details} aria-label={LANDMARK.inspector}>
      {schema.shown ? (
        <SchemaCards model={model} state={state} say={say} />
      ) : inspector === undefined ? (
        <EmptyState compact icon={INSPECTOR.empty.icon} title={INSPECTOR.empty.title} />
      ) : inspector.kind === 'node' ? (
        <NodeDetails model={model} state={state} say={say} inspector={inspector} />
      ) : inspector.kind === 'missing' ? (
        <MissingDetails
          inspector={inspector}
          onClose={() => {
            model.select(undefined);
          }}
        />
      ) : inspector.kind === 'stub' ? (
        <StubDetails
          state={state}
          inspector={inspector}
          onClose={() => {
            model.select(undefined);
          }}
        />
      ) : (
        <EdgeDetails model={model} state={state} say={say} inspector={inspector} />
      )}
    </aside>
  );
}
