import { lazy, Suspense, type ReactNode } from 'react';
import { ActionShortcutSettingsContext } from '../../../shell/settings/context';
import { useActionHost } from './context';

const WorkspaceShortcuts = lazy(async () => import('./ActionShortcutSettings'));

const actionShortcutsPage = (
  <Suspense fallback={<p role="status">Loading action shortcuts…</p>}>
    <WorkspaceShortcuts />
  </Suspense>
);

export function ActionShortcutSettingsProvider({ children }: { readonly children: ReactNode }) {
  const source = useActionHost();
  return <ActionShortcutSettingsContext value={source === undefined ? undefined : actionShortcutsPage}>{children}</ActionShortcutSettingsContext>;
}
