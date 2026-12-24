import { Icon, StatusMark, type StatusRole } from '@omniviewdev/kit';
import styles from './TestSteps.module.css';

/** `unchecked`: the test did not get this far. */
export type TestStepState = 'passed' | 'failed' | 'running' | 'unchecked';

export type TestStep = {
  readonly id: string;
  readonly state: TestStepState;
  /** The words of the step while it has not failed ("The sign-in is accepted"). */
  readonly passed: string;
  /** The words of the step once it has failed ("The sign-in is refused"): a failed step never keeps its good words. */
  readonly failed: string;
  /** What was found: an address, a time, the name of a sign-in. One line. Not drawn for a step that was not checked or is being checked. */
  readonly detail?: string | undefined;
};

export type TestStepsProps = {
  /** The name of the list. */
  readonly label: string;
  readonly steps: readonly TestStep[];
};

const ROLES: Readonly<Record<Exclude<TestStepState, 'unchecked'>, StatusRole>> = { passed: 'healthy', failed: 'error', running: 'progress' };

/** The steps of a test of a source, in their order: for each the glyph of its state, its words and what was found. */
export function TestSteps({ label, steps }: TestStepsProps) {
  return (
    <div className={styles.root}>
      <ol className={styles.list} aria-label={label}>
        {steps.map((step) => {
          const detail = step.state === 'unchecked' ? 'Not checked' : step.state === 'running' ? 'Checking' : step.detail;
          return (
            <li key={step.id} className={styles.step} data-ov-state={step.state}>
              {step.state === 'unchecked' ? <Icon name="circle-dashed" /> : <StatusMark role={ROLES[step.state]} />}
              <span className={styles.words}>{step.state === 'failed' ? step.failed : step.passed}</span>
              {detail === undefined || detail === '' ? null : (
                <span className={styles.detail} data-ov-clip="">
                  {detail}
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </div>
  );
}
