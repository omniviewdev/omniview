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
import { useTabLabels } from '../labels';
import { useTabs } from './context';
import { useTabIds } from './hooks';
import styles from './TabStrip.module.css';
import { useOverflow } from './useOverflow';

type ListProps = { readonly scroller: RefObject<HTMLElement | null> };

const UNREAD = 'Couldn’t load the list of all tabs. Retry';
const STILL_UNREAD = 'Still couldn’t load the list of all tabs.';

/**
 * The place of the list of all tabs at the end of the strip. Its code is read once there are two tabs. A window that is offline cannot read it: while a tab is out of view, the list's place holds a button that says so and reads it again. The button
 * stays while it reads, so the keyboard stays on it; a press that fails again is said.
 */
export function AllTabsSeat({
  scroller,
  say,
}: ListProps & { readonly say: ((text: string) => void) | undefined }) {
  const [list, setList] = useState<{ readonly View: ComponentType<ListProps> }>();
  const [failed, setFailed] = useState(false);
  const [presses, setPresses] = useState(0);
  const button = useRef<HTMLButtonElement>(null);
  /** The keyboard was on the button when the list came: it goes on to the list's. */
  const onward = useRef(false);

  const unread = useEffectEvent((error: unknown) => {
    console.warn('[tabs] the list of all tabs could not be read', error);
    setFailed(true);
    if (presses > 0) {
      say?.(STILL_UNREAD);
    }
  });
  const came = useEffectEvent((View: ComponentType<ListProps>) => {
    onward.current = button.current !== null && document.activeElement === button.current;
    setList({ View });
  });

  useEffect(() => {
    let live = true;
    void import('./AllTabs')
      .then((module) => module.default)
      .then(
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
  }, [presses]);

  useLayoutEffect(() => {
    if (!onward.current) {
      return;
    }

    onward.current = false;
    const strip = scroller.current?.parentElement;
    // The list draws its button once it has measured the strip, after this commit.
    queueMicrotask(() => {
      (
        strip?.querySelector<HTMLElement>('[data-all-tabs] button') ??
        strip?.querySelector<HTMLElement>('[role=tab][tabindex="0"]')
      )?.focus({ preventScroll: true });
    });
  }, [list, scroller]);

  if (list !== undefined) {
    return <list.View scroller={scroller} />;
  }

  return failed ? (
    <Unread
      ref={button}
      scroller={scroller}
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
  onRetry,
}: ListProps & { readonly ref: Ref<HTMLButtonElement>; readonly onRetry: () => void }) {
  const overflows = useOverflow(scroller, useTabIds(useTabs()), useTabLabels());
  return overflows ? (
    <button
      ref={ref}
      type="button"
      tabIndex={0}
      className={styles.new}
      data-all-tabs=""
      aria-label={UNREAD}
      {...tip(UNREAD)}
      onClick={onRetry}
    >
      <Icon name="triangle-alert" />
    </button>
  ) : null;
}
