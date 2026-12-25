import { packageSize } from '../plugins-page/ReleasePanels';
import { BUSY_STATES } from './store';
import type { DownloadProgress, UpdateStatus } from './types';

export function channelName(channel: string): string {
  if (channel === 'stable') {
    return 'Stable';
  }

  return channel === 'nightly' ? 'Nightly' : channel.replace(/^feature-/u, '');
}

export function percentOf(progress: DownloadProgress | undefined): number | 'indeterminate' {
  return progress === undefined || progress.total <= 0 ? 'indeterminate' : Math.min(100, Math.floor((progress.written * 100) / progress.total));
}

export function bytesOf(progress: DownloadProgress | undefined): string | undefined {
  if (progress === undefined || progress.written <= 0) {
    return undefined;
  }

  return progress.total > 0 ? `${packageSize(progress.written)} of ${packageSize(progress.total)}` : packageSize(progress.written);
}

/** A time of the wire as this computer's clock reads it, or "" for none. The one formatter of the dialog's and Settings' dates, so that a day and its time cannot be of two zones. */
function localDate(value: string, withTime: boolean, timeZone: string | undefined): string {
  const at = Date.parse(value);
  return Number.isFinite(at) ? new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: withTime ? 'short' : undefined, timeZone }).format(at) : '';
}

/** `timeZone` is the computer's when it is not given. */
export function publishedDay(status: UpdateStatus, timeZone?: string): string {
  return localDate(status.publishedAt, false, timeZone);
}

export function checkedLine(status: UpdateStatus, timeZone?: string): string {
  const moment = localDate(status.lastCheckedAt, true, timeZone);
  if (moment !== '') {
    return `Last checked ${moment}`;
  }

  // A first check that failed was a check: nothing is said of one.
  return status.error === '' ? 'Not checked yet' : '';
}

/** One sentence of where the app's update stands. */
export function stateSentence(status: UpdateStatus): string {
  if (status.state === 'unconfigured') {
    return status.unsupportedReason === '' ? 'This build does not update itself.' : status.unsupportedReason;
  }

  if (status.error !== '' && status.state !== 'ready') {
    return 'The last update attempt failed.';
  }

  if (status.canceled && status.state !== 'ready' && !BUSY_STATES.has(status.state)) {
    return status.availableVersion === '' ? 'The update check was canceled.' : `The download was canceled. Omniview ${status.availableVersion} is available.`;
  }

  switch (status.state) {
    case 'error':
      return 'The last update attempt failed.';
    case 'checking':
      return 'Checking for updates…';
    case 'available':
      return `Omniview ${status.availableVersion} is available.`;
    case 'downloading':
      return `Downloading Omniview ${status.availableVersion}.`;
    case 'verifying':
    case 'installing':
      return `Preparing Omniview ${status.availableVersion}.`;
    case 'ready':
      return `Omniview ${status.availableVersion} is ready. Restart to update.`;
    default:
      if (status.unpublished) {
        return `No release is published on the ${channelName(status.channel)} channel yet.`;
      }

      return status.lastCheckedAt === '' ? 'Updates have not been checked yet.' : 'Omniview is up to date.';
  }
}

/** What an automatic update waits for, or nothing for one that does not wait. */
export function waitedFor({ waitsFor, waitsForTabs }: { readonly waitsFor: number; readonly waitsForTabs: number }): string {
  return [
    waitsFor === 0 ? '' : `${waitsFor} ${waitsFor === 1 ? 'operation' : 'operations'}`,
    waitsForTabs === 0 ? '' : `unsaved changes in ${waitsForTabs} ${waitsForTabs === 1 ? 'tab' : 'tabs'}`,
  ].filter(Boolean).join(' and ');
}
