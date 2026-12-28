import { useLayoutEffect, useState, type ReactNode } from 'react';
import { PlacementBoundary } from '../../../page';
import type { ExtensionAuthority, ExtensionBinding } from './extensionAuthority';
import { pluginOf } from './extensionDeclarations';

// The one rule for a contributor's view that can leave the page (a panel that is closed, hidden or turned off, a tab that another takes the place of): what its code throws as it is taken away is caught by a boundary that stays where the view
// was, and is the contributor's failure. A boundary that leaves with the view catches nothing of its cleanup: the next one up is the owner's page, which would be taken down under the owner's name.

/** The views that were told to leave a moment ago, by authority. */
const left = new WeakMap<
  ExtensionAuthority,
  ReadonlyArray<{ readonly binding: ExtensionBinding; readonly at: number }>
>();

/** How long after a view was told to leave a failure is taken to be of its leaving. */
const LEAVING_MS = 1_000;

export function leaving(authority: ExtensionAuthority, binding: ExtensionBinding): void {
  const at = performance.now();
  left.set(authority, [
    ...(left.get(authority) ?? []).filter(
      (one) => at - one.at < LEAVING_MS && one.binding.offer !== binding.offer,
    ),
    { binding, at },
  ]);
}

/**
 * Whose a failure is that a boundary caught: the view of its own place (`held`) where that one left just now, else the one view that left just now, else the view that stands there (`binding`). Nobody where that cannot be told: a plugin is not said to
 * have failed for what another threw.
 */
function blamed(
  authority: ExtensionAuthority,
  held: ExtensionBinding | undefined,
  binding: ExtensionBinding | undefined,
): ExtensionBinding | undefined {
  const now = performance.now();
  const gone = (left.get(authority) ?? []).filter((one) => now - one.at < LEAVING_MS);
  if (gone.length === 0) {
    return binding;
  }

  return gone.some((one) => one.binding.offer === held?.offer)
    ? held
    : gone.length === 1
      ? gone[0].binding
      : undefined;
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

/** Draws what stands now again, at once, for each failure; what keeps failing is left out. */
function Again({
  failure,
  retry,
  again,
}: {
  readonly failure: number;
  readonly retry: () => void;
  readonly again: () => boolean;
}): null {
  useLayoutEffect(() => {
    if (again()) {
      retry();
    }
  }, [failure, retry, again]);
  return null;
}

export function ViewStays({
  authority,
  binding,
  children,
}: {
  readonly authority: ExtensionAuthority;
  readonly binding?: ExtensionBinding | undefined;
  readonly children: ReactNode;
}) {
  // Kept while the view that had it is gone.
  const [held, setHeld] = useState(binding);
  if (binding !== undefined && binding !== held) {
    setHeld(binding);
  }

  const [again] = useState(counted);
  // Counted, and not told apart by what was thrown: two views may throw the same object.
  const [failures, setFailures] = useState(0);
  return (
    <PlacementBoundary
      placement="contributed view"
      plugin={held && pluginOf(held.offer)}
      onError={(error) => {
        setFailures((count) => count + 1);
        const whose = blamed(authority, held, binding);
        if (whose === undefined) {
          console.error(
            '[extensions] a view failed as it left, and no plugin is named for it',
            error,
          );
        } else {
          authority.diagnostics.failed(whose, 'render', error);
        }
      }}
      fallback={(retry) => <Again failure={failures} retry={retry} again={again} />}
    >
      {children}
    </PlacementBoundary>
  );
}
