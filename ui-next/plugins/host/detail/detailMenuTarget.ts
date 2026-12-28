import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import { ownData, type DetailOrigin, type DetailScope } from './detailScope';

export type DetailSelect = (stillAllowed?: () => boolean) => boolean;
/** `hosted` is what the host's own points of the page are keyed by: the incarnation of the resource it shows. A tab of the host is matched by it, and a tab of the owner by the owner's own key. */
type Destination = {
  readonly scope: DetailScope;
  readonly hosted?: string | undefined;
  readonly resolve: (point: string, offer: string) => DetailSelect | undefined;
};
// One currently displayed detail strip per window. No retained intents, data or fallback navigation.
const strips = new WeakMap<ExtensionAuthority, Destination>();
const observers = new WeakMap<ExtensionAuthority, Set<() => void>>();

/** A terminal follows this only while its menu names detail destinations. An unrelated owner render is not a menu revision. */
export function subscribeDetailTarget(
  authority: ExtensionAuthority,
  notify: () => void,
): () => void {
  const listeners = observers.get(authority) ?? new Set<() => void>();
  observers.set(authority, listeners);
  let previous = strips.get(authority);
  let queued = false;
  const changed = () => {
    if (queued) {
      return;
    }

    queued = true;
    // React cleans up the previous lease before publishing the committed strip. Never notify a temporary vacancy.
    queueMicrotask(() => {
      queued = false;
      if (!listeners.has(changed)) {
        return;
      }

      const next = strips.get(authority);
      if (previous?.scope === next?.scope && previous?.resolve === next?.resolve) {
        return;
      }

      previous = next;
      notify();
    });
  };

  listeners.add(changed);
  return () => {
    listeners.delete(changed);
    if (!listeners.size && observers.get(authority) === listeners) {
      observers.delete(authority);
    }
  };
}

function changed(authority: ExtensionAuthority): void {
  observers.get(authority)?.forEach((notify) => {
    notify();
  });
}

export function attachDetailTarget(target: Destination): () => void {
  const { authority } = target.scope;
  strips.set(authority, target);
  changed(authority);
  return () => {
    if (strips.get(authority) !== target) {
      return;
    }

    strips.delete(authority);
    changed(authority);
  };
}

/** A terminal/menu supplies its verified origin, never the title of a tab or the foreground page's facts. */
export function detailMenuTarget(
  authority: ExtensionAuthority,
  origin: DetailOrigin,
  point: string,
  offer: string,
): DetailSelect | undefined {
  const target = strips.get(authority);
  if (!target) {
    return undefined;
  }

  const { scope } = target;
  // A scope of the host's own points says it is owned by the host: the page's plugin is what it is about.
  const plugin = 'subject' in origin ? origin.subject : origin.owner;
  const key = point.startsWith('host/') ? target.hosted : scope.extensionScopeKey;
  if (
    !scope.current() ||
    plugin !== scope.subject ||
    origin.connection !== scope.connection ||
    origin.extensionScopeKey !== key ||
    origin.route.page !== scope.route.page
  ) {
    return undefined;
  }

  const {
    identity,
    route: { params },
  } = scope;
  const incoming = origin.route.params;
  // A launch can retain additional private selectors. Never copy them into this page's route, or guess from its name alone.
  const matches = (key: string) => key === 'connection' || params[key] === ownData(incoming, key);
  if (!identity || !matches(identity.name) || identity.facets?.some((key) => !matches(key))) {
    return undefined;
  }

  // The capture validates the exact binding and placement again when the source menu dispatches.
  const select = target.resolve(point, offer);
  return (
    select &&
    ((stillAllowed) =>
      strips.get(authority)?.scope === scope && scope.current() && select(stillAllowed))
  );
}
