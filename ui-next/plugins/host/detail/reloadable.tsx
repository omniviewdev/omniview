import { lazy, Suspense, useState, type ComponentType, type ReactNode } from 'react';

/**
 * A component whose code is loaded when it is first drawn, with `waiting` in its place until then. A load that failed is not kept: what is drawn next, as by the Retry of the boundary that caught it, loads it anew.
 */
export function reloadable<P extends Record<string, unknown>>(
  load: () => Promise<ComponentType<P>>,
  waiting: ReactNode,
): ComponentType<P> {
  const make = () =>
    lazy(async () =>
      load().then(
        (component) => ({ default: component }),
        (error: unknown) => {
          Loaded = make();
          throw error;
        },
      ),
    );
  let Loaded = make();
  return function Reloadable(props: P) {
    // The one this began with, which a failure of it does not change under it.
    const [Held] = useState(() => Loaded);
    return (
      <Suspense fallback={waiting}>
        <Held {...props} />
      </Suspense>
    );
  };
}
