import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { IconButton } from '../IconButton';
import { WORDS } from './words';

export type FollowLiveProps = {
  /** Whether the view stays on now. The caller owns it. */
  readonly following: boolean;
  /** Called with the state the person asked for: `true` to follow now, `false` to stop and stay where it is. */
  readonly onFollowingChange: (following: boolean) => void;
  /** Why following is not available. The button stays in place, says so, and does nothing. */
  readonly disabledReason?: string | undefined;
  /** Draw the button as its glyph alone, for a place with no room for the words. Its name is the same. */
  readonly iconOnly?: boolean | undefined;
} & DataAttributes;

/**
 * The toggle that keeps a view on now: pressed, the view stays on now and moves with it; a click lets go. It is a pressed toggle, not a
 * mode switch in disguise: following stops as soon as a past time is chosen, and this button is only the way back. Built from the kit's
 * `Button` and `IconButton`. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function FollowLive({
  following,
  onFollowingChange,
  disabledReason,
  iconOnly,
  ...rest
}: FollowLiveProps) {
  const toggle = () => {
    onFollowingChange(!following);
  };

  if (iconOnly === true) {
    return (
      <IconButton
        {...dataAttributes(rest)}
        icon="play"
        label={WORDS.followLive}
        variant="secondary"
        pressed={following}
        disabledReason={disabledReason}
        onClick={toggle}
      />
    );
  }

  return (
    <Button
      {...dataAttributes(rest)}
      icon="play"
      variant="secondary"
      size="compact"
      pressed={following}
      disabledReason={disabledReason}
      onClick={toggle}
    >
      {WORDS.followLive}
    </Button>
  );
}
