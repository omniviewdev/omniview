import { createContext } from 'react';
import type { Updates } from './store';

/** The shell window's updates, for what is drawn inside it (the Settings sheet). `leave` closes what stands in the dialog's way. */
export const UpdatesContext = createContext<
  { readonly updates: Updates; readonly leave: () => void } | undefined
>(undefined);
