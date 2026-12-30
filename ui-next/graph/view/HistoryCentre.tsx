import { Chip, EmptyState, HistoryList, WorkspaceToolbar } from '@omniviewdev/kit';
import type { GraphModel, GraphSnapshot } from '../core/model';
import {
  historyBannersOf,
  historyMarksOf,
  problemLine,
  type HistoryBannerAction,
  type Say,
} from '../core/present';
import { HISTORY, LANDMARK } from '../words';
import { ActionRuns } from './ActionRuns';
import { Banners } from './Banners';
import { PageMenu } from './Legend';
import { Marks } from './Marks';
import styles from './Page.module.css';

// The History view: the versions of the resource the page is centred on, newest first, with what was not observed kept in line among them as gaps, and a removal and a recreation drawn as what they are. Choosing a version is the model's, and the
// pane beside the list says it (`VersionPane`). Every state is a glyph and a title: a list that is being read, that failed, that has none, and one that holds only the newest of more. A gap is a gap, never a quiet time. No sentence stands on the view, and a tip is a name:
// what a mark means beyond its name is in the Legend, behind the overflow menu.

type Props = {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly timeZone: string | undefined;
};

function VersionList({ model, state, timeZone }: Props) {
  const { request, history } = state;
  const resource = request.resource;
  if (resource === undefined) {
    return <EmptyState icon={HISTORY.chooseResource.icon} title={HISTORY.chooseResource.title} />;
  }

  const frame = {
    'aria-label': HISTORY.list(`${state.kindName(resource.type)} ${resource.id}`),
    zone: state.ui.zone,
    timeZone,
  } as const;
  const { versions, list } = history;
  switch (versions.kind) {
    case 'idle':
    case 'loading':
      return <HistoryList {...frame} state="loading" />;
    case 'failed':
      return (
        <HistoryList
          {...frame}
          state="failed"
          message={problemLine(versions.problem)}
          onRetry={() => {
            model.retry('history');
          }}
        />
      );
    case 'absent':
      return <HistoryList {...frame} state="empty" why="not-observed" title={HISTORY.noVersions} />;
    case 'ready':
      if (list === undefined || versions.versions.length === 0) {
        return (
          <HistoryList {...frame} state="empty" why="not-observed" title={HISTORY.noVersions} />
        );
      }

      return (
        <HistoryList
          {...frame}
          state="ready"
          rows={list.rows}
          selectedId={history.selectedId}
          onSelect={(id) => {
            model.selectVersion(id);
          }}
          onGapActivate={(span) => {
            model.showGraphAt(span.from);
          }}
          truncated={
            versions.more.kind === 'end'
              ? undefined
              : {
                  atLeast: versions.versions.length + 1,
                  loadingMore: versions.more.kind === 'reading',
                  onLoadMore: () => {
                    model.loadMoreVersions();
                  },
                }
          }
        />
      );
  }
}

/** The History centre: the resource, its versions, and the action runs for the selected incarnation. */
export function HistoryPanel({ model, state, say, timeZone }: Props & { readonly say: Say }) {
  const banners = historyBannersOf(state);
  const resource = state.request.resource;
  const run = (action: HistoryBannerAction): void => {
    switch (action) {
      case 'retry-history':
        model.retry('history');
        break;
      case 'retry-gaps':
        model.retry('gaps');
        break;
    }
  };

  return (
    <>
      <div className={styles.toolbar}>
        <WorkspaceToolbar label={LANDMARK.toolbar} end={<PageMenu />}>
          {resource === undefined ? null : (
            <Chip
              tone="neutral"
              icon="history"
            >{`${state.kindName(resource.type)} ${resource.id}`}</Chip>
          )}
          <Marks marks={historyMarksOf(state)} />
        </WorkspaceToolbar>
      </div>
      <Banners banners={banners} run={run} />
      <div className={styles.versions}>
        <VersionList model={model} state={state} timeZone={timeZone} />
      </div>
      <ActionRuns model={model} actions={state.history.actions} request={state.request} say={say} />
    </>
  );
}
