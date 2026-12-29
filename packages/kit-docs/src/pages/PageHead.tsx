import type { ReactNode } from 'react';

/** The head of a page that is not a component's: the section it is listed in, its title and what it is, and the files it is generated into. */
export function PageHead({
  section,
  title,
  summary,
  links,
}: {
  section: string;
  title: string;
  summary: ReactNode;
  links?: ReactNode;
}) {
  return (
    <header className="page-head">
      <div className="page-crumbs">
        <nav aria-label="Breadcrumb" className="crumbs">
          <span>{section}</span>
        </nav>
        {links && (
          <nav aria-label="Files" className="page-links">
            {links}
          </nav>
        )}
      </div>
      <h1 id="page-title" tabIndex={-1}>
        {title}
      </h1>
      <div className="summary">{summary}</div>
    </header>
  );
}
