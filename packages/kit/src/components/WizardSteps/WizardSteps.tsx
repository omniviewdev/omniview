import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import styles from './WizardSteps.module.css';

export type WizardStep = {
  /** Keys the step, and is what `current` and `onSelect` name. Unique among the steps. */
  readonly id: string;
  /** What the step is for ("Networking"). */
  readonly label: string;
};

export type WizardStepsProps = {
  /** What the steps are of ("Create cluster steps"): the name of the list. */
  readonly label: string;
  /** In their order: a step before the current one is done, one after it is to come. */
  readonly steps: readonly WizardStep[];
  /** The id of the step on screen. */
  readonly current: string;
  /** Opens a step. Without it, no step is a control. */
  readonly onSelect?: ((id: string) => void) | undefined;
  /** The steps `onSelect` opens: those done (`done`, the default: a wizard goes back, never past a step it has not checked), or every other step (`all`: every step is filled). */
  readonly reach?: 'done' | 'all' | undefined;
} & DataAttributes;

/**
 * The steps of a wizard in a row (the mock's `H.steps`): an ordered list named by `label`, each step a numbered marker and its name, the step on screen marked as the current step
 * (`aria-current="step"`), those before it done, with a check. A step `onSelect` reaches is a button and a Tab stop; the others are text. The wizard's actions are not here: they are
 * the form's (`FormActions`). Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Navigation
 * @icon route
 */
export function WizardSteps({
  label,
  steps,
  current,
  onSelect,
  reach = 'done',
  ...rest
}: WizardStepsProps) {
  const at = steps.findIndex((step) => step.id === current);
  // The step a person opened here: once it is the current step its button is gone, so the focus goes to the step itself rather than to the document.
  const opened = useRef<string | undefined>(undefined);
  const currentFace = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    if (opened.current === current) {
      currentFace.current?.focus();
    }

    opened.current = undefined;
  }, [current]);
  return (
    <ol
      {...dataAttributes(rest)}
      className={styles.root}
      aria-label={label}
      data-ov-part="wizard-steps"
    >
      {steps.map((step, index) => {
        const state = index < at ? 'done' : index === at ? 'current' : 'upcoming';
        const face: ReactNode = (
          <>
            <span className={styles.marker} aria-hidden="true" data-ov-part="marker">
              {state === 'done' ? <Icon name="check" size={12} /> : index + 1}
            </span>
            <span className={styles.label} data-ov-part="step-label">
              {step.label}
              {state === 'done' ? <span className={styles.visuallyHidden}>, done</span> : null}
            </span>
          </>
        );
        const reachable =
          onSelect !== undefined && state !== 'current' && (reach === 'all' || state === 'done');
        return (
          <li
            key={step.id}
            className={styles.step}
            aria-current={state === 'current' ? 'step' : undefined}
            data-ov-part="step"
            data-ov-state={state}
          >
            {reachable ? (
              <button
                type="button"
                tabIndex={0}
                className={styles.face}
                onClick={() => {
                  opened.current = step.id;
                  onSelect(step.id);
                }}
                data-ov-action="step"
              >
                {face}
              </button>
            ) : (
              <span
                ref={state === 'current' ? currentFace : undefined}
                className={styles.face}
                tabIndex={state === 'current' ? -1 : undefined}
              >
                {face}
              </span>
            )}
          </li>
        );
      })}
    </ol>
  );
}
