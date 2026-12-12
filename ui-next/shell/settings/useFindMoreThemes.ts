import { createContext, useContext } from 'react';
import { useMaybeSettings } from './context';

// Native Settings asks the main workspace to open the tab. Audit denies the windows/tab/ event family.
export const FIND_MORE_THEMES_EVENT = 'windows/tab/find-more-themes';
export const FindMoreThemesContext = createContext<(() => void) | undefined>(undefined);

export function useFindMoreThemes(): (() => void) | undefined {
  const native = useContext(FindMoreThemesContext);
  const sheet = useMaybeSettings();
  return native ?? sheet?.findMoreThemes;
}
