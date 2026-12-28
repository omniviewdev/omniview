import type { NoticesStore } from '../../../shell';

// The host's word that Omniview quit unexpectedly (`internal/telemetry/crashsend`, event `crash/notice`, plans/05 section 2.5). The host decides which of three it is from the consent level and telemetry.crash_auto_send; the page words it:
//
//   quit  off or local, or nowhere to send: "Omniview quit unexpectedly last time." [Report a problem…] [Dismiss]
//   ask   crash reports may be shared, auto-send off: "Omniview quit unexpectedly. Send a crash report?" [Review…] [Send] [Don't send]
//   loop  three crashes within ten minutes of their start, at every level (auto-send leaves only this one): [Start without plugins] [Report a problem…] [Dismiss]
//
// Several reports are one notice with a count. Review and Report a problem open the report window on the crash tab with the newest report preselected. Send sends the summary only. The notice has no text of a report.

export const CRASH_NOTICES = {
  quit: {
    title: 'Omniview quit unexpectedly last time.',
    report: 'Report a problem…',
    dismiss: 'Dismiss',
    key: 'crash/quit',
  },
  ask: {
    title: 'Omniview quit unexpectedly. Send a crash report?',
    review: 'Review…',
    send: 'Send',
    skip: 'Don’t send',
    key: 'crash/ask',
  },
  loop: {
    title: 'Omniview keeps quitting unexpectedly',
    detail:
      'It stopped three times within minutes of starting. Starting without plugins helps tell if one of them is the cause.',
    safe: 'Start without plugins',
    report: 'Report a problem…',
    dismiss: 'Dismiss',
    key: 'crash/loop',
  },
  sent: { title: 'Crash report sent. Thank you.', key: 'crash/sent' },
  kept: {
    title: 'The crash report is kept for now.',
    detail: 'Omniview offers to send it again the next time it starts.',
    key: 'crash/kept',
  },
  failed: {
    title: 'The crash report could not be sent.',
    detail: 'Omniview kept it.',
    key: 'crash/failed',
  },
  safeNext: {
    title: 'Omniview starts without plugins next time.',
    detail: 'Plugins come back the launch after.',
    key: 'crash/safe-next',
  },
} as const;

/** What the host says: the kind, how many reports, and their ids, newest first. */
export type CrashNoticeData = {
  readonly kind: 'quit' | 'ask' | 'loop';
  readonly count: number;
  readonly ids: readonly string[];
};

/** What a Send did, as the host counts reports. */
export type CrashSendResult = {
  readonly sent: number;
  readonly coalesced: number;
  readonly deferred: number;
  readonly failed: number;
};

/** The host's part of the flow: its bound calls and its event, and the report window. */
export type CrashNoticeHost = {
  /** The open notice, for a page that loaded after the event; undefined for a window the notice is not for. */
  readonly pending: () => Promise<unknown>;
  /** Subscribes to the host's notices; the returned function unsubscribes. */
  readonly subscribe: (handler: (data: unknown) => void) => () => void;
  readonly send: (ids: readonly string[]) => Promise<CrashSendResult>;
  readonly dismiss: (ids: readonly string[]) => Promise<void>;
  readonly acknowledge: () => Promise<void>;
  readonly startWithoutPlugins: () => Promise<void>;
  /** Opens the report window on the crash tab with this report preselected (empty: none). */
  readonly openReport: (crashId: string) => Promise<void>;
};

/** The notice the data is, or undefined when it is none (the host's empty notice has no kind). */
export function crashNoticeOf(data: unknown): CrashNoticeData | undefined {
  if (typeof data !== 'object' || data === null) {
    return undefined;
  }

  const { kind, count, ids } = data as { kind?: unknown; count?: unknown; ids?: unknown };
  if (kind !== 'quit' && kind !== 'ask' && kind !== 'loop') {
    return undefined;
  }

  const list = Array.isArray(ids)
    ? ids.filter((id): id is string => typeof id === 'string' && id !== '')
    : [];
  return {
    kind,
    count: typeof count === 'number' && count > 0 ? Math.floor(count) : Math.max(list.length, 1),
    ids: list,
  };
}

/** "3 crash reports", or "a crash report". */
function reports(count: number): string {
  return count === 1 ? 'a crash report' : `${count} crash reports`;
}

type Notices = Pick<NoticesStore, 'notify'>;

