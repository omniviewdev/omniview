import { lazy, Suspense, type ReactNode } from 'react';
import { KeyboardSettingsContext } from '../../../shell/settings/context';
import { useActionHost } from './context';

const WorkspaceKeyboard = lazy(async () => import('./KeyboardSettings'));

const keyboardPage = (
  <Suspense fallback={<p role="status">Loading</p>}>
    <WorkspaceKeyboard />
  </Suspense>
);

/** The workspace contributes the Keyboard page: its action rows need the live catalogue, which the standalone Settings window has none of. */
export function KeyboardSettingsProvider({ children }: { readonly children: ReactNode }) {
  const source = useActionHost();
  return <KeyboardSettingsContext value={source === undefined ? undefined : keyboardPage}>{children}</KeyboardSettingsContext>;
}
