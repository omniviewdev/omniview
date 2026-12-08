import { Button, EmptyState, InspectorPanel, Notice, ResourceChip, Status, Text, type InspectorPanelRow } from '@omniviewdev/kit';
import type { Details, EdgeInspector, NodeInspector } from '../core/inspector';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { inspectorNotice, typeDetailsOf, whenText, type Say } from '../core/present';
import { dimensionLabel, INSPECTOR, LANDMARK, relationshipSense, relationshipTitle, relationshipWord } from '../words';
import { RecordedFacts } from './RecordedFacts';
import styles from './Page.module.css';

// The details of what is selected: a resource (its identity, the labels and the details that were recorded at the time shown, and the relationships it has in the graph) or a relationship (its two ends, and since when). A resource that is gone says
// when it was removed, and one whose kind was not observed says what is shown is the last known state. Reading the details is the model's; this draws what it holds.

type Props = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say };

function DetailsState({ model, details }: { readonly model: GraphModel; readonly details: Details | undefined }) {
  if (details === undefined || details.kind === 'loading') {
    return <Status role="progress">{INSPECTOR.loading}</Status>;
  }

  if (details.kind === 'failed') {
    return (
      <Notice
        tone="error"
        title={INSPECTOR.failed}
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
        {INSPECTOR.failedWhy}
      </Notice>
    );
  }

  return details.kind === 'absent' ? <p className={styles.note}>{INSPECTOR.absent}</p> : null;
}

function Relationships({ state, inspector }: { readonly state: GraphSnapshot; readonly inspector: NodeInspector }) {
  const unrecorded = state.access.kind === 'ready' ? state.access.recording.unrecordedRelationships : [];
  return (
    <div className={styles.block}>
      <Text as="h3" variant="title">
        {INSPECTOR.relationships}
      </Text>
      {inspector.relations.length === 0 ? (
        <p className={styles.note}>{INSPECTOR.noRelationships}</p>
      ) : (
        <ul className={styles.relations}>
          {inspector.relations.map((relation) => (
            <li key={relation.id} className={styles.relation}>
              <span className={styles.relationWord}>{relationshipSense(relation.type, relation.direction)}</span>
              <ResourceChip kind={state.kindName(relation.other.type)} type={relation.other.visual.type} icon="box">
                {relation.other.name}
              </ResourceChip>
            </li>
          ))}
        </ul>
      )}
      {unrecorded.length === 0 ? null : <p className={styles.note}>{INSPECTOR.unrecorded(unrecorded.map(relationshipTitle))}</p>}
    </div>
  );
}

function NodeDetails({ model, state, say, inspector }: Props & { readonly inspector: NodeInspector }) {
  const { node } = inspector;
  const { address } = node.resource.reference;
  const { details } = state;
  const ready = details?.kind === 'ready' ? details : undefined;
  const rows: InspectorPanelRow[] = [
    { label: INSPECTOR.kind, value: state.kindName(address.type) },
    ...address.scope.map((entry) => ({ label: dimensionLabel(entry.dimension), value: entry.value })),
    ...(ready === undefined ? [] : [{ label: INSPECTOR.began, value: whenText(ready.recorded.began, say, 'row') }]),
  ];
  const notice = inspectorNotice({ unresolved: node.unresolved, unobserved: node.unobserved, removed: ready?.removed?.when }, say);
  return (
    <InspectorPanel
      title={address.id}
      visual={inspector.visual}
      meta={state.kindName(address.type)}
      status={node.unresolved ? { role: 'attention', label: INSPECTOR.notRecorded } : node.unobserved ? { role: 'attention', label: INSPECTOR.lastKnown } : node.state === 'live' ? { role: 'healthy', label: INSPECTOR.stateExists } : { role: 'stopped', label: node.state === 'historical' ? INSPECTOR.replaced : INSPECTOR.removedTitle }}
      rows={rows}
      notice={notice}
      onClose={() => {
        model.select(undefined);
      }}
    >
      {node.unresolved ? null : <DetailsState model={model} details={details} />}
      {ready?.scanCut === true ? <Notice tone="warning">{INSPECTOR.timesScan}</Notice> : null}
      {ready === undefined ? null : <RecordedFacts recorded={ready.recorded} kindDetails={typeDetailsOf(state, address.type)} />}
      <Relationships state={state} inspector={inspector} />
    </InspectorPanel>
  );
}

function EdgeDetails({ model, state, say, inspector }: Props & { readonly inspector: EdgeInspector }) {
  const { edge, source, target } = inspector;
  const ended = edge.edge.to === '' ? undefined : edge.edge.to;
  const rows: InspectorPanelRow[] = [
    { label: INSPECTOR.from, value: `${state.kindName(source.type)} ${source.name}` },
    { label: INSPECTOR.to, value: `${state.kindName(target.type)} ${target.name}` },
    { label: INSPECTOR.since, value: say.moment(edge.edge.from) },
    ...(ended === undefined ? [] : [{ label: INSPECTOR.until, value: say.moment(ended) }]),
  ];
  return (
    <InspectorPanel
      title={INSPECTOR.edgeTitle(source.name, relationshipWord(edge.edge.type), target.name)}
      icon="network"
      meta={INSPECTOR.relationship}
      status={ended === undefined ? { role: 'healthy', label: INSPECTOR.stateExists } : { role: 'stopped', label: INSPECTOR.stateEnded }}
      rows={rows}
      notice={ended === undefined ? undefined : { tone: 'info', message: INSPECTOR.edgeEnded(say.moment(ended)) }}
      onClose={() => {
        model.select(undefined);
      }}
    />
  );
}

export function Inspector({ model, state, say }: Props) {
  const { inspector } = state;
  return (
    <aside className={styles.details} aria-label={LANDMARK.inspector}>
      {inspector === undefined ? (
        <EmptyState compact icon="target" title={INSPECTOR.empty.title} hint={INSPECTOR.empty.hint} />
      ) : inspector.kind === 'node' ? (
        <NodeDetails model={model} state={state} say={say} inspector={inspector} />
      ) : (
        <EdgeDetails model={model} state={state} say={say} inspector={inspector} />
      )}
    </aside>
  );
}
