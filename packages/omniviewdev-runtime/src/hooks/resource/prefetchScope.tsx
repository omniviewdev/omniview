import React from 'react';

const PrefetchScope = React.createContext(false);

/**
 * Host-only. What the components under it read is read ahead of a page a person may open next. A collection's source view that only
 * reads under this scope acquired lingers PREFETCH_VIEW_LINGER_MS once released, instead of VIEW_LINGER_MS, so a hover that no click
 * follows keeps no source open for minutes. The page's own read, outside any scope, gives the view the full linger for good.
 */
export function ResourcePrefetchScope({
  children,
}: {
  children?: React.ReactNode;
}): React.ReactElement {
  return <PrefetchScope.Provider value>{children}</PrefetchScope.Provider>;
}

/** Whether the calling component reads under a `ResourcePrefetchScope`. */
export function useInResourcePrefetchScope(): boolean {
  return React.useContext(PrefetchScope);
}
