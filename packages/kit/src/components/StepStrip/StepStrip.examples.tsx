import { StepStrip, type Step } from '@omniviewdev/kit';
import styles from './StepStrip.examples.module.css';

const PASSED: readonly Step[] = [
  { name: 'pre-upgrade', count: 6, word: 'passed', role: 'healthy' },
  { name: 'objects', count: 2, word: 'changed', icon: 'pencil' },
  { name: 'post-upgrade', count: 6, word: 'passed', role: 'healthy' },
  { name: 'test', count: 3, word: 'not run', role: 'stopped' },
];

const FAILED: readonly Step[] = [
  { name: 'pre-upgrade', count: 1, of: 6, word: 'failed', role: 'error' },
  { name: 'objects', count: 2, word: 'not applied', role: 'stopped' },
  { name: 'post-upgrade', count: 6, word: 'not run', role: 'stopped' },
  { name: 'test', count: 3, word: 'not run', role: 'stopped' },
];

/** Every step in order, with what became of it. */
export const Passed = () => <StepStrip label="Upgrade steps" steps={PASSED} />;

/** A failed step has its own glyph and word beside the colour. */
export const Failed = () => <StepStrip label="Upgrade steps" steps={FAILED} />;

/** One step. */
export const One = () => <StepStrip label="Install steps" steps={PASSED.slice(0, 1)} />;

/** Six steps in little room: the strip wraps between steps, never inside one. */
export const SixNarrow = () => (
  <div className={styles.narrow}>
    <StepStrip
      label="Rollout steps"
      steps={[
        ...PASSED,
        { name: 'rollback', count: 1, word: 'not run', role: 'stopped' },
        { name: 'clean-up', count: 4, word: 'waiting', role: 'progress' },
      ]}
    />
  </div>
);
