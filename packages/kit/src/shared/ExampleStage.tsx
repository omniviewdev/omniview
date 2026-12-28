import { useEffect, useRef, useState, type ReactNode } from 'react';

/**
 * Reserve the example's box but wait until it approaches the viewport to start a stream or load an editor.
 * Keep it mounted after the first visit so scrolling does not discard edits or restart a session. Without
 * IntersectionObserver, mount immediately. This helper belongs only to the examples entry.
 */
export function ExampleStage({
  boxClass,
  children,
}: {
  readonly boxClass: string | undefined;
  readonly children: ReactNode;
}) {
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
