import { Component, useMemo, type ReactElement, type RefObject } from 'react';
import { captureArt, GraphAnimations, type Art } from './graphAnimations';
import {
  coalesceIntent,
  MAX_MOTION_MS,
  planMotion,
  type MotionIntent,
  type MotionPlan,
  type MotionScene,
} from './motion';
import type { ProgressMotion } from './useProgressMotion';

export type GraphMotion = {
  readonly world: RefObject<HTMLElement | null>;
  readonly scene: MotionScene;
  readonly intent: MotionIntent;
  readonly fitKey: number;
  readonly progress: ProgressMotion | undefined;
};

/** Permission, both motion gates, page visibility and the live flow requirement are
 * shared with progress. Do not keep a previous scene when any of them is off. */
export function useGraphMotion(
  world: GraphMotion['world'],
  scene: MotionScene | undefined,
  intent: MotionIntent,
  enabled: boolean,
  fitKey: number,
  progress: ProgressMotion | undefined,
): GraphMotion | undefined {
  return useMemo(
    () => (enabled && scene !== undefined ? { world, scene, intent, fitKey, progress } : undefined),
    [world, scene, intent, enabled, fitKey, progress],
  );
}

type FrameProps = { readonly motion: GraphMotion | undefined; readonly children: ReactElement };
type Capture = {
  readonly plan: MotionPlan;
  readonly art: Art;
  readonly intent: MotionIntent;
  readonly deadline: number;
};
/** The animations of one batch, the scene they play to, and when the last of them ends. */
type Run = {
  readonly scene: MotionScene;
  readonly run: GraphAnimations;
  readonly end: number;
  readonly progress: ProgressMotion | undefined;
};
type Active = Run & { readonly timer: number };
type Queued = Run & Omit<Capture, 'plan'>;

/** getSnapshotBeforeUpdate is the last point where the real outgoing shapes and
 * old glyphs still exist. Layout effects would already see React's new paths and
 * ink. No scene is cloned, and the live tree remains authoritative throughout.
 *
 * A batch that arrives while a sequence plays is already in the tree: it is planned
 * from the scene that is playing, and its animations are made at once, each held until
 * the sequence in front of it ends. What leaves stays drawn, what changes keeps its old
 * ink, what moves stays where it was and what arrives stays unseen, so nothing is shown
 * in its final place and then taken back to be played. */
export class GraphMotionFrame extends Component<FrameProps, unknown, Capture | null> {
  private active: Active | undefined;
  private queued: Queued | undefined;

  override getSnapshotBeforeUpdate(previous: FrameProps): Capture | null {
    const { motion } = this.props;
    const prior = previous.motion;
    if (
      motion === undefined ||
      prior?.fitKey !== motion.fitKey ||
      prior.scene.scene === motion.scene.scene
    ) {
      return null;
    }

    const world = motion.world.current;
    if (world === null || typeof world.animate !== 'function') {
      return null;
    }

    // Rebase on the playing destination, not a chain of intermediate watch events.
    const intent = coalesceIntent(this.queued?.intent, motion.intent);
    const plan = planMotion(this.active?.scene ?? prior.scene, motion.scene, intent, {
      enabled: true,
    });
    return {
      plan,
      intent,
      deadline: performance.now() + MAX_MOTION_MS,
      art: captureArt(world, plan, this.queued?.art),
    };
  }

  override componentDidUpdate(previous: FrameProps, _state: unknown, capture?: Capture | null) {
    const { motion } = this.props;
    const world = motion?.world.current;
    if (
      motion === undefined ||
      world === null ||
      world === undefined ||
      previous.motion?.fitKey !== motion.fitKey ||
      capture?.plan.overLimit === true
    ) {
      this.stop();
      return;
    }

    this.active?.run.releaseDetached(world);
    this.queued?.run.releaseDetached(world);
    if (capture === null || capture === undefined) {
      return;
    }

    // Returning to the active destination drops the queued batch, not the
    // sequence that's already playing. An over-limit change stops both above.
    this.dequeue();
    if (capture.plan.mode === 'instant') {
      return;
    }

    const { art, intent, deadline } = capture;
    if (this.active === undefined) {
      const run = this.create(world, motion, capture.plan, art, 0);
      if (run !== undefined) {
        this.begin(run);
      }

      return;
    }

    // Waiting for another sequence consumes this batch's budget. In particular a
    // queued pulse must not append a second 600 ms to an almost finished one.
    const wait = Math.max(0, this.active.end - performance.now());
    const plan = planMotion(this.active.scene, motion.scene, intent, {
      enabled: true,
      budgetMs: deadline - performance.now() - wait,
    });
    if (plan.mode !== 'instant') {
      const run = this.create(world, motion, plan, art, wait);
      if (run !== undefined) {
        this.queued = { ...run, art, intent, deadline };
      }
    }
  }

  override componentWillUnmount() {
    this.stop();
  }

  override render() {
    return this.props.children;
  }

  private create(
    world: HTMLElement,
    motion: GraphMotion,
    plan: MotionPlan,
    art: Art,
    wait: number,
  ): Run | undefined {
    const run = new GraphAnimations(wait);
    return run.play(world, plan, art)
      ? {
          run,
          scene: motion.scene,
          end: performance.now() + wait + plan.duration,
          progress: motion.progress,
        }
      : undefined;
  }

  private begin({ run, scene, end, progress }: Run) {
    progress?.setPlaying(true);
    this.active = {
      run,
      scene,
      end,
      progress,
      timer: window.setTimeout(
        () => {
          this.finish();
        },
        Math.max(0, end - performance.now()),
      ),
    };
  }

  /** The sequence is over: the queued batch, whose animations are already running their delays, is the one that plays. */
  private finish() {
    const active = this.active!;
    const { queued } = this;
    active.run.cancel();
    this.active = undefined;
    this.queued = undefined;
    if (queued === undefined) {
      active.progress?.setPlaying(false);
    } else {
      this.begin(queued);
    }
  }

  private dequeue() {
    this.queued?.run.cancel();
    this.queued = undefined;
  }

  private stop() {
    this.dequeue();
    const { active } = this;
    if (active !== undefined) {
      window.clearTimeout(active.timer);
      active.run.cancel();
      active.progress?.setPlaying(false);
      this.active = undefined;
    }
  }
}
