import {
  HOST_OWNER,
  isExtensionIdSegment,
  PLACEMENTS,
  type Placement,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { useLayoutEffect, useMemo, useSyncExternalStore } from 'react';
import type { ArrangedItem } from '../../../page/columnLayout';
import type { ExtensionBinding, ExtensionPlacement } from '../extensions/extensionAuthority';
import { ownData, type DetailScope } from './detailScope';

/** `accept` screens the eligible bindings of a menu; `watch` says when what it reads outside the authority may have changed (`rescan` asks for the point to be scanned again) and answers the stop. */
type DetailRequest = {
  readonly point: string;
  readonly surface: Placement;
  readonly context: unknown;
  readonly accept?: (binding: ExtensionBinding) => boolean;
  readonly watch?: (rescan: () => void) => () => void;
};
export type DetailPoint = {
  readonly placement: ExtensionPlacement;
  readonly label: string;
  readonly bindings: readonly ExtensionBinding[];
};
type Slot = {
  readonly holder: Record<string, unknown>;
  readonly place: string | undefined;
  readonly stop: () => void;
  request: DetailRequest;
  point?: DetailPoint;
  revision: number;
};
const EMPTY: readonly DetailPoint[] = Object.freeze([]);
const NONE: readonly DetailRequest[] = Object.freeze([]);

export type NamedOutlet = {
  readonly point: string;
  readonly context: Readonly<Record<string, unknown>>;
};

/** The point an owner's outlet names, qualified by the owner, and the facts it gives it: the adapter must be exactly a local point ID and an object, and nothing it holds is called or read through an accessor. */
export function outletOf(owner: string, adapter: unknown): NamedOutlet | undefined {
  try {
    if (
      !adapter ||
      typeof adapter !== 'object' ||
      Array.isArray(adapter) ||
      Reflect.ownKeys(adapter).length !== 2
    ) {
      return undefined;
    }

    const local = ownData(adapter, 'point');
    if (!isExtensionIdSegment(local)) {
      return undefined;
    } // Never resolve a foreign qualified name or a plugin-provided path.

    const context = ownData(adapter, 'context');
    if (!context || typeof context !== 'object' || Array.isArray(context)) {
      return undefined;
    }

    return { point: `${owner}/${local}`, context: context as Readonly<Record<string, unknown>> };
  } catch {
    return undefined;
  }
}

function request(
  scope: DetailScope,
  surface: Placement,
  adapter: unknown,
): DetailRequest | undefined {
  const outlet = outletOf(scope.owner, adapter);
  return outlet && { surface, ...outlet };
}

/** An object's strip only: the page of a connection names no object for a tab to be about. */
export function detailTabPoint(
  scope: DetailScope | undefined,
  view: unknown,
): readonly DetailRequest[] {
  const tab =
    scope?.identity &&
    request(
      scope,
      scope.owner === HOST_OWNER ? 'resource-tab' : 'detail-tab',
      ownData(view, 'tabOutlet'),
    );
  return tab ? [tab] : NONE;
}

/** The point the owner's header menu names (`adapter` is the owner's `headerMenuOutlet`), checked as every outlet is. */
export function headerMenuPoint(scope: DetailScope, adapter: unknown): DetailRequest | undefined {
  return request(scope, scope.owner === HOST_OWNER ? 'resource-item' : 'context-menu', adapter);
}

/** What an owner's Overview names to be filled: the requests it makes of the host, and the first point it named twice (a repeated outlet is ignored). */
export type OverviewPoints = {
  readonly requests: readonly DetailRequest[];
  readonly duplicate: string | undefined;
};

/** Consult only the bounded owner list. Do not iterate or enumerate an author's projection. */
export function overviewPoints(scope: DetailScope, content: unknown): OverviewPoints {
  const requests: DetailRequest[] = [];
  let duplicate: string | undefined;
  const entries = ownData(content, 'outlets');
  try {
    if (Array.isArray(entries)) {
      const length = ownDataLength(entries);
      for (let i = 0; i < Math.min(length, PLACEMENTS['overview-section'].caps.surface); i++) {
        const item = request(scope, 'overview-section', ownData(entries, String(i)));
        if (!item) {
          continue;
        }

        if (requests.some((r) => r.point === item.point)) {
          duplicate ??= item.point;
        } else {
          requests.push(item);
        }
      }
    }
  } catch {
    /* A malformed section list cannot withdraw the ordinary Overview. */
  }

  return { requests, duplicate };
}

function ownDataLength(entries: readonly unknown[]): number {
  const length: unknown = Object.getOwnPropertyDescriptor(entries, 'length')?.value;
  return typeof length === 'number' && Number.isInteger(length) && length >= 0 ? length : 0;
}

/**
 * The person's order and hiding of a page's tabs, and their hiding of its panels, kept in the authority under the page's place while a slot of its tab strip or its panels stands: pushed once now and again when what is kept changes, by the one
 * subscription of the slot (an arrangement the authority already holds is nothing to it). No other surface names a place. A panel keeps its place among the panels until it can be moved.
 */
function arrangementOf(
  scope: DetailScope,
  surface: Placement,
): { readonly place: string; readonly stop: () => void } | undefined {
  const panels = surface === 'resource-panel' || surface === 'connection-panel';
  if ((surface !== 'detail-tab' && surface !== 'resource-tab' && !panels) || !scope.layout) {
    return undefined;
  }

  const { store, scope: kept } = scope.layout;
  const place = `details/${scope.subject}/${kept}/${panels ? 'panels' : 'tabs'}`;
  let pushed: readonly ArrangedItem[] | undefined;
  const push = () => {
    const snapshot = store.snapshot(kept);
    const items = panels ? snapshot.panels : snapshot.tabs;
    if (items === pushed) {
      return;
    }

    pushed = items;
    scope.authority.setArrangement(place, {
      order: panels ? [] : items.map((t) => t.id),
      hidden: new Set(items.filter((t) => t.hidden).map((t) => t.id)),
    });
  };

  push();
  return { place, stop: store.subscribe(push) };
}

/** One visible strip or Overview. Subscribe to its points only; keep leases keyed by point across owner renders and reordering. */
class DetailPoints {
  readonly #slots = new Map<string, Slot>();
  readonly #listeners = new Set<() => void>();
  #wanted: readonly DetailRequest[] = NONE;
  #order: readonly DetailRequest[] = NONE;
  #published = EMPTY;
  constructor(private readonly scope: DetailScope | undefined) {}

  readonly subscribe = (notify: () => void) => {
    this.#listeners.add(notify);
    return () => {
      this.#listeners.delete(notify);
    };
  };

  readonly snapshot = () => this.#published;

  update(next: readonly DetailRequest[]): void {
    this.#wanted = next;
    // A window that is hidden has left nothing: what is placed stands as it was placed, and is looked at again when the window is seen.
    if (document.hidden) {
      return;
    }

    this.#apply(next.length && this.scope?.current() ? next : NONE);
  }

  /** Synchronously retire on hide or connection loss. Pending native replies do not wait for React to unmount. */
  attach(): () => void {
    const scope = this.scope;
    let visible = scope?.current() ?? false;
    let unseen = false;
    const stop = scope?.watch(() => {
      if (document.hidden) {
        unseen = true;
        return;
      }

      const current = scope.current();
      if (visible === current && !unseen) {
        return;
      }

      visible = current;
      unseen = false;
      this.#apply(current ? this.#wanted : NONE);
      // What changed while nobody looked.
      for (const key of this.#slots.keys()) {
        this.#scan(key);
      }

      this.#publish();
    });
    return () => {
      stop?.();
      this.#wanted = NONE;
      this.#apply(NONE);
      this.#publish();
    };
  }

  #apply(next: readonly DetailRequest[]): void {
    const scope = this.scope;
    if (!scope || this.#order === next) {
      return;
    }

    this.#order = next;
    for (const [key, slot] of this.#slots) {
      if (
        !next.some(
          (request) =>
            request.point === slot.request.point && request.surface === slot.request.surface,
        )
      ) {
        this.#slots.delete(key);
        slot.stop();
        scope.authority.setPlacement(slot.holder, undefined);
      }
    }

    for (const wanted of next) {
      const key = `${wanted.surface}:${wanted.point}`;
      let slot = this.#slots.get(key);
      if (!slot) {
        const rescan = () => {
          this.#scan(key);
          this.#publish();
        };

        const arranged = arrangementOf(scope, wanted.surface);
        const stopPoint = scope.authority.subscribePoint(wanted.point, rescan);
        const stopWatch = wanted.watch?.(rescan);
        slot = {
          holder: {},
          place: arranged?.place,
          stop: () => {
            arranged?.stop();
            stopPoint();
            stopWatch?.();
          },
          request: wanted,
          revision: 0,
        };
        this.#slots.set(key, slot);
      }

      slot.request = wanted;
      this.#scan(key);
    }

    this.#publish();
  }

  #scan(key: string): void {
    const scope = this.scope;
    const slot = this.#slots.get(key);
    if (!slot || !scope || document.hidden) {
      return;
    }

    const rev = ++slot.revision;
    const { authority } = scope;
    const { surface, point, context } = slot.request;
    const info = authority.declaredPoint(point);
    const eligible =
      info?.sourceGeneration === scope.generation &&
      info.declaration.placement === surface &&
      authority.point(point).length &&
      scope.current();
    const placement = authority.setPlacement(
      slot.holder,
      eligible
        ? {
            owner: scope.owner,
            point,
            context,
            placement: surface,
            ready: true,
            visible: true,
            connection: scope.connection,
            subject: scope.subject,
            visit: scope.visit,
            scopeKey: scope.extensionScopeKey,
            ...(slot.place === undefined ? {} : { place: slot.place }),
          }
        : undefined,
    );
    const bindings = placement && authority.eligible(placement, slot.request.accept);
    if (this.#slots.get(key) !== slot || rev !== slot.revision) {
      return;
    } // A descriptor trap can reenter an observer.

    if (!placement || !info || !bindings?.length || !scope.current()) {
      delete slot.point;
      return;
    }

    const prior = slot.point;
    if (
      prior?.placement === placement &&
      prior.bindings.length === bindings.length &&
      bindings.every((b, i) => b === prior.bindings[i])
    ) {
      return;
    }

    slot.point = { placement, label: info.declaration.label, bindings };
  }

  #publish(): void {
    const rows: DetailPoint[] = [];
    for (const request of this.#order) {
      const point = this.#slots.get(`${request.surface}:${request.point}`)?.point;
      if (point) {
        rows.push(point);
      }
    }

    if (this.#published.length === rows.length && rows.every((p, i) => p === this.#published[i])) {
      return;
    }

    this.#published = rows.length ? rows : EMPTY;
    for (const notify of this.#listeners) {
      notify();
    }
  }
}
export function useDetailPoints(
  scope: DetailScope | undefined,
  requests: readonly DetailRequest[],
) {
  const points = useMemo(() => new DetailPoints(scope), [scope]);
  useLayoutEffect(() => points.attach(), [points]);
  useLayoutEffect(() => {
    points.update(requests);
  }, [points, requests]);
  const displayed = useSyncExternalStore(points.subscribe, points.snapshot);
  return { displayed, snapshot: points.snapshot };
}

export function bindingLabel(
  binding: ExtensionBinding,
  rows: readonly ExtensionBinding[],
  reserved?: ReadonlySet<string>,
): string {
  const label = binding.declaration.label;
  const used = (name: string) =>
    (reserved?.has(name) ?? false) ||
    rows.some((b) => b !== binding && b.declaration.label === name);
  if (!used(label)) {
    return label;
  }

  const qualifier = rows.some((b) => b !== binding && b.offer === binding.offer)
    ? `${binding.point} · ${binding.offer}`
    : binding.offer;
  let distinct = `${label} (${qualifier})`;
  while (used(distinct)) {
    distinct += ` (${qualifier})`;
  }

  return distinct;
}
