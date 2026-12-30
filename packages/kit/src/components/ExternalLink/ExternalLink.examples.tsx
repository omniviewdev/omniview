import { ExternalLink, LinkProvider, type LinkHandler } from '@omniviewdev/kit';

const handler = (external: LinkHandler['external']): LinkHandler => ({
  hrefOf: () => '#',
  onOpen: () => undefined,
  external,
});
const opens = handler(async () => ({ ok: true }));
const refuses = handler(async () => ({ ok: false, reason: 'failed' }));
const none = handler(undefined);

/** With words of its own, the host it goes to stands beside them. */
export const Named = () => (
  <LinkProvider handler={opens}>
    <ExternalLink address="https://docs.example.com/guide?page=2">Guide</ExternalLink>
  </LinkProvider>
);

/** Without words it is the address. */
export const Address = () => (
  <LinkProvider handler={opens}>
    <ExternalLink address="https://docs.example.com/guide" />
  </LinkProvider>
);

/** A letter that looks like another shows as what is opened. */
export const LookAlike = () => (
  <LinkProvider handler={opens}>
    <ExternalLink address="https://ex\u0430mple.test/">example.com</ExternalLink>
  </LinkProvider>
);

/** Press it: why it did not open is said beside it. */
export const Refused = () => (
  <LinkProvider handler={refuses}>
    <ExternalLink address="https://docs.example.com/">Guide</ExternalLink>
  </LinkProvider>
);

/** A host without a browser to open: text, with Copy address in its menu. */
export const Unavailable = () => (
  <LinkProvider handler={none}>
    <ExternalLink address="https://docs.example.com/">Guide</ExternalLink>
  </LinkProvider>
);
