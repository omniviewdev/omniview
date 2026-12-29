import { createContext, useContext } from 'react';
import { useMaybeSettings } from './context';

// The pages of the workspace that a setting leads to: the themes of the registry and Resource Visuals, which are places of work in a tab.

export type WorkspacePage = 'themes' | 'resource-visuals';

export const isWorkspacePage = (value: unknown): value is WorkspacePage =>
  value === 'themes' || value === 'resource-visuals';

// Native Settings asks the main workspace to open the tab. Audit denies the windows/tab/ event family.
export const OPEN_WORKSPACE_PAGE_EVENT = 'windows/tab/open-page';
export const WorkspacePagesContext = createContext<((page: WorkspacePage) => void) | undefined>(
  undefined,
);

/** Opens a page in the workspace. Undefined where there is none to open it in. */
export function useWorkspacePages(): ((page: WorkspacePage) => void) | undefined {
  const native = useContext(WorkspacePagesContext);
  const sheet = useMaybeSettings();
  return native ?? sheet?.openPage;
}
