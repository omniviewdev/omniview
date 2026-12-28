import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { IconButton } from '../IconButton';
import styles from './controls.module.css';
import { WORDS } from './words';

export type ChangeStepperProps = {
  /** Called when the person asks for the change before the chosen time. */
  readonly onPrevious: () => void;
  /** Called when the person asks for the change after it. */
  readonly onNext: () => void;
  /** Why there is no earlier change. Set, the button stays in place, says so, and does nothing. */
  readonly previousDisabledReason?: string | undefined;
  /** Why there is no later change (for example, while following now). */
  readonly nextDisabledReason?: string | undefined;
} & DataAttributes;

/**
 * Two buttons that step the chosen time to the change before it and the change after it. Each is its own Tab stop; one that has nowhere to
 * go stays focusable and says why. Built from the kit's `IconButton`. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function ChangeStepper({
  onPrevious,
  onNext,
  previousDisabledReason,
  nextDisabledReason,
  ...rest
}: ChangeStepperProps) {
  return (
    <span {...dataAttributes(rest)} className={styles.stepper} data-ov-part="change-stepper">
      <IconButton
        icon="arrow-left"
        label={WORDS.previousChange}
        variant="ghost"
        disabledReason={previousDisabledReason}
        onClick={onPrevious}
      />
      <IconButton
        icon="arrow-right"
        label={WORDS.nextChange}
        variant="ghost"
        disabledReason={nextDisabledReason}
        onClick={onNext}
      />
    </span>
  );
}
