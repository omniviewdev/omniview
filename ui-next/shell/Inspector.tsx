import { useLayoutEffect, useRef } from 'react';
import styles from './Inspector.module.css';
import { rememberFocus, restoreFocus, type Remembered } from './palette/focus';
import type { ShellInspector } from './registration';

type InspectorProps = {
  readonly inspector: ShellInspector;
};

/**
 * The right region (LH4b), drawn while the registration has an inspector and the window has room (`useInspectorRoom`): the landmark named by the registration, holding the owner's content. It is a complementary landmark of its own and the
 * content is not: the kit's `InspectorPanel` has none. Its own element takes the focus (`tabIndex` -1, and an F6 stop) when it opens, once; Escape from inside it asks the owner to close (`useRegionKeys`); and when it goes away with the
 * focus lost, the focus returns to the element that had it when it opened, or to the page when that is gone. It never closes itself: the owner stops registering it.
 */
export function Inspector({ inspector: { label, content } }: InspectorProps) {
  const element = useRef<HTMLElement>(null);
  /** Who had the focus when the region opened, kept once: React runs the effect again in StrictMode, and by then the region has the focus. */
  const opener = useRef<Remembered | null>(null);

  // Mounting is opening: the focus is remembered, and the region takes it. Going away gives it back once the region is out of the document (a focus that is still lost then, and no other: a person who moved on keeps theirs).
  useLayoutEffect(() => {
    const kept = opener.current ?? rememberFocus();
    opener.current = kept;
    element.current?.focus({ preventScroll: true });
    return () => {
      queueMicrotask(() => {
        restoreFocus(kept);
      });
    };
  }, []);

  return (
    <aside ref={element} className={styles.inspector} data-shell-region="inspector" data-shell-focus="" tabIndex={-1} aria-label={label}>
      {content}
    </aside>
  );
}
