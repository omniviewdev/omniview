import { Icon, StatusMark } from '@omniviewdev/kit';
import styles from './TestSteps.module.css';

export type TestStep = {
  readonly id: string;
  /** The SDK's word for the check (`passed`, `failed`, `skipped`, or an empty one), `running`, or `asking` while the host's question is open. A plugin's process writes it: only `passed` uses the good words, and any other word reads as not checked. */
  readonly state: string;
  /** What the step is about ("Sign-in"): all that is said of it while it is being checked or was not. */
  readonly name: string;
  /** The words of a step that passed ("The sign-in is accepted"). */
  readonly passed: string;
  /** The words of a step that failed ("The sign-in is refused"). */
  readonly failed: string;
  /** What was found: an address, a time, the name of a sign-in. One line. Drawn for a step that passed or failed. */
  readonly detail?: string | undefined;
};

export type TestStepsProps = {
  /** The name of the list. */
  readonly label: string;
  readonly steps: readonly TestStep[];
};

/** How a state is drawn. Any word that is not one of these is a step that was not checked. */
function drawn({ state, name, passed, failed, detail }: TestStep) {
  switch (state) {
    case 'passed':
      return { state, role: 'healthy', words: passed, detail } as const;
    case 'failed':
      return { state, role: 'error', words: failed, detail } as const;
    case 'running':
      return { state, role: 'progress', words: name, detail: 'Checking' } as const;
    case 'asking':
      return {
        state: 'running',
        role: 'progress',
        words: name,
        detail: 'Waiting for approval',
      } as const;
    default:
      return { state: 'skipped', role: undefined, words: name, detail: 'Not checked' } as const;
  }
}

/** The steps of a test of a source, in their order: for each the glyph of its state, its words and what was found. */
export function TestSteps({ label, steps }: TestStepsProps) {
  return (
    <div className={styles.root}>
      <ol className={styles.list} aria-label={label} aria-live="polite">
        {steps.map((step) => {
          const { state, role, words, detail } = drawn(step);
          return (
            <li key={step.id} className={styles.step} data-ov-state={state}>
              {role === undefined ? <Icon name="circle-dashed" /> : <StatusMark role={role} />}
              <span className={styles.words}>{words}</span>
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
