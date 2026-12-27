import { useLayoutEffect, useState, type ReactNode } from 'react';
import { PlacementBoundary } from '../../page';
import type { ExtensionAuthority, ExtensionBinding } from './extensionAuthority';
import { pluginOf } from './extensionDeclarations';

// The one rule for a contributor's view that can leave the page (a panel that is closed, hidden or turned off, a tab that another takes the place of): what its code throws as it is taken away is caught by a boundary that stays where the view
// was, and is the contributor's failure. A boundary that leaves with the view catches nothing of its cleanup: the next one up is the owner's page, which would be taken down under the owner's name.

/** The view that was last told to leave, by authority: a boundary that is around the place of a view and names none attributes to it. */
const left = new WeakMap<ExtensionAuthority, { readonly binding: ExtensionBinding; readonly at: number }>();

/** How long after a view was told to leave a failure with no other name is taken to be of its leaving. */
const LEAVING_MS = 1_000;

export function leaving(authority: ExtensionAuthority, binding: ExtensionBinding): void {
  left.set(authority, { binding, at: performance.now() });
}

/** The most failures of one place in a moment that are drawn again: a person cannot close and open a panel that often, and what fails as it is drawn would loop. */
const FAILURES = 5;
const MOMENT_MS = 500;

/** Counts the failures of one place: whether the one now is to be drawn again. */
function counted(): () => boolean {
  let at = -Infinity;
  let count = 0;
  return () => {
    const now = performance.now();
    count = now - at > MOMENT_MS ? 1 : count + 1;
    at = now;
    return count <= FAILURES;
  };
}

/** Draws what stands now again, at once; what keeps failing is left out. */
function Again({ retry, again }: { readonly retry: () => void; readonly again: () => boolean }): null {
  useLayoutEffect(() => {
    if (again()) {
      retry();
    }
  }, [retry, again]);
  return null;
}

export function ViewStays({ authority, binding, children }: { readonly authority: ExtensionAuthority; readonly binding?: ExtensionBinding | undefined; readonly children: ReactNode }) {
  // Kept while the view that had it is gone.
  const [held, setHeld] = useState(binding);
  if (binding !== undefined && binding !== held) {
    setHeld(binding);
  }

  const [again] = useState(counted);
  return (
    <PlacementBoundary placement="contributed view" plugin={held && pluginOf(held.offer)} onError={error => {
      const gone = left.get(authority);
      const whose = held ?? (gone && performance.now() - gone.at < LEAVING_MS ? gone.binding : undefined);
      if (whose !== undefined) {
        authority.diagnostics.failed(whose, 'render', error);
      }
    }} fallback={retry => <Again retry={retry} again={again} />}>
      {children}
    </PlacementBoundary>
  );
}
