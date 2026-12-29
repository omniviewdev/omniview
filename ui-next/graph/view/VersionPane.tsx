import { DiffView, EmptyState, InspectorPanel, type InspectorPanelRow } from '@omniviewdev/kit';
import {
  instantOfVersionRow,
  notedGroups,
  visualOf,
  type VersionDetail,
} from '@omniviewdev/runtime/api';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { typeDetailsOf, whenText, type Say } from '../core/present';
import { GRAPH_KIT } from '../kit';
import { subjectKey } from '../route';
import { dimensionLabel, endReasonWord, HISTORY, INSPECTOR, LANDMARK } from '../words';
import type { DetailsPaneProps } from './GraphPage';
import styles from './Page.module.css';
import { RecordedFacts } from './RecordedFacts';
import { Screen } from './States';

// The pane of the History view that says one version: when it began and ended, what changed from the version before it (a comparison of two versions, never of the graph), and what was recorded in it. A version found after a gap is not dated: its time is a
// range, drawn with a `~`. What a version does not hold (the relationships of the resource) is in the Legend, and the way to see them is the button. Where there is no comparison to draw (the first version, a sensitive kind, a version whose
// predecessor was not read) the pane draws a glyph and two words, and the sentence is its accessible description. Reading is the model's; this draws what it holds.

type Props = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  readonly timeZone: string | undefined;
};

function Comparison({
  model,
  state,
  say,
  timeZone,
  detail,
}: Props & { readonly detail: VersionDetail }) {
  const { compare, entry } = detail;
  switch (compare.kind) {
    case 'first':
      return (
        <Screen compact description={HISTORY.pane.marks.first.description}>
          <EmptyState compact icon="history" title={HISTORY.pane.marks.first.label} />
        </Screen>
      );
    case 'sensitive':
      return (
        <Screen compact description={HISTORY.pane.marks.sensitive.description}>
          <EmptyState compact icon="shield" title={HISTORY.pane.marks.sensitive.label} />
        </Screen>
      );
    case 'unread': {
      const { versions } = state.history;
      const more = versions.kind === 'ready' && versions.more.kind === 'available';
      return (
        <Screen compact description={HISTORY.pane.marks.unread.description}>
          <EmptyState
            compact
            icon="circle-dashed"
            title={HISTORY.pane.marks.unread.label}
            action={
              more
                ? {
                    label: HISTORY.pane.loadOlder,
                    onSelect: () => {
                      model.loadMoreVersions();
                    },
                  }
                : undefined
            }
          />
        </Screen>
      );
    }

    case 'diff': {
      const after =
        entry.kind === 'version' && entry.version.fromGap !== '' ? entry.version : undefined;
      const groups =
        after === undefined
          ? compare.groups
          : notedGroups(
              compare.groups,
              HISTORY.pane.undatedBegan(say.moment(after.fromGap), say.moment(after.from)),
            );
      const resource = state.request.resource;
      return (
        <div className={styles.diff}>
          <DiffView
            state="ready"
            aria-label={HISTORY.compare(
              resource === undefined ? '' : `${state.kindName(resource.type)} ${resource.id}`,
            )}
            before={compare.before}
            after={compare.after}
            groups={groups}
            zone={state.ui.zone}
            timeZone={timeZone}
          />
        </div>
      );
    }
  }
}

/** What was recorded in the version. A kind that records only identity and relationships has nothing to list, and a removal holds nothing. */
function Held({
  state,
  detail,
  type,
}: {
  readonly state: GraphSnapshot;
  readonly detail: VersionDetail;
  readonly type: string;
}) {
  if (detail.compare.kind === 'sensitive' || detail.recorded === undefined) {
    return null;
  }

  return <RecordedFacts recorded={detail.recorded} kindDetails={typeDetailsOf(state, type)} />;
}

function Version({
  model,
  state,
  say,
  timeZone,
  detail,
}: Props & { readonly detail: VersionDetail }) {
  const address = state.request.resource;
  if (address === undefined) {
    return null;
  }

  const { entry } = detail;
  const last = entry.kind === 'removal' ? entry.last : entry.version;
  const began = { at: last.from, after: last.fromGap };
  const ended = last.to === '' ? undefined : { at: last.to, after: last.toGap };
  // The current version has no end to say: its status is the header's.
  const rows: InspectorPanelRow[] = [
    { label: INSPECTOR.kind, value: state.kindName(address.type) },
    ...address.scope.map((scope) => ({
      label: dimensionLabel(scope.dimension),
      value: scope.value,
    })),
    ...(entry.kind === 'removal'
      ? [
          {
            label: HISTORY.pane.removedAt,
            value: ended === undefined ? '' : whenText(ended, say, 'row'),
          },
        ]
      : [
          { label: HISTORY.pane.began, value: whenText(began, say, 'row') },
          ...(ended === undefined
            ? []
            : [
                { label: HISTORY.pane.ended, value: whenText(ended, say, 'row') },
                { label: HISTORY.pane.endedBecause, value: endReasonWord(last.endReason) },
              ]),
        ]),
  ];
  const at = instantOfVersionRow(entry, GRAPH_KIT);
  return (
    <InspectorPanel
      title={detail.title}
      visual={visualOf({ reference: { address }, addressKey: subjectKey(state.request) })}
      meta={`${state.kindName(address.type)} ${address.id}`}
      status={
        entry.kind === 'removal'
          ? { role: 'stopped', label: HISTORY.pane.statusRemoved }
          : ended === undefined
            ? { role: 'healthy', label: HISTORY.pane.statusCurrent }
            : { role: 'stopped', label: HISTORY.pane.statusEnded }
      }
      rows={rows}
      primary={
        at === undefined
          ? undefined
          : {
              label: HISTORY.pane.showGraph,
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
      <Held state={state} detail={detail} type={address.type} />
    </InspectorPanel>
  );
}

export function VersionPane({
  model,
  state,
  say,
  timeZone,
  pane,
}: Props & { readonly pane: DetailsPaneProps }) {
  const { selected } = state.history;
  return (
    <aside
      {...pane}
      className={styles.details}
      data-ov-area="content"
      aria-label={LANDMARK.version}
    >
      {selected === undefined ? (
        <EmptyState compact icon="history" title={HISTORY.pane.empty} />
      ) : (
        <Version model={model} state={state} say={say} timeZone={timeZone} detail={selected} />
      )}
    </aside>
  );
}
