import { createContext, useContext } from 'react';
import type { ActionHost } from './host';

export const ActionHostContext = createContext<ActionHost | undefined>(undefined);

/** The window's own action discovery and runner, absent outside the plugin host. */
export function useActionHost(): ActionHost | undefined {
  return useContext(ActionHostContext);
}
