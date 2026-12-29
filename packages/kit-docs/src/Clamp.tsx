import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';

/**
 * Text that takes two lines and no more, with "More" when it has more to say. The button is there only while the text is cut. It sits
 * under the text, or, for `inline`, at the end of the last line, where a line of its own would cost the page a line.
 */
export function Clamp({ children, inline = false }: { children: ReactNode; inline?: boolean }) {
  const body = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [cut, setCut] = useState(false);

  useLayoutEffect(() => {
    const element = body.current;
    if (!element || open) return;
    const measure = () => setCut(element.scrollHeight > element.clientHeight + 1);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [open]);

  return (
    <div className="clamp" data-inline={inline ? '' : undefined}>
      <div ref={body} className="clamp-body" data-open={open ? '' : undefined}>
        {children}
      </div>
      {(cut || open) && (
        <button
          type="button"
          className="clamp-more"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {open ? 'Less' : 'More'}
        </button>
      )}
    </div>
  );
}
