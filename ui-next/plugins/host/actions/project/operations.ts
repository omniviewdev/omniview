import type { TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { actionDescriptorDigestOf } from '../../../../../packages/omniviewdev-runtime/src/action/host';
import { retryableActivity, type ActivityRecordLike } from '../../../../shell/panel/activity';
import type { OperationRetry } from '../../../../shell/panel/operations';
import { sameReference } from '../availability';
import type { ActionHost } from '../host';
import { followActive } from '../run';
import type { ActionItemV1 } from '../types';

const EMPTY: readonly ActionItemV1[] = Object.freeze([]);

export function sameTypeTarget(a: TypeActionTarget, b: TypeActionTarget): boolean {
  if (a.provider !== b.provider || a.authority !== b.authority || a.type !== b.type) {
    return false;
  }

  const left = a.scope ?? [];
  const right = b.scope ?? [];
  return (
    left.length === right.length &&
    left.every((entry) => {
      const other = right.find(({ dimension }) => dimension === entry.dimension);
      if (entry.match === 'any') {
        return other?.match === 'any';
      }

      return (
        other?.match === 'oneOf' &&
        entry.values.every((value) => other.values.includes(value)) &&
        other.values.every((value) => entry.values.includes(value))
      );
    })
  );
}

/** A replay target is only an identity to match against current catalog and page evidence. */
export function projectOperationRetry(
  items: readonly ActionItemV1[],
  record: ActivityRecordLike,
): ActionItemV1 | undefined {
  const { action, source, typeTarget } = record;
  if (
    !action?.digest ||
    !retryableActivity(record) ||
    (action.effect !== 'write' && action.effect !== 'destructive')
  ) {
    return undefined;
  }

  const reference = source.resource?.reference;
  const connection =
    action.scope === 'instance' ? source.resource?.route.connection : (source.connectionID ?? '');
  return items.find(({ descriptor, disabledReason, ref }) => {
    const { target } = ref;
    if (
      disabledReason !== undefined ||
      ref.action !== action.id ||
      actionDescriptorDigestOf(descriptor) !== action.digest ||
      descriptor.label !== action.label ||
      descriptor.scope !== action.scope ||
      descriptor.effect !== action.effect ||
      descriptor.streaming !== (action.streaming ?? false) ||
      target.pluginID !== source.pluginID ||
      target.route.connection !== connection
    ) {
      return false;
    }

    switch (action.scope) {
      case 'instance':
        return (
          reference !== undefined &&
          target.reference !== undefined &&
          sameReference(reference, target.reference)
        );
      case 'type':
        return (
          typeTarget !== undefined &&
          target.typeTarget !== undefined &&
          sameTypeTarget(typeTarget, target.typeTarget)
        );
      case 'connection':
      case 'plugin':
        return target.reference === undefined && target.typeTarget === undefined;
    }
  });
}

type RetryHost = Pick<
  ActionHost,
  'active' | 'current' | 'gone' | 'pin' | 'snapshot' | 'subscribe'
> & { readonly runner: Pick<ActionHost['runner'], 'runAction'> };

/** Use the window's one action catalog, never a descriptor or arguments from activity history. */
export function createOperationRetry(host: RetryHost): OperationRetry {
  let revision: number | undefined;
  let items = EMPTY;
  return {
    subscribe: (listener) => host.subscribe(listener),
    available(record) {
      const observed = host.snapshot();
      if (observed !== revision) {
        items = host.active();
        revision = observed;
      }

      return projectOperationRetry(items, record) !== undefined;
    },
    async run(record, retryCurrent, watchActivity) {
      if (!retryCurrent()) {
        return false;
      }

      const item = projectOperationRetry(host.active(), record);
      if (item === undefined || !host.current(item)) {
        return false;
      }

      await host.runner.runAction(item, {
        retryOf: record.id,
        retryCurrent,
        current: host.pin(),
        follow: followActive(host, item),
        watch(listener) {
          const stopHost = host.subscribe(listener);
          const stopActivity = watchActivity(listener);
          return () => {
            stopActivity();
            stopHost();
          };
        },
      });
      return true;
    },
  };
}
