import type { ModifierEvent, OpenHow } from './types';

/**
 * The disposition a click or a key picks (ch16 S64): none is smart, Option changes nothing, Shift+Command a new tab, Command a
 * background tab (Control elsewhere, and the middle button), Shift a window. Commands run on Enter and ignore the modifiers; that is the caller's rule.
 */
export function dispositionOf(
  event: ModifierEvent | undefined,
  options: { readonly platform?: 'mac' | 'other' | undefined } = {},
): OpenHow {
  if (!event) {
    return 'smart';
  }

  const command = options.platform === 'mac' ? event.metaKey === true : event.ctrlKey === true;
  if (event.button === 1 || event.type === 'auxclick') {
    return 'background';
  }

  if (command && event.shiftKey === true) {
    return 'new';
  }

  if (command) {
    return 'background';
  }

  if (event.shiftKey === true) {
    return 'window';
  }

  return 'smart';
}
