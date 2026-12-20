// What the new tree's tests need of the browser that jsdom does not have. The kit's hosts (the one tooltip and the one hover card of the window) are popover elements and throw in an engine without
// the Popover API; the shell mounts the hover card with every panel, so every test that draws a shell with one needs these two methods. A stand-in that only marks the element, never a layout:
// what a popover does in a real engine is the probes' to prove, not jsdom's.
import { vi } from 'vitest';

// The window listens to the credential service for the count on the Credentials entry of the rail (`credentials-page/railBadge.ts`) from the moment it is mounted, so a test of a window would send the service's calls over a transport that is not there, and its failures would
// land in the console of whatever test is running. The service is one that answers nothing; `service.test.ts` is about the real one and takes this away.
vi.mock('./shell/credentials-page/service', () => {
  const never = async () => new Promise<never>(() => undefined);
  const stop = () => () => undefined;
  return { credentialsClient: { status: never, allCredentials: never, allBindings: never, revocations: never, onEvent: stop, onInventoryChanged: stop } };
});

if (typeof HTMLElement.prototype.showPopover !== 'function') {
  HTMLElement.prototype.showPopover = function showPopover(this: HTMLElement) {
    this.setAttribute('data-test-popover-open', '');
  };

  HTMLElement.prototype.hidePopover = function hidePopover(this: HTMLElement) {
    this.removeAttribute('data-test-popover-open');
  };
}
