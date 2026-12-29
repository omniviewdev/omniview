import {
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type ComponentType,
  type ReactNode,
} from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import { componentOf } from './lazyPart';

/** Told when a part, or what stands for it after it failed, is on screen. */
const SettledContext = createContext<() => void>(() => undefined);

function Settled() {
  const settled = useContext(SettledContext);
  useLayoutEffect(settled, [settled]);
  return null;
}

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
        <Settled />
      </Suspense>
    );
  };
}

const CONTROL =
  ':is(a[href], button, input, select, textarea, [tabindex]):not(:disabled, [tabindex="-1"], [aria-disabled="true"])';

/** Puts the focus on an area without a control, such as an empty list, until it moves on: Tab then goes on from there. */
function standIn(place: Element): void {
  if (!(place instanceof HTMLElement) || place.hasAttribute('tabindex')) {
    return;
  }

  place.tabIndex = -1;
  // A ring says what a key acts on, and nothing here does.
  place.style.outline = 'none';
  place.addEventListener(
    'blur',
    () => {
      place.removeAttribute('tabindex');
      place.style.removeProperty('outline');
    },
    { once: true },
  );
  place.focus({ preventScroll: true });
}

/**
 * The boundary of a deferred part. Retry takes itself off the screen, and with it the place of somebody at the keyboard: they go on at the first control of what comes instead, the part or the next Retry, or where it stands. Somebody who went elsewhere
 * in the meantime stays there.
 */
export function PartBoundary({
  placement,
  fallback,
  children,
}: {
  readonly placement: string;
  readonly fallback: (retry: () => void) => ReactNode;
  readonly children: ReactNode;
}) {
  // What held the pressed Retry, from the inside out: the innermost that is still there is the part's place.
  const around = useRef<readonly Element[]>([]);
  const settled = useCallback(() => {
    const place = around.current.find((element) => element.isConnected);
    around.current = [];
    const { activeElement, body } = document;
    if (place === undefined || (activeElement !== null && activeElement !== body)) {
      return;
    }

    const control = place.querySelector<HTMLElement>(CONTROL);
    if (control === null) {
      standIn(place);
    } else {
      control.focus({ preventScroll: true });
    }
  }, []);
  return (
    <SettledContext value={settled}>
      <PlacementBoundary
        placement={placement}
        fallback={(retry) => (
          <>
            {fallback(() => {
              // WebKit gives a pressed button no focus: then the body has it, and nobody loses a place.
              const held: Element[] = [];
              for (
                let at = document.activeElement;
                at !== null && at !== document.body;
                at = at.parentElement
              ) {
                held.push(at);
              }

              around.current = held;
              retry();
            })}
            <Settled />
          </>
        )}
      >
        {children}
      </PlacementBoundary>
    </SettledContext>
  );
}
