import { Component, useMemo, type ReactElement, type RefObject } from 'react';
import { captureArt, GraphAnimations, stageEntrances, type Art } from './graphAnimations';
import { coalesceIntent, MAX_MOTION_MS, planMotion, type MotionIntent, type MotionPlan, type MotionScene } from './motion';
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
export function useGraphMotion(world: GraphMotion['world'], scene: MotionScene | undefined, intent: MotionIntent, enabled: boolean, fitKey: number, progress: ProgressMotion | undefined): GraphMotion | undefined {
  return useMemo(() => enabled && scene !== undefined ? { world, scene, intent, fitKey, progress } : undefined, [world, scene, intent, enabled, fitKey, progress]);
}

type FrameProps = { readonly motion: GraphMotion | undefined; readonly children: ReactElement };
type Capture = {
  readonly plan: MotionPlan;
  readonly art: Art;
  readonly intent: MotionIntent;
  readonly deadline: number;
};
type Active = {
  readonly scene: MotionScene;
  readonly run: GraphAnimations;
  readonly timer: number;
  readonly progress: ProgressMotion | undefined;
};

/** getSnapshotBeforeUpdate is the last point where the real outgoing shapes and
 * old glyphs still exist. Layout effects would already see React's new paths and
 * ink. No scene is cloned, and the live tree remains authoritative throughout. */
export class GraphMotionFrame extends Component<FrameProps, unknown, Capture | null> {
  private active: Active | undefined;
  private pending: (Omit<Capture, 'plan'> & { readonly staged: readonly Element[] }) | undefined;

  override getSnapshotBeforeUpdate(previous: FrameProps): Capture | null {
    const { motion } = this.props;
    const prior = previous.motion;
    if (motion === undefined || prior?.fitKey !== motion.fitKey || prior.scene.scene === motion.scene.scene) {
      return null;
    }

    const world = motion.world.current;
    if (world === null || typeof world.animate !== 'function') {
      return null;
    }

    // Rebase on the playing destination, not a chain of intermediate watch events.
    const intent = coalesceIntent(this.pending?.intent, motion.intent);
    const plan = planMotion(this.active?.scene ?? prior.scene, motion.scene, intent, { enabled: true });
    return { plan, intent, deadline: performance.now() + MAX_MOTION_MS, art: captureArt(world, plan, this.pending?.art) };
  }

  override componentDidUpdate(previous: FrameProps, _state: unknown, capture?: Capture | null) {
    const { motion } = this.props;
    const world = motion?.world.current;
    if (motion === undefined || world === null || world === undefined || previous.motion?.fitKey !== motion.fitKey || capture?.plan.overLimit === true) {
      this.stop();
      return;
    }

    this.active?.run.releaseDetached(world);
    if (capture === null || capture === undefined) {
      return;
    }

    // Returning to the active destination drops the pending batch, not the
    // sequence that's already playing. An over-limit change stops both above.
    this.unstage();
    if (capture.plan.mode === 'instant') {
      return;
    }

    if (this.active === undefined) {
      this.start(world, motion, capture.plan, capture.art);
    } else {
      const { art, intent, deadline, plan } = capture;
      this.pending = { art, intent, deadline, staged: stageEntrances(world, plan, art) };
    }
  }

  override componentWillUnmount() {
    this.stop();
  }

  override render() {
    return this.props.children;
  }

  private start(world: HTMLElement, motion: GraphMotion, plan: MotionPlan, art: Art) {
    const run = new GraphAnimations();
    motion.progress?.setPlaying(true);
    const end = performance.now() + plan.duration;
    try {
      if (run.play(world, plan, art)) {
        const timer = window.setTimeout(() => {
          this.finish(); 
        }, Math.max(0, end - performance.now()));
        this.active = { run, timer, scene: motion.scene, progress: motion.progress };
      }
    } finally {
      if (this.active === undefined) {
        motion.progress?.setPlaying(false);
      }
    }
  }

  private finish() {
    const active = this.active!;
    const pending = this.pending;
    const { motion } = this.props;
    const world = motion?.world.current;
    if (pending === undefined || motion === undefined || world === null || world === undefined) {
      this.stop();
      return;
    }

    // Waiting for another batch consumes the new batch's budget. In particular a
    // pending pulse must not append a second 600 ms to an almost finished one.
    const budgetMs = pending.deadline - performance.now();
    const plan = planMotion(active.scene, motion.scene, pending.intent, { enabled: true, budgetMs });
    if (plan.mode === 'instant') {
      this.stop();
      return;
    }

    this.unstage();
    active.run.cancel();
    this.active = undefined;
    this.start(world, motion, plan, pending.art);
  }

  private unstage() {
    if (this.pending !== undefined) {
      for (const element of this.pending.staged) {
        element.removeAttribute('data-ov-pending');
      }

      this.pending = undefined;
    }
  }

  private stop() {
    this.unstage();
    if (this.active !== undefined) {
      window.clearTimeout(this.active.timer);
      this.active.run.cancel();
      this.active.progress?.setPlaying(false);
      this.active = undefined;
    }
  }
}
