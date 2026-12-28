import type { ReactNode } from 'react';
import { Count } from '@omniviewdev/kit';

/** A section of a component's page: its anchor, its heading (with how many it holds) and, at the end of the heading's line, its own controls. */
export function Section({
  id,
  title,
  count,
  tools,
  children,
}: {
  id: string;
  title: string;
  count?: number;
  tools?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section id={id} className="page-section" aria-labelledby={`${id}-title`}>
      <div className="section-head">
        <h2 id={`${id}-title`}>
          {title}
          {count === undefined ? null : <Count value={count} />}
        </h2>
        {tools ? <div className="section-tools">{tools}</div> : null}
      </div>
      {children}
    </section>
  );
}
