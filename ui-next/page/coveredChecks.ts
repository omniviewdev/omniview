import { createContext } from 'react';

/** The checks whose findings the page's own sections already say: the host's Findings section leaves them out. */
export const CoveredChecks = createContext<ReadonlySet<string>>(new Set());
