import { Button, Chip, EmptyState, ListRows, Notice, Pending, Status, Text, type ListRow, type StatusRole } from '@omniviewdev/kit';
import type { GraphActionRun } from '@omniviewdev/runtime/models';
import { useEffect, useSyncExternalStore, type ReactNode } from 'react';
import { useActionHost } from '../../plugins/host/actions/context';
import { runTitle, type RunTitle } from '../../plugins/host/actions/runTitle';
import { isHostActionID } from '../../plugins/host/actions/types';
import type { GraphModel } from '../core/model';
import type { Say } from '../core/present';
import type { ActionsView } from '../core/types';
import type { GraphRequest } from '../route';
import { HISTORY } from '../words';
import styles from './Page.module.css';

const words = HISTORY.actions;
const roles = { succeeded: 'healthy', failed: 'error', cancelled: 'stopped', denied: 'error', unknown: 'attention', skipped: 'stopped' } as const satisfies Record<GraphActionRun['outcome'], StatusRole>;

function actorMark(run: GraphActionRun): string {
  switch (run.actorKind) {
    case 'person': return words.person;
    case 'agent': return words.agent(run.sessionLabel);
    case 'automation': return words.automation(run.sessionLabel);
  }

  // A newer host can send a kind this renderer does not yet know.
  return words.unknownActor;
}

function nameOf(run: GraphActionRun, title: RunTitle | undefined): string {
  if (title === undefined) {
    return run.actionID;
  }

  return 'title' in title ? title.title : words.removed(run.actionID);
}

function rowOf(run: GraphActionRun, title: RunTitle | undefined, say: Say): ListRow {
  const uncertain = run.disposition === 'uncertain';
  const relation = run.role === '' ? undefined : run.role === 'target' ? words.target : uncertain ? words.uncertain : words.affected;
  return {
    id: run.runID,
    title: <Text selectable data-ov-prose="data">{nameOf(run, title)}</Text>,
    detail: (
      <span className={styles.actionFacts}>
        <span>{actorMark(run)}</span>
        <span>{words.finished(say.moment(run.finished))}</span>
        {relation === undefined ? null : <Chip size="small" tone={uncertain ? 'warning' : 'neutral'}>{relation}</Chip>}
        {run.incomplete ? <Chip size="small" tone="warning">{words.incomplete}</Chip> : null}
      </span>
    ),
    meta: <Status role={roles[run.outcome]}>{words.outcome[run.outcome]}</Status>,
  };
}

function ReadFailure({ retry, title }: { readonly retry: () => void; readonly title: string }) {
  return (
    <Notice tone="error" title={title} live="alert" actions={<Button size="row" onClick={retry}>{words.retry}</Button>} />
  );
}

const unsubscribed = (): (() => void) => () => undefined;
const unchanged = (): number => 0;

/**
 * What titles a run of the resource the History view is of. The catalog of its type is held, and so read at most once, while a run of the
 * resource's own shows; without the window's action store every run is its id.
 */
function useRunTitles({ plugin, connection, resource }: GraphRequest, actions: ActionsView): (run: GraphActionRun) => RunTitle | undefined {
  // The store answers from what it holds now, so nothing of an answer is kept from a render before.
  'use no memo';

  const store = useActionHost()?.store;
  useSyncExternalStore(store?.subscribe ?? unsubscribed, store?.snapshot ?? unchanged);
  const wanted = actions.kind === 'ready' && actions.runs.some((run) => run.role === 'target' && !isHostActionID(run.actionID));
  useEffect(() => {
    if (!wanted || resource === undefined) {
      return undefined;
    }

    return store?.retain({ pluginID: plugin, route: { connection }, reference: { address: resource } });
  }, [store, wanted, plugin, connection, resource]);
  return (run) => (store === undefined || resource === undefined ? undefined : runTitle(store, plugin, connection, resource.type, run));
}

/** Terminal action runs are separate from the versions and do not imply that an action changed one. */
export function ActionRuns({ model, actions, request, say }: { readonly model: GraphModel; readonly actions: ActionsView; readonly request: GraphRequest; readonly say: Say }) {
  // The rows are drawn again whenever the store says it holds another answer (see `useRunTitles`).
  'use no memo';

  const titleOf = useRunTitles(request, actions);
  const retry = (): void => {
    model.retry('actions');
  };

  let content: ReactNode;
  switch (actions.kind) {
    case 'idle':
      return null;
    case 'unavailable':
      content = <EmptyState compact icon="circle-dashed" title={words.unavailable} />;
      break;
    case 'loading':
      content = <Pending><Status role="progress">{words.reading}</Status></Pending>;
      break;
    case 'failed':
      content = <ReadFailure retry={retry} title={words.failed} />;
      break;
    case 'ready': {
      const canPage = actions.more === 'available' || actions.more === 'reading';
      const canRefresh = actions.browsing && (actions.refresh !== 'failed' || actions.more === 'failed');
      content = (
        <>
          {actions.runs.length === 0 ? <EmptyState compact icon="history" title={words.empty} /> : (
            <div className={styles.actionRows} role="region" data-ov-scroll-region="" aria-label={words.list} tabIndex={0}>
              <ListRows label={words.list} rows={actions.runs.map((run) => rowOf(run, titleOf(run), say))} />
            </div>
          )}
          {actions.more === 'failed'
            ? <ReadFailure retry={retry} title={words.moreFailed} />
            : actions.refresh === 'failed' ? <ReadFailure retry={retry} title={words.refreshFailed} /> : null}
          {canPage || canRefresh ? (
            <div className={styles.heading}>
              {canPage ? <Button size="row" busy={actions.more === 'reading'} onClick={model.loadMoreActionRuns}>{words.more}</Button> : null}
              {canRefresh ? <Button size="row" variant="ghost" busy={actions.refresh === 'reading'} onClick={model.refreshActionRuns}>{words.refresh}</Button> : null}
            </div>
          ) : null}
        </>
      );
      break;
    }
  }

  return (
    <section className={styles.historyActions} aria-label={words.title}>
      <Text as="h3" variant="title">{words.title}</Text>
      {content}
    </section>
  );
}
