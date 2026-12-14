/** While the page is on its way: blocks where the frame and the lines will be. */
export function PageSkeleton() {
  return (
    <div className="page-skeleton" role="status" aria-label="Loading the page">
      <div className="skeleton-block skeleton-hero" />
      <div className="skeleton-block skeleton-line" />
      <div className="skeleton-block skeleton-line skeleton-short" />
    </div>
  );
}
