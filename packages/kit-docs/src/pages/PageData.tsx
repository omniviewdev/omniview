import type { ReactNode } from 'react';
import type { Loaded } from '../data';
import { PageSkeleton } from '../PageSkeleton';

/** What a page draws from its file: a skeleton while the file is on its way, an alert if it did not come, and the page when it did. */
export function PageData<T>({
  result,
  children,
}: {
  result: Loaded<T> | undefined;
  children: (data: T) => ReactNode;
}) {
  if (!result) return <PageSkeleton />;
  if ('error' in result)
    return (
      <p className="load-status" role="alert">
        This page could not be loaded.
      </p>
    );
  return <>{children(result.data)}</>;
}
