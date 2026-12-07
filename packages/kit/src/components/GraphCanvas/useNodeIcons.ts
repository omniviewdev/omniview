import { useCallback, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { isIconName } from '../Icon';
import { isLocalSource } from '../KindTile/KindTile';
import { useVisualSource } from '../ResourceGlyph/ResourceGlyph';
import type { GraphSceneIcon } from './engine';
import type { GraphModel } from './model';
import { kindOf } from './scene';
import type { GraphKind } from './types';

/**
 * What each node draws inside its ring, for the nodes that name a `visual`: the glyph or picture the window's visual source holds for the node's own key, else for its type's, else the node's fallback glyph, else the glyph of its kind. The
 * keys are read through the window's `VisualSourceProvider` (the nearest one: without one a node draws its kind's glyph), and every key of the graph is followed by one subscription each, so a visual that changes in the source
 * draws the graph again, once, and no other part does. A picture that fails to load is drawn as its glyph from then on. Nodes that name no visual are not in the map: the scene gives them the glyph of their kind.
 */
export function useNodeIcons(model: GraphModel, kinds: Readonly<Record<string, GraphKind>>): { readonly icons: ReadonlyMap<string, GraphSceneIcon>; readonly onImageError: (src: string) => void } {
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
  // The source tells a key's listener after it changed; this counts the changes, so that the icons are made again exactly when one did.
  const changes = useRef(0);
  const subscribe = useCallback(
    (notify: () => void) => {
      if (source === undefined) {
        return () => undefined;
      }

      const stops = keys.map((key) =>
        source.subscribe(key, () => {
          changes.current += 1;
          notify();
        }),
      );
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    [source, keys],
  );
  const seen = useSyncExternalStore(
    subscribe,
    () => changes.current,
    () => changes.current,
  );
  const [failed, setFailed] = useState<ReadonlySet<string>>(() => new Set());
  const onImageError = useCallback((src: string) => {
    setFailed((before) => (before.has(src) ? before : new Set(before).add(src)));
  }, []);
  // The revision of the source is stamped on the result, so that the icons are a function of it and are made again exactly when a visual changed.
  const { icons } = useMemo(() => {
    const resolved = new Map<string, GraphSceneIcon>();
    for (const node of model.nodes) {
      const ref = node.visual;
      if (ref === undefined) {
        continue;
      }

      const visual = (ref.visual === undefined ? undefined : source?.get(ref.visual)) ?? (ref.type === undefined ? undefined : source?.get(ref.type));
      const glyph = typeof visual?.icon === 'string' && isIconName(visual.icon) ? visual.icon : typeof ref.fallback === 'string' && isIconName(ref.fallback) ? ref.fallback : kindOf(kinds, node.kind).glyph;
      const src = isLocalSource(visual?.src) && !failed.has(visual.src) ? visual.src : undefined;
      resolved.set(node.id, { glyph, src, mode: src === undefined ? undefined : (visual?.mode ?? 'image'), tone: visual?.tone });
    }

    return { revision: seen, icons: resolved };
  }, [model, kinds, source, seen, failed]);
  return { icons, onImageError };
}
