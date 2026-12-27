import type { LinkHandler, ResourceLinkHandler } from '@omniviewdev/kit';
import { createContext } from 'react';
import type { ExtensionAuthority } from './extensionAuthority';

/** Host outlets only. Never pass this authority into a plugin contribution or its props. */
export const ExtensionAuthorityContext = createContext<ExtensionAuthority | null>(null);

/** How the window opens a resource that a contributed view names by the handle of a row it was given: the same opening as a link to the resource has. A view's Body is never given it. */
export type ContributorLinks = ResourceLinkHandler & Pick<LinkHandler, 'trusts'>;
export const ContributorLinksContext = createContext<ContributorLinks | undefined>(undefined);
