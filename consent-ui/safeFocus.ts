import { useEffect, useRef } from 'react';

/**
 * Puts the focus back on the safe answer when the window loses it. The app can bring the window to the front again while the person types there: a Space or an Enter
 * that was meant for the app must not press the command that they had gone to before. Where there is no safe answer, the focus stands on nothing.
 */
export function useSafeFocus(safe: () => HTMLElement | null | undefined): void {
  const find = useRef(safe);
  useEffect(() => {
    find.current = safe;
  });
  useEffect(() => {
    const onBlur = () => {
      const home = find.current();
      home?.focus();
      if (document.activeElement !== home && document.activeElement instanceof HTMLElement) {
        document.activeElement.blur();
      }
    };

    window.addEventListener('blur', onBlur);
    return () => {
      window.removeEventListener('blur', onBlur);
    };
  }, []);
}
