import { useCallback, useMemo, useState, useSyncExternalStore } from 'react';
import { isIconName } from '../Icon';
import { isLocalSource, type TileVisual } from '../KindTile/KindTile';
import { chosenVisual, useVisualSource, type VisualSource } from '../ResourceGlyph/ResourceGlyph';
import type { GraphSceneIcon } from './engine';
import type { GraphModel } from './model';
import { kindOf } from './scene';
import type { GraphKind } from './types';

/** What a source holds for each of the keys of a graph. */
type Held = ReadonlyMap<string, TileVisual | undefined>;

const lastHeld = new WeakMap<readonly string[], Held>();

/** What `source` holds for each of `keys`: the same map while no visual of them changed (a source answers the same object until a key's visual does), so that React can tell a change from none. */
function heldOf(source: VisualSource | undefined, keys: readonly string[]): Held {
  const before = lastHeld.get(keys);
  if (
    before !== undefined &&
    keys.every((key) => before.get(key) === chosenVisual(source?.get(key)))
  ) {
    return before;
  }

  const next: Held = new Map(keys.map((key) => [key, chosenVisual(source?.get(key))]));
  lastHeld.set(keys, next);
  return next;
}

/**
 * What each node draws inside its ring, for the nodes that name a `visual`: the glyph or picture the window's visual source holds for the node's own key, else for its type's, else the node's fallback glyph, else the glyph of its kind. The
 * keys are read through the window's `VisualSourceProvider` (the nearest one: without one a node draws its kind's glyph), and every key of the graph is followed by one subscription each, so a visual that changes in the source
 * draws the graph again, once, and no other part does. A picture that fails to load is drawn as its glyph from then on. Nodes that name no visual are not in the map: the scene gives them the glyph of their kind.
 */
export function useNodeIcons(
  model: Pick<GraphModel, 'nodes'>,
  kinds: Readonly<Record<string, GraphKind>>,
): {
  readonly icons: ReadonlyMap<string, GraphSceneIcon>;
  readonly onImageError: (src: string) => void;
} {
  const source = useVisualSource();
  const keys = useMemo(() => {
    const wanted = new Set<string>();
    for (const node of model.nodes) {
      if (node.visual?.visual !== undefined) {
        wanted.add(node.visual.visual);
      }

      if (node.visual?.type !== undefined) {
        wanted.add(node.visual.type);
      }
    }

    return [...wanted];
  }, [model]);
  const subscribe = useCallback(
    (notify: () => void) => {
      if (source === undefined) {
        return () => undefined;
      }

      const stops = keys.map((key) => source.subscribe(key, notify));
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    [source, keys],
  );
  // What the source holds for the keys of the graph. React compares it after each draw and once more when the listeners are set, so a visual the source gained in between (a window's defaults arrive a moment after its first draw, and
  // nobody was listening yet) is read, and not only one that changes after the listening began. The icons are made from it, and from nothing else of the source.
  const visuals = useSyncExternalStore(
    subscribe,
    () => heldOf(source, keys),
    () => heldOf(source, keys),
  );
  const [failed, setFailed] = useState<ReadonlySet<string>>(() => new Set());
  const onImageError = useCallback((src: string) => {
    setFailed((before) => (before.has(src) ? before : new Set(before).add(src)));
  }, []);
  const icons = useMemo(() => {
    const resolved = new Map<string, GraphSceneIcon>();
    for (const node of model.nodes) {
      const ref = node.visual;
      if (ref === undefined) {
        continue;
      }

      const visual =
        (ref.visual === undefined ? undefined : visuals.get(ref.visual)) ??
        (ref.type === undefined ? undefined : visuals.get(ref.type));
      const glyph =
        typeof visual?.icon === 'string' && isIconName(visual.icon)
          ? visual.icon
          : typeof ref.fallback === 'string' && isIconName(ref.fallback)
            ? ref.fallback
            : kindOf(kinds, node.kind).glyph;
      const src = isLocalSource(visual?.src) && !failed.has(visual.src) ? visual.src : undefined;
      resolved.set(node.id, {
        glyph,
        src,
        mode: src === undefined ? undefined : (visual?.mode ?? 'image'),
        tone: visual?.tone,
      });
    }

    return resolved;
  }, [model, kinds, visuals, failed]);
  return { icons, onImageError };
}
