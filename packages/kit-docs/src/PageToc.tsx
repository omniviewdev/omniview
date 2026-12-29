import { useEffect, useRef, useState } from 'react';

export type TocItem = {
  id: string;
  label: string;
  children?: readonly { id: string; label: string }[];
};

/** How far below the top of the window a section starts to be the one that is being read: under the header, and a little more than where a link puts it (64 px), so that the last sections count when the page ends before they reach the top. */
const READING_LINE = 120;

/** The last of `ids` (in page order) whose top has passed the reading line, and the last of them once the page cannot scroll further. */
function useScrollSpy(ids: readonly string[]): string | undefined {
  const [active, setActive] = useState<string>();
  const key = ids.join(' ');

  useEffect(() => {
    const order = key.split(' ').filter(Boolean);
    let frame = 0;
    function update() {
      frame = 0;
      let current: string | undefined = order[0];
      for (const id of order) {
        const element = document.getElementById(id);
        if (!element) continue;
        if (element.getBoundingClientRect().top > READING_LINE) break;
        current = id;
      }
      if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 2)
        current = order.at(-1);
      setActive(current);
    }
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(update);
    };
    update();
    window.addEventListener('scroll', schedule, { passive: true });
    window.addEventListener('resize', schedule);
    // A page whose data comes after it grows without a scroll: the sections are where they are only once it has.
    const growth = new ResizeObserver(schedule);
    growth.observe(document.body);
    return () => {
      window.removeEventListener('scroll', schedule);
      window.removeEventListener('resize', schedule);
      growth.disconnect();
      if (frame) cancelAnimationFrame(frame);
    };
  }, [key]);

  return active;
}

/** The sections of the page, and the examples under the one that holds them while it is the one being read. The one being read is marked and kept in view. */
export function PageToc({ items }: { items: readonly TocItem[] }) {
  const list = useRef<HTMLElement>(null);
  const active = useScrollSpy(
    items.flatMap(({ id, children }) => [id, ...(children ?? []).map((child) => child.id)]),
  );

  useEffect(() => {
    // Scroll the list, and only the list: the page is where the reader is.
    const box = list.current;
    const link = box?.querySelector('[aria-current="location"]');
    if (!box || !link) return;
    const around = box.getBoundingClientRect();
    const row = link.getBoundingClientRect();
    if (row.top < around.top) box.scrollTop += row.top - around.top;
    else if (row.bottom > around.bottom) box.scrollTop += row.bottom - around.bottom;
  }, [active]);

  if (items.length === 0) return null;
  return (
    <aside className="page-toc">
      <nav aria-label="On this page" ref={list}>
        <p className="eyebrow">On this page</p>
        <ul role="list">
          {items.map(({ id, label, children }) => {
            const within = active === id || children?.some((child) => child.id === active);
            return (
              <li key={id}>
                <a href={`#${id}`} aria-current={active === id ? 'location' : undefined}>
                  {label}
                </a>
                {within && children && children.length > 0 && (
                  <ul role="list">
                    {children.map((child) => (
                      <li key={child.id}>
                        <a
                          href={`#${child.id}`}
                          aria-current={active === child.id ? 'location' : undefined}
                        >
                          {child.label}
                        </a>
                      </li>
                    ))}
                  </ul>
                )}
              </li>
            );
          })}
        </ul>
      </nav>
    </aside>
  );
}
