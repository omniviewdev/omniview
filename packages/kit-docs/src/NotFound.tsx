import { componentPath } from './links';
import { PageLink } from './PageLink';

/**
 * What the address names is not a page of the reference. `name` is the component name that an older link asked for, or the path under the
 * site root that has no page; the components whose names it resembles are offered.
 */
export function NotFound({
  name,
  parts,
}: {
  name: string;
  parts: readonly { part: string; slug: string }[];
}) {
  const path = name.includes('/');
  const key = name.toLowerCase().replace(/[^a-z0-9]/g, '');
  const similar =
    key && !path
      ? parts
          .filter(({ part }) => {
            const candidate = part.toLowerCase();
            return candidate.includes(key) || key.includes(candidate);
          })
          .slice(0, 6)
      : [];

  return (
    <article className="doc not-found" role="alert">
      <h1 id="page-title" tabIndex={-1}>
        {path ? 'Page not found' : 'Component not found'}
      </h1>
      <p className="summary">
        {path ? (
          <>
            The reference has no page at <code>/{name}</code>.
          </>
        ) : (
          <>
            The Kit has no component named <code>{name}</code>.
          </>
        )}
      </p>
      {similar.length > 0 ? (
        <>
          <p className="section-intro">Did you mean:</p>
          <ul className="not-found-links">
            {similar.map(({ part, slug }) => (
              <li key={part}>
                <PageLink className="text-link" to={componentPath(slug)}>
                  {part}
                </PageLink>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p className="section-intro">
          Pick a page from the list, or{' '}
          <PageLink className="part-link" to="">
            start from the overview
          </PageLink>
          .
        </p>
      )}
    </article>
  );
}
