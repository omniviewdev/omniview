import type { ChipTone } from './Chip';

/** Every tone, written out so that a tone added to `ChipTone` and left out of this table does not compile. */
const TONES: Readonly<Record<ChipTone, true>> = {
  success: true,
  warning: true,
  error: true,
  info: true,
  muted: true,
  neutral: true,
};

/** Whether a name that came from outside (a plugin's cell) is a tone of the design: checked before it is drawn, as `isStatusRole` checks a role. */
export const isChipTone = (name: string): name is ChipTone => Object.hasOwn(TONES, name);
