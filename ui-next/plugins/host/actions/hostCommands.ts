import { createContext, useContext } from 'react';

/** A command of the host a chord can be bound to: its id as the palette registers it, and the title the palette lists it by. */
export type BindableCommand = { readonly id: string; readonly title: string };

/** The commands the host's palette registers now, which the Keyboard page lists. Absent outside the plugin host. */
export const HostCommandsContext = createContext<(() => readonly BindableCommand[]) | undefined>(
  undefined,
);

export function useHostCommands(): (() => readonly BindableCommand[]) | undefined {
  return useContext(HostCommandsContext);
}
