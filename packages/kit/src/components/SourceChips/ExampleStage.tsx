import { useEffect, useRef, useState, type ReactNode } from 'react';

/**
 * The box a log example sits in; `boxClass` is the CSS Module class that gives it its size. It mounts what it holds when it comes near the screen and not with the page, because
 * the parts page mounts every example in one commit and a log view measures in a layout effect. Without an IntersectionObserver (a test) it mounts at once. Internal to the examples.
 */
export function ExampleStage({ boxClass, children }: { readonly boxClass: string | undefined; readonly children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const [near, setNear] = useState(() => typeof IntersectionObserver === 'undefined');
  useEffect(() => {
    const element = box.current;
    if (element === null || typeof IntersectionObserver === 'undefined') {
      return undefined;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setNear(true);
          observer.disconnect();
        }
      },
      { rootMargin: '200px' },
    );
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, []);

  return (
    <div ref={box} className={boxClass}>
      {near ? children : null}
    </div>
  );
}
