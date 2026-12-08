import { Button, DiffView, EmptyState, InspectorPanel, Notice, type InspectorPanelRow } from '@omniviewdev/kit';
import { instantOfEntry, notedGroups, type VersionDetail } from '../core/history';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { typeDetailsOf, whenText, type Say } from '../core/present';
import { visualOf } from '../core/scene';
import { addressKeyOf } from '../route';
import { dimensionLabel, endReasonWord, HISTORY, INSPECTOR, LANDMARK } from '../words';
import styles from './Page.module.css';
import { RecordedFacts } from './RecordedFacts';

// The pane of the History view that says one version in full: when it began and ended, what changed from the version before it (a comparison of two versions, never of the graph), and what was recorded in it. A version found after a gap is
// not dated: it says between which moments it began. What a version does not hold (the relationships of the resource) is said, with the way to see them. Reading is the model's; this draws what it holds.

type Props = { readonly model: GraphModel; readonly state: GraphSnapshot; readonly say: Say; readonly timeZone: string | undefined };

function Comparison({ model, state, say, timeZone, detail }: Props & { readonly detail: VersionDetail }) {
  const { compare, entry } = detail;
  switch (compare.kind) {
    case 'first':
      return (
        <Notice tone="info" title={HISTORY.pane.firstTitle}>
          {HISTORY.pane.firstHint}
        </Notice>
      );
    case 'sensitive':
      return <p className={styles.note}>{HISTORY.pane.sensitive}</p>;
    case 'unread': {
      const { versions } = state.history;
      const more = versions.kind === 'ready' && versions.more.kind === 'available';
      return (
        <div className={styles.block}>
          <p className={styles.note}>{HISTORY.pane.unread}</p>
          {more ? (
            <Button
              onClick={() => {
                model.loadMoreVersions();
              }}
            >
              {HISTORY.pane.loadOlder}
            </Button>
          ) : null}
        </div>
      );
    }

    case 'diff': {
      const after = entry.kind === 'version' && entry.version.fromGap !== '' ? entry.version : undefined;
      const groups = after === undefined ? compare.groups : notedGroups(compare.groups, HISTORY.pane.undatedBegan(say.moment(after.fromGap), say.moment(after.from)));
      const resource = state.request.resource;
      return (
        <div className={styles.diff}>
          <DiffView state="ready" aria-label={HISTORY.compare(resource === undefined ? '' : `${state.kindName(resource.type)} ${resource.id}`)} before={compare.before} after={compare.after} groups={groups} zone={state.ui.zone} timeZone={timeZone} />
        </div>
      );
    }
  }
}

/** What was recorded in the version. A kind that records only identity and relationships has said so in the comparison, and has nothing more to list; a removal holds nothing. */
function Held({ state, detail, type }: { readonly state: GraphSnapshot; readonly detail: VersionDetail; readonly type: string }) {
  if (detail.compare.kind === 'sensitive') {
    return null;
  }

  return detail.recorded === undefined ? <p className={styles.note}>{HISTORY.pane.removedNothing}</p> : <RecordedFacts recorded={detail.recorded} kindDetails={typeDetailsOf(state, type)} />;
}

function Version({ model, state, say, timeZone, detail }: Props & { readonly detail: VersionDetail }) {
  const address = state.request.resource;
  if (address === undefined) {
    return null;
  }

  const { entry } = detail;
  const last = entry.kind === 'removal' ? entry.last : entry.version;
  const began = { at: last.from, after: last.fromGap };
  const ended = last.to === '' ? undefined : { at: last.to, after: last.toGap };
  const undated = entry.kind === 'removal' ? (ended !== undefined && ended.after !== '' ? ended : undefined) : began.after === '' ? undefined : began;
  const rows: InspectorPanelRow[] = [
    { label: INSPECTOR.kind, value: state.kindName(address.type) },
    ...address.scope.map((scope) => ({ label: dimensionLabel(scope.dimension), value: scope.value })),
    ...(entry.kind === 'removal'
      ? [{ label: HISTORY.pane.removedAt, value: ended === undefined ? '' : whenText(ended, say, 'row') }]
      : [
        { label: HISTORY.pane.began, value: whenText(began, say, 'row') },
        { label: HISTORY.pane.ended, value: ended === undefined ? HISTORY.pane.current : whenText(ended, say, 'row') },
        ...(ended === undefined ? [] : [{ label: HISTORY.pane.endedBecause, value: endReasonWord(last.endReason) }]),
      ]),
  ];
  const at = instantOfEntry(entry);
  const notice =
    undated === undefined
      ? undefined
      : { tone: 'info' as const, title: HISTORY.pane.undatedTitle, message: (entry.kind === 'removal' ? HISTORY.pane.undatedRemoved : HISTORY.pane.undatedBegan)(say.moment(undated.after), say.moment(undated.at)) };
  return (
    <InspectorPanel
      title={detail.title}
      visual={visualOf({ reference: { address }, addressKey: addressKeyOf(address) })}
      meta={`${state.kindName(address.type)} ${address.id}`}
      status={entry.kind === 'removal' ? { role: 'stopped', label: HISTORY.pane.statusRemoved } : ended === undefined ? { role: 'healthy', label: HISTORY.pane.statusCurrent } : { role: 'stopped', label: HISTORY.pane.statusEnded }}
      rows={rows}
      notice={notice}
      primary={
        at === undefined
          ? undefined
          : {
            label: entry.kind === 'removal' ? HISTORY.pane.showGraphBeforeRemoval : HISTORY.pane.showGraph,
            icon: 'network',
            onSelect: () => {
              model.showGraphAt(at);
            },
          }
      }
      onClose={() => {
        model.selectVersion(undefined);
      }}
    >
      <Comparison model={model} state={state} say={say} timeZone={timeZone} detail={detail} />
      <p className={styles.note}>{HISTORY.pane.relationships}</p>
      <Held state={state} detail={detail} type={address.type} />
    </InspectorPanel>
  );
}

export function VersionPane({ model, state, say, timeZone }: Props) {
  const { selected } = state.history;
  return (
    <aside className={styles.details} aria-label={LANDMARK.version}>
      {selected === undefined ? <EmptyState compact icon="history" title={HISTORY.pane.empty.title} hint={HISTORY.pane.empty.hint} /> : <Version model={model} state={state} say={say} timeZone={timeZone} detail={selected} />}
    </aside>
  );
}
