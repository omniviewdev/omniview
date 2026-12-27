// What the new tree's tests need of the browser that jsdom does not have. The kit's hosts (the one tooltip and the one hover card of the window) are popover elements and throw in an engine without
// the Popover API; the shell mounts the hover card with every panel, so every test that draws a shell with one needs these two methods. A stand-in that only marks the element, never a layout:
// what a popover does in a real engine is the probes' to prove, not jsdom's.
import { configure } from '@testing-library/dom';
import { expect, vi } from 'vitest';

// How long `findBy…` and `waitFor` wait before they give up. They return as soon as the thing is there, so this is only the time a failing test takes. The default of one second ran out on a runner where the test was the
// first to draw a view that is a chunk of its own. It stays below the limit of a test (5 s), so that the message names what was missing.
configure({ asyncUtilTimeout: 4000 });

// The window listens to the credential service for the count on the Credentials entry of the rail (`credentials-page/railBadge.ts`) from the moment it is mounted, so a test of a window would send the service's calls over a transport that is not there, and its failures would
// land in the console of whatever test is running. The service is one that answers nothing; `service.test.ts` is about the real one and takes this away.
vi.mock('./shell/credentials-page/service', () => {
  const never = async () => new Promise<never>(() => undefined);
  const stop = () => () => undefined;
  return { credentialsClient: { status: never, allCredentials: never, allBindings: never, revocations: never, onEvent: stop, onInventoryChanged: stop } };
});

// The window reads the host's own action list (`Service.ListHost`) when it attaches, and says in a notice when it cannot. A test of a window has no host to ask, so the read would fail and the notice would be in every
// test's toasts: the list is one that is empty. A test of the list gives its own (`hostCatalogTesting.ts`), and `actions/store.test.ts` and `hostFailureNotice.test.ts` are about the real reading and the notice.
vi.mock('../packages/omniviewdev-runtime/src/action/pinnedCatalog', async original => ({
  ...await original<Record<string, unknown>>(),
  GetHostActions: async () => ({ revision: 0, actions: [] }),
}));

if (typeof HTMLElement.prototype.showPopover !== 'function') {
  HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
    this.setAttribute('data-test-popover-open', '');
  };

  HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
    this.removeAttribute('data-test-popover-open');
  };
}

// jsdom runs no animations: an element has none. The old tree's tests share this file, and its popovers wait a frame wherever the method is there.
if (expect.getState().testPath?.includes('/ui-next/') === true) {
  Element.prototype.getAnimations = () => [];
}
