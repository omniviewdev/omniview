import type { NoticesStore } from '../../shell';

// The host's word that the window's webview is in trouble (`internal/telemetry/webview_health.go`, event `webview/notice`, plans/05 section 2.4). Two kinds: the page missed three heartbeats in a row (`unresponsive`: Linux, where the page hangs; a web process that ends is loaded again by the host
// nothing when its web process ends), and three webview terminations in ten minutes (`crash_loop`: WebView2's, since on macOS and Linux the page's process ended with the page, and the host says it in a dialog of its own). The first offers to reload the window; the second only says so. The host sends a notice once for each episode, and the key keeps a repeat quiet.

export const WEBVIEW_NOTICES = {
  unresponsive: {
    title: 'Omniview’s window is not responding',
    detail: 'Reload the window to bring it back.',
    key: 'webview/unresponsive',
    reload: 'Reload window',
  },
  crashLoop: {
    title: 'Omniview’s window keeps crashing',
    detail: 'It stopped three times in ten minutes.',
    key: 'webview/crash-loop',
  },
} as const;

/** Subscribes to the host's notices; the returned function unsubscribes. The handler gets the event's data as it came. */
export type WebviewNoticeSource = (handler: (data: unknown) => void) => () => void;

/** The kind of a notice, or undefined when the data is not one this window knows. */
export function webviewNoticeKind(data: unknown): 'unresponsive' | 'crash_loop' | undefined {
  if (typeof data !== 'object' || data === null) {
    return undefined;
  }

  const kind = (data as { kind?: unknown }).kind;
  return kind === 'unresponsive' || kind === 'crash_loop' ? kind : undefined;
}

/** Shows the host's webview notices in the window's notices; answers what ends the watch. `reload` reloads this window. */
export function watchWebviewNotices(source: WebviewNoticeSource, notices: Pick<NoticesStore, 'notify'>, reload: () => void): () => void {
  return source((data) => {
    const kind = webviewNoticeKind(data);
    if (kind === 'unresponsive') {
      notices.notify({
        title: WEBVIEW_NOTICES.unresponsive.title,
        detail: WEBVIEW_NOTICES.unresponsive.detail,
        severity: 'warning',
        initiator: 'system',
        key: WEBVIEW_NOTICES.unresponsive.key,
        actions: [{ id: 'reload', label: WEBVIEW_NOTICES.unresponsive.reload, primary: true, run: reload }],
      });
    } else if (kind === 'crash_loop') {
      notices.notify({
        title: WEBVIEW_NOTICES.crashLoop.title,
        detail: WEBVIEW_NOTICES.crashLoop.detail,
        severity: 'error',
        initiator: 'system',
        key: WEBVIEW_NOTICES.crashLoop.key,
      });
    }
  });
}