/** Shows the host's crash notices in the window's notices, from the one waiting now and from each the host sends; answers what ends the watch. */
export function watchCrashNotices(host: CrashNoticeHost, notices: Notices): () => void {
  let stopped = false;
  let shown = '';
  const present = (data: unknown): void => {
    const notice = crashNoticeOf(data);
    const signature = notice === undefined ? '' : `${notice.kind}:${notice.ids.join(',')}`;
    if (stopped || notice === undefined || signature === shown) {
      return;
    }

    shown = signature;
    show(host, notices, notice);
  };

  const stop = host.subscribe(present);
  host.pending().then(present, () => undefined);
  return () => {
    stopped = true;
    stop();
  };
}

function show(host: CrashNoticeHost, notices: Notices, notice: CrashNoticeData): void {
  const newest = notice.ids[0] ?? '';
  const say = (spec: Parameters<Notices['notify']>[0]): void => {
    notices.notify({ initiator: 'system', ...spec });
  };

  const open = (): void => {
    host.openReport(newest).catch(fail);
  };

  const reportAction = { id: 'report', label: CRASH_NOTICES.quit.report, run: open };

  function fail(): void {
    say({
      title: CRASH_NOTICES.failed.title,
      detail: CRASH_NOTICES.failed.detail,
      severity: 'warning',
      key: CRASH_NOTICES.failed.key,
      actions: [reportAction],
    });
  }

  if (notice.kind === 'quit') {
    const handle = notices.notify({
      title: CRASH_NOTICES.quit.title,
      ...(notice.count > 1 ? { detail: `There are ${reports(notice.count)}.` } : {}),
      severity: 'warning',
      initiator: 'system',
      key: CRASH_NOTICES.quit.key,
      actions: [
        {
          id: 'report',
          label: CRASH_NOTICES.quit.report,
          primary: true,
          run: () => {
            open();
            handle.dismiss();
          },
        },
        {
          id: 'dismiss',
          label: CRASH_NOTICES.quit.dismiss,
          run: () => {
            host.dismiss(notice.ids).catch(fail);
            handle.dismiss();
          },
        },
      ],
    });
  } else if (notice.kind === 'ask') {
    const handle = notices.notify({
      title:
        notice.count > 1
          ? `Omniview quit unexpectedly. Send ${reports(notice.count)}?`
          : CRASH_NOTICES.ask.title,
      detail:
        'Only a short technical summary is sent, with the ID of this installation. It has no crash text and no text of your work.',
      severity: 'warning',
      initiator: 'system',
      key: CRASH_NOTICES.ask.key,
      actions: [
        {
          id: 'review',
          label: CRASH_NOTICES.ask.review,
          primary: true,
          run: () => {
            open();
            handle.dismiss();
          },
        },
        {
          id: 'send',
          label: CRASH_NOTICES.ask.send,
          run: () => {
            handle.dismiss();
            host.send(notice.ids).then((result) => {
              if (result.sent + result.coalesced > 0) {
                say({
                  title: CRASH_NOTICES.sent.title,
                  severity: 'success',
                  key: CRASH_NOTICES.sent.key,
                });
              } else {
                say({
                  title: CRASH_NOTICES.kept.title,
                  detail: CRASH_NOTICES.kept.detail,
                  severity: 'info',
                  key: CRASH_NOTICES.kept.key,
                  actions: [reportAction],
                });
              }
            }, fail);
          },
        },
        {
          id: 'skip',
          label: CRASH_NOTICES.ask.skip,
          run: () => {
            host.dismiss(notice.ids).catch(fail);
            handle.dismiss();
          },
        },
      ],
    });
  } else {
    const handle = notices.notify({
      title: CRASH_NOTICES.loop.title,
      detail: CRASH_NOTICES.loop.detail,
      severity: 'error',
      initiator: 'system',
      key: CRASH_NOTICES.loop.key,
      actions: [
        {
          id: 'safe',
          label: CRASH_NOTICES.loop.safe,
          primary: true,
          run: () => {
            host.startWithoutPlugins().then(() => {
              say({
                title: CRASH_NOTICES.safeNext.title,
                detail: CRASH_NOTICES.safeNext.detail,
                severity: 'info',
                key: CRASH_NOTICES.safeNext.key,
              });
            }, fail);
            handle.dismiss();
          },
        },
        {
          id: 'report',
          label: CRASH_NOTICES.loop.report,
          run: () => {
            open();
            handle.dismiss();
          },
        },
        {
          id: 'dismiss',
          label: CRASH_NOTICES.loop.dismiss,
          run: () => {
            host.acknowledge().catch(fail);
            handle.dismiss();
          },
        },
      ],
    });
  }
}
