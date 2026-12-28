import { useEffect, useState, type RefObject } from 'react';

/**
 * Whether an element is near enough to the viewport to be worth what it costs (a frame that runs a part): true from one viewport
 * before it comes into view, and false again once it is more than three away. Between the two it keeps what it had, so that a page
 * that is scrolled back and forth does not build and drop the same frame at every pass.
 */
export function useNearViewport(ref: RefObject<Element | null>, enabled = true): boolean {
  const [near, setNear] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!element || !enabled) return;
    const viewport = window.innerHeight;
    const entering = new IntersectionObserver(
      (entries) => {
        if (entries.at(-1)?.isIntersecting) setNear(true);
      },
      { rootMargin: `${viewport}px 0px` },
    );
    const leaving = new IntersectionObserver(
      (entries) => {
        if (entries.at(-1)?.isIntersecting === false) setNear(false);
      },
      { rootMargin: `${3 * viewport}px 0px` },
    );
    entering.observe(element);
    leaving.observe(element);
    return () => {
      entering.disconnect();
      leaving.disconnect();
    };
  }, [ref, enabled]);
  return near;
}
