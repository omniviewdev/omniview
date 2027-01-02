import type { ActivityFeed, ActivityRecordLike } from '../../../shell/panel/activity';
import type { RelationshipsSource } from './port';

// The window's activity records are where the end of an action is known, whoever offered it: a menu of the host, the page's own button, a form of the page or a batch. A page's plugin is told what came of its own `runAction` and tells nobody.

export type ChangeRecords = Pick<ActivityFeed, 'getSnapshot' | 'subscribe'>;

/**
 * Has a connection list again what a person changed in it, once for each action that succeeded, or of which nobody knows the end, for it may have changed something: of a batch and not of its members, also of one that failed in part, and of nothing that had ended, or that began before this was asked and is not known to have gone on since. One window asks once, whatever
 * page is open, so that a page that is opened later has it. The types are the written ones; all of a connection's where a record does not say what it wrote.
 */
export function relistAfterChanges(
  records: ChangeRecords,
  refreshLinks: RelationshipsSource['refreshLinks'],
): () => void {
  const since = Date.now();
  const goingOf = (): ReadonlySet<string> =>
    new Set(
      records
        .getSnapshot()
        .filter(({ task }) => task !== undefined && !ENDED.has(task.state))
        .map(({ id }) => id),
    );
  const told = new Set<string>();
  let going = goingOf();
  return records.subscribe(() => {
    const written = new Map<string, { pluginID: string; connection: string; types: string[] }>();
    const whole = new Set<string>();
    const now = records.getSnapshot();
    // The types that the members of a batch wrote, by the batch, which says none itself.
    const changedBatches = new Map<string, Array<string | undefined>>();
    for (const member of now) {
      if (
        member.batchChild === true &&
        member.parentId !== undefined &&
        mayHaveChanged(member.task)
      ) {
        const types = changedBatches.get(member.parentId) ?? [];
        changedBatches.set(member.parentId, types);
        types.push(typeOf(member));
      }
    }

    // A batch can end while a member still runs: the end of that one is told on its own.
    const toldBefore = new Set(told);
    for (const record of now) {
      const { id, task, action, actor, batchSize, batchChild, createdAt } = record;
      const { pluginID, connectionID } = record.lender ?? record.source;
      if (
        task !== undefined &&
        ENDED.has(task.state) &&
        (mayHaveChanged(task) || changedBatches.has(id)) &&
        !told.has(id) &&
        (going.has(id) || Date.parse(createdAt) >= since) &&
        (action === undefined
          ? batchSize !== undefined
          : action.effect === 'write' || action.effect === 'destructive') &&
        actor?.kind === 'you' &&
        (batchChild !== true ||
          (record.parentId !== undefined && toldBefore.has(record.parentId) && going.has(id))) &&
        pluginID !== undefined &&
        connectionID !== undefined
      ) {
        told.add(id);
        const key = JSON.stringify([pluginID, connectionID]);
        const held = written.get(key) ?? { pluginID, connection: connectionID, types: [] };
        written.set(key, held);
        for (const type of changedBatches.get(id) ?? [typeOf(record)]) {
          if (type === undefined) {
            whole.add(key);
          } else if (!held.types.includes(type)) {
            held.types.push(type);
          }
        }
      }
    }

    going = goingOf();
    for (const [key, { pluginID, connection, types }] of written) {
      // A connection that cannot be asked is listed when it connects.
      Promise.resolve(
        refreshLinks({
          pluginID,
          route: { connection },
          ...(whole.has(key) ? {} : { types }),
          written: true,
        }),
      ).catch(() => undefined);
    }
  });
}

const typeOf = (record: ActivityRecordLike): string | undefined =>
  record.source.resource?.reference.address.type ?? record.typeTarget?.type;

const mayHaveChanged = (task: ActivityRecordLike['task']): boolean =>
  task?.state === 'succeeded' || task?.state === 'unknown';

const ENDED: ReadonlySet<string> = new Set([
  'succeeded',
  'failed',
  'cancelled',
  'unknown',
  'denied',
]);
