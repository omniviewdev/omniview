import {
  createContext,
  useCallback,
  useContext,
  useLayoutEffect,
  useMemo,
  type RefCallback,
} from 'react';
import type { GraphScene, GraphSceneNode } from './engine';
import { MAX_MOVING } from './motion';
import type { CanvasNode } from './types';
import { compareText } from '../../shared/values';

const WINDOW_MS = 30_000;
const TURN_MS = 1_200; // Same cadence as Icon's progress glyph, but never an infinite animation.
const turn = [{ transform: 'rotate(0deg)' }, { transform: 'rotate(360deg)' }];

type Observation = Pick<
  CanvasNode,
  'id' | 'state' | 'stateLabel' | 'activity' | 'status' | 'label' | 'sublabel' | 'reason' | 'mark'
> &
  Pick<GraphSceneNode, 'rollup' | 'fullLabel' | 'fullSublabel'>;
type Clock = {
  seen: number;
  readonly until: number;
  readonly name: string;
  readonly detail: string | undefined;
  readonly state: Observation['state'];
  readonly stateLabel: string | undefined;
  readonly activity: Observation['activity'];
  readonly mark: Observation['mark'];
  readonly role: NonNullable<Observation['status']>['role'];
  readonly word: string | undefined;
  readonly affected: number | undefined;
  readonly moving: number | undefined;
  readonly total: number | undefined;
};

type Target = {
  readonly id: string;
  readonly glyph: Element;
  watching: boolean;
  visible: boolean;
  until: number;
  animation: Animation | undefined;
};

export type ProgressMotion = {
  readonly attach: (id: string, glyph: Element) => (() => void) | undefined;
  readonly setPlaying: (playing: boolean) => void;
};

export const ProgressMotionContext = createContext<ProgressMotion | undefined>(undefined);

/** The status holder also contains a word or a dot's backing disc. Only the glyph turns: the holder's first or last child, or the holder itself when it is the arc or the badge that turns. */
export function useProgressTarget(
  id: string | undefined,
  position: 'first' | 'last' | 'self' = 'first',
): RefCallback<Element> | undefined {
  const motion = useContext(ProgressMotionContext);
  const ref = useCallback(
    (holder: Element | null) => {
      if (holder === null || id === undefined) {
        return undefined;
      }

      return motion?.attach(
        id,
        position === 'self'
          ? holder
          : position === 'first'
            ? holder.firstElementChild!
            : holder.lastElementChild!,
      );
    },
    [id, motion, position],
  );
  return id === undefined || motion === undefined ? undefined : ref;
}

function stop(target: Target) {
  target.animation?.cancel();
  target.animation = undefined;
}

