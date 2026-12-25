import type { LinkedResource } from '@omniviewdev/kit';
import { addressKey } from '@omniviewdev/runtime/ui/v2';
import type { ActivityFeed, ActivityRecordLike } from '../../shell/panel/activity';
import type { Operation } from '../../shell/panel/operations/types';
import type { Route, TabRoute } from '../../shell/core/tabs';
import type { ActionDialog } from './actions/run';
import { routeKeyOf } from './prefetch';

export type OnScreen = {
  /** The page on screen. */
  readonly route: () => TabRoute | undefined;
  /** The page of an object, where a plugin has one. */
  readonly resourceRoute: (resource: LinkedResource) => Route | undefined;
  /** The dialog of an action that is open. */
  readonly dialog: () => ActionDialog | null;
  readonly records: ActivityFeed['getSnapshot'];
};

/** Whether the open dialog says how this run failed. A dialog knows its action and not its record. */
function isFailureOf(dialog: ActionDialog | null, record: ActivityRecordLike | undefined): boolean {
  if (dialog?.kind !== 'failure' || record === undefined || dialog.about.items.length !== 1) {
    return false;
  }

  const { action, target } = dialog.about.items[0].ref;
  const { pluginID, connectionID, resource } = record.source;
  return record.action?.id === action && pluginID === target.pluginID && connectionID === target.route.connection &&
    (target.reference === undefined ? resource === undefined : resource !== undefined && addressKey(resource.reference.address) === addressKey(target.reference.address));
}

/** Whether what is on screen in this window tells of a run already, beside its own page and its row: the page of what it runs on, or the dialog of its failure. */
export function runOnScreen({ route, resourceRoute, dialog, records }: OnScreen, row: Operation): boolean {
  if (document.visibilityState === 'hidden') {
    return false;
  }

  const id = row.attempt?.id ?? row.id;
  if (isFailureOf(dialog(), records().find((record) => record.id === id))) {
    return true;
  }

  const on = route();
  const of = row.subject?.kind === 'resource' ? resourceRoute({ plugin: row.subject.plugin, connection: row.subject.connection, reference: { address: row.subject.address } }) : undefined;
  return on !== undefined && on.kind !== 'extension-view' && of !== undefined && routeKeyOf(on) === routeKeyOf(of);
}
