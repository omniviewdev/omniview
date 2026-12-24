import { showAppError, type NotificationOptions } from '@omniviewdev/runtime';
import { ExternalURLRefusedError, openExternalURL } from '@omniviewdev/runtime/api';

/**
 * Opens a plugin's repository through the host. The host refuses an address it does not open (`git://`, `ssh://`, one with user information): that is said as a notice, never an unhandled
 * rejection; any other failure (the browser could not start) goes through the established error notification.
 */
export function openRepository(address: string, notify: (options: NotificationOptions) => unknown): void {
  openExternalURL(address).catch((error: unknown) => {
    if (error instanceof ExternalURLRefusedError) {
      void notify({ title: 'The repository address was not opened', severity: 'warning', details: 'The app opens only web (http and https) addresses.' });
      return;
    }

    showAppError(notify, error, 'Could not open the repository');
  });
}
