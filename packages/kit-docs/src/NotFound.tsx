import { componentPath } from './links';
import { PageLink } from './PageLink';

/** What the address names is not a component of the Kit; the ones whose names it resembles are offered. */
export function NotFound({ name, parts }: { name: string; parts: readonly { part: string; slug: string }[] }) {
  const key = name.toLowerCase().replace(/[^a-z0-9]/g, '');
  const similar = key ? parts.filter(({ part }) => {
    const candidate = part.toLowerCase();
    return candidate.includes(key) || key.includes(candidate);
  }).slice(0, 6) : [];

  return (
    <article className="doc not-found" role="alert">
      <h1 id="component-title" tabIndex={-1}>Component not found</h1>
      <p className="summary">The Kit has no component named <code>{name}</code>.</p>
      {similar.length > 0 ? (
        <>
          <p className="section-intro">Did you mean:</p>
          <ul className="not-found-links">
            {similar.map(({ part, slug }) => (
              <li key={part}><PageLink className="text-link" to={componentPath(slug)}>{part}</PageLink></li>
            ))}
          </ul>
        </>
      ) : <p className="section-intro">Pick a component from the list.</p>}
    </article>
  );
}
