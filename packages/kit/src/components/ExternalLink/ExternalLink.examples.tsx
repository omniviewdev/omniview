import { ExternalLink, LinkProvider, MenuHost, type LinkHandler } from '@omniviewdev/kit';

const handler = (external: LinkHandler['external']): LinkHandler => ({ hrefOf: () => '#', onOpen: () => undefined, external });
const opens = handler(async () => ({ ok: true }));
const refuses = handler(async () => ({ ok: false, reason: 'failed' }));
const none = handler(undefined);

/** With words of its own, the host it goes to stands beside them. */
export const Named = () => <MenuHost><LinkProvider handler={opens}><ExternalLink address="https://docs.example.com/guide?page=2">Guide</ExternalLink></LinkProvider></MenuHost>;

/** Without words it is the address. */
export const Address = () => <MenuHost><LinkProvider handler={opens}><ExternalLink address="https://docs.example.com/guide" /></LinkProvider></MenuHost>;

/** A letter that looks like another shows as what is opened. */
export const LookAlike = () => <MenuHost><LinkProvider handler={opens}><ExternalLink address="https://ex\u0430mple.test/">example.com</ExternalLink></LinkProvider></MenuHost>;

/** Press it: why it did not open is said beside it. */
export const Refused = () => <MenuHost><LinkProvider handler={refuses}><ExternalLink address="https://docs.example.com/">Guide</ExternalLink></LinkProvider></MenuHost>;

/** A host without a browser to open: text, with Copy address in its menu. */
export const Unavailable = () => <MenuHost><LinkProvider handler={none}><ExternalLink address="https://docs.example.com/">Guide</ExternalLink></LinkProvider></MenuHost>;
