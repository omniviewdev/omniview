import { Icon, tip } from '@omniviewdev/kit';
import {
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentType,
  type Ref,
  type RefObject,
} from 'react';
import { useTabLabels } from './labels';
import styles from './tabs/TabStrip.module.css';
import { useOverflow } from './useOverflow';

type Scrolled = { readonly scroller: RefObject<HTMLElement | null> };

type Props<P extends Record<string, unknown>> = Scrolled & {
  /** The tabs of the strip, in order. */
  readonly ids: readonly string[];
  /** The list holds more than the strip (`StripList`). */
  readonly beyond?: boolean | undefined;
  /** What the list is called in a sentence: `the list of all tabs`. */
  readonly what: string;
  /** Reads the list's code. One function for the life of the seat. */
  readonly load: () => Promise<ComponentType<P & Scrolled>>;
  /** What the list is given besides the scroller. */
  readonly given: P;
  readonly say: ((text: string) => void) | undefined;
};

/**
 * The place of the list of all the tabs of a strip, at its end: the top row's and the panel's sessions alike. Its code is read once there are two tabs. A window that is offline cannot read it: while a tab is out of view, the list's place holds a button that says so and reads it again. The button
 * stays while it reads, so the keyboard stays on it; a press that fails again is said.
 */
export function StripListSeat<P extends Record<string, unknown>>({
  scroller,
  ids,
  beyond = false,
  what,
  load,
  given,
  say,
}: Props<P>) {
  const [list, setList] = useState<{ readonly View: ComponentType<P & Scrolled> }>();
  const [failed, setFailed] = useState(false);
  const [presses, setPresses] = useState(0);
  const button = useRef<HTMLButtonElement>(null);
  /** The keyboard was on the button when the list came: it goes on to the list's. */
  const onward = useRef(false);

  const unread = useEffectEvent((error: unknown) => {
    console.warn(`[tabs] ${what} could not be read`, error);
    setFailed(true);
    if (presses > 0) {
      say?.(`Still couldn’t load ${what}.`);
    }
  });
  const came = useEffectEvent((View: ComponentType<P & Scrolled>) => {
    onward.current = button.current !== null && document.activeElement === button.current;
    setList({ View });
  });

  useEffect(() => {
    let live = true;
    void load().then(
      (View) => {
        if (live) {
          came(View);
        }
      },
      (error: unknown) => {
        if (live) {
          unread(error);
        }
      },
    );
    return () => {
      live = false;
    };
  }, [load, presses]);

  useLayoutEffect(() => {
    if (!onward.current) {
      return;
    }

    onward.current = false;
    const strip =
      scroller.current?.closest('[data-shell-part="panelHeader"]') ??
      scroller.current?.parentElement;
    // The list draws its button once it has measured the strip, after this commit.
    queueMicrotask(() => {
      (
        strip?.querySelector<HTMLElement>('[data-all-tabs] button') ??
        strip?.querySelector<HTMLElement>('[role=tab][tabindex="0"]')
      )?.focus({ preventScroll: true });
    });
  }, [list, scroller]);

  if (list !== undefined) {
    return <list.View {...given} scroller={scroller} />;
  }

  return failed ? (
    <Unread
      ref={button}
      scroller={scroller}
      ids={ids}
      beyond={beyond}
      label={`Couldn’t load ${what}. Retry`}
      onRetry={() => {
        setPresses((count) => count + 1);
      }}
    />
  ) : null;
}

/** The button in the list's place. Where every face is in view there is no list to miss, and nothing is drawn. */
function Unread({
  ref,
  scroller,
  ids,
  beyond,
  label,
  onRetry,
}: Scrolled & {
  readonly ref: Ref<HTMLButtonElement>;
  readonly ids: readonly string[];
  readonly beyond: boolean;
  readonly label: string;
  readonly onRetry: () => void;
}) {
  const overflows = useOverflow(scroller, ids, useTabLabels());
  return overflows || beyond ? (
    <button
      ref={ref}
      type="button"
      tabIndex={0}
      className={styles.new}
      data-all-tabs=""
      aria-label={label}
      {...tip(label)}
      onClick={onRetry}
    >
      <Icon name="triangle-alert" />
    </button>
  ) : null;
}