/** Per canvas. Clocks survive zoom, clipping and reduced motion; mounted targets never outlive their refs. */
function progressController() {
  const clocks = new Map<string, Clock>();
  const targets = new Map<Element, Target>();
  let order: Target[] | undefined;
  let generation = 0;
  let observer: IntersectionObserver | undefined;
  let watching = 0;
  let alarm: number | undefined;
  let wakeAt = Infinity;
  let playing = false;

  function remember(node: Observation, now: number) {
    const role = node.rollup?.role ?? node.status?.role;
    const active =
      node.state === 'present' && (role === 'progress' || node.activity === 'progress');
    if (!active && !(node.state === 'group' && node.rollup?.role === 'progress')) {
      return;
    }

    // Compare the observation, not a rebuilt scene object, shortened name, layout or selection.
    const name = node.fullLabel ?? node.label;
    const detail = node.reason ?? node.fullSublabel ?? node.sublabel;
    const word = node.status?.label;
    const affected = node.rollup?.affected;
    const moving = node.rollup?.moving;
    const total = node.rollup?.total;
    const last = clocks.get(node.id);
    if (
      last?.name === name &&
      last.detail === detail &&
      last.state === node.state &&
      last.stateLabel === node.stateLabel &&
      last.activity === node.activity &&
      last.mark === node.mark &&
      last.role === role &&
      last.word === word &&
      last.affected === affected &&
      last.moving === moving &&
      last.total === total
    ) {
      last.seen = generation;
      return;
    }

    clocks.set(node.id, {
      seen: generation,
      until: now + WINDOW_MS,
      name,
      detail,
      state: node.state,
      stateLabel: node.stateLabel,
      activity: node.activity,
      mark: node.mark,
      role,
      word,
      affected,
      moving,
      total,
    });
  }

  function schedule(until: number) {
    if (wakeAt === until) {
      return;
    }

    window.clearTimeout(alarm);
    wakeAt = until;
    alarm =
      until === Infinity
        ? undefined
        : window.setTimeout(() => {
            wakeAt = Infinity;
            alarm = undefined;
            reconcile();
          }, until - Date.now());
  }

  function watch(target: Target) {
    if (target.watching) {
      return;
    }

    if (observer === undefined) {
      // The implicit root clips through every ancestor, including the graph viewport and page.
      const viewport = new IntersectionObserver(
        (entries) => {
          if (observer !== viewport) {
            return;
          }

          for (const entry of entries) {
            const current = targets.get(entry.target);
            if (current?.watching) {
              current.visible = entry.isIntersecting && entry.intersectionRatio > 0;
            }
          }

          reconcile();
        },
        { threshold: Number.EPSILON },
      );
      observer = viewport;
    }

    target.watching = true;
    watching += 1;
    observer.observe(target.glyph);
  }

  function release(target: Target) {
    stop(target);
    if (!target.watching) {
      return;
    }

    target.watching = false;
    target.visible = false;
    observer!.unobserve(target.glyph);
    watching -= 1;
    if (watching === 0) {
      observer!.disconnect();
      observer = undefined;
      schedule(Infinity);
    }
  }

  function reconcile() {
    const now = Date.now();
    let next = Infinity;
    let remaining = playing ? 0 : MAX_MOVING;
    // Only a contested budget needs a tie-break. Never choose by observer delivery order.
    if (targets.size > MAX_MOVING && order === undefined) {
      order = [...targets.values()].sort((a, b) => compareText(a.id, b.id));
    }

    for (const target of order ?? targets.values()) {
      const until = clocks.get(target.id)?.until;
      if (until === undefined || until <= now) {
        release(target);
        continue;
      }

      watch(target);
      next = Math.min(next, until);
      if (!target.visible || remaining === 0) {
        stop(target);
        continue;
      }

      remaining -= 1;
      if (target.animation === undefined || target.until !== until) {
        stop(target);
        target.until = until;
        // Even if the main thread is busy when the one alarm fires, the compositor stops on time.
        // A glyph that a scene places by its own `transform` is turned by a group inside it, never by that element: an animated `transform` replaces the attribute.
        target.animation = target.glyph.animate(turn, {
          duration: TURN_MS,
          iterations: (until - now) / TURN_MS,
          easing: 'linear',
        });
      }
    }

    schedule(next);
  }

  const motion: ProgressMotion = {
    attach(id, glyph) {
      if (typeof glyph.animate !== 'function') {
        return undefined;
      }

      const target: Target = {
        id,
        glyph,
        visible: false,
        watching: false,
        until: 0,
        animation: undefined,
      };
      targets.set(glyph, target);
      order = undefined;
      const until = clocks.get(id)?.until;
      if (until !== undefined && until > Date.now()) {
        watch(target);
        schedule(Math.min(wakeAt, until));
      }

      return () => {
        release(target);
        targets.delete(glyph);
        order = undefined;
      };
    },
    setPlaying(value) {
      if (playing !== value) {
        playing = value;
        reconcile();
      }
    },
  };

  function project(scene: GraphScene) {
    generation += 1;
    const now = Date.now();
    for (const node of scene.nodes) {
      remember(node, now);
      // A fold or a zoom can replace the glyph without changing the observation.
      if (node.members !== undefined) {
        for (const member of node.members) {
          remember(member, now);
        }
      }

      if (node.docked !== undefined) {
        for (const leaf of node.docked) {
          remember(leaf, now);
        }
      }
    }

    for (const [id, clock] of clocks) {
      if (clock.seen !== generation) {
        clocks.delete(id);
      }
    }

    reconcile();
  }

  function clear() {
    for (const target of targets.values()) {
      release(target);
    }

    targets.clear();
    order = undefined;
    clocks.clear();
    playing = false;
  }

  return { motion, project, clear };
}

/** Only live flow opts in. The app and OS gates suspend targets without renewing any deadline. */
export function useProgressMotion(
  scene: GraphScene | undefined,
  allowed: boolean,
  animate: boolean,
): ProgressMotion | undefined {
  const enabled = animate && scene !== undefined;
  const controller = useMemo(
    () =>
      enabled && typeof IntersectionObserver === 'function' ? progressController() : undefined,
    [enabled],
  );
  useLayoutEffect(
    () => () => {
      controller?.clear();
    },
    [controller],
  );
  useLayoutEffect(() => {
    if (scene !== undefined) {
      controller?.project(scene);
    }
  }, [controller, scene]);
  return allowed ? controller?.motion : undefined;
}
