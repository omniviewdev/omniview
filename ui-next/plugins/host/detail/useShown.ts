import { useSyncExternalStore } from 'react';

const isShown = () => !document.hidden;
const watchShown = (notify: () => void) => {
  document.addEventListener('visibilitychange', notify);
  return () => {
    document.removeEventListener('visibilitychange', notify);
  };
};

/** Whether the window is on screen, as what stands on a page while it is not asks before it reads. */
export const useShown = (): boolean => useSyncExternalStore(watchShown, isShown);
