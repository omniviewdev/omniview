import {
  lazy,
  Suspense,
  useState,
  type ComponentProps,
  type ComponentType,
  type ReactNode,
} from 'react';
import { componentOf } from './lazyPart';

/**
 * A component whose code is a part of the app (`lazyPart`), with `coming` in its place until that is here. A lazy component keeps its first failure, so each mount asks by one of its own: a boundary's Retry, which mounts its children anew, reads
 * the part again.
 */
export function deferredPart<M, C extends ComponentType<any>>(
  load: () => Promise<M>,
  member: (module: M) => C,
  coming: ReactNode = null,
): (props: ComponentProps<C>) => ReactNode {
  return function DeferredPart(props) {
    const [Part] = useState(() => lazy(componentOf(load, member)));
    return (
      <Suspense fallback={coming}>
        <Part {...props} />
      </Suspense>
    );
  };
}
