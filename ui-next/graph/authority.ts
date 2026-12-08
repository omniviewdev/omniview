// Reading with the authority that is current: a saved tab or a link names a resource by an address whose authority was current when it was made, and the host refuses a read whose address carries another. The decorator that resolves the
// current authority lives in the runtime, because the history handle that a plugin's pages are given reads the same way (`withCurrentAuthority`, `packages/omniviewdev-runtime/src/resource/v2/graph-history-authority.ts`); this module is the
// page's name for it. See README.md ("Saved routes and the authority").
export { withCurrentAuthority } from '@omniviewdev/runtime/api';
export type { AuthorityClient, ResolvedAuthority } from '@omniviewdev/runtime/api';
