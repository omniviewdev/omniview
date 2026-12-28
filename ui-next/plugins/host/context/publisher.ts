import type { PageContextV1 } from '../../../shell/core/context';
import type { PageContextSource } from './context';

// What leaves the window of the record of the page on screen (`context.ts`). The host is asked how much of it to send and says when that changes; while it wants nothing, the record is not read and nothing is sent. No timer, no poll: a change
// of the record or a word of the host is what starts a call, one call is made at a time, and what is sent is what the record says when the call is made.

/** The host's service of page context, as this window reaches it. */
export type PageSharingHost = {
  /** How much of the page to send, `off`, `page` or `selection`; it also says that the page named `document` has loaded, and drops what another one sent. */
  readonly wants: (document: string) => Promise<string>;
  /** Takes the record of the page on screen as JSON; the empty string says that there is none. */
  readonly publish: (document: string, record: string) => Promise<void>;
  /** The host's word that what it wants may have changed, or that it wants the record again. Any code of the window can raise an event of that name, so it carries no level: `wants` is asked. */
  readonly onWants: (listener: () => void) => () => void;
};

type Sharing = 'off' | 'page' | 'selection';

/** What is shared while something is: the level, and the record of this window that the host last accepted, with when. `undefined` while nothing is shared. */
export type PageShared = {
  readonly sharing: 'page' | 'selection';
  readonly sent: { readonly record: string; readonly at: number } | undefined;
};

export type PublishOptions = {
  /** Names this page of the window; another name is taken after a call that is refused. */
  readonly newDocument?: () => string;
  /** Told what is shared after it may have changed. */
  readonly told?: (shared: PageShared | undefined) => void;
};

const sharingOf = (value: unknown): Sharing | undefined =>
  value === 'off' || value === 'page' || value === 'selection' ? value : undefined;

/** The texts of a record that a person reads can be cut inside a character; the host refuses a record with half of one. */
function wellFormed(key: string, value: unknown): unknown {
  if ((key === 'title' || key === 'label') && typeof value === 'string') {
    return value.toWellFormed();
  }

  return key === 'crumbs' && Array.isArray(value)
    ? value.map((crumb: string) => crumb.toWellFormed())
    : value;
}

function wireOf(record: PageContextV1 | undefined, sharing: Sharing): string {
  if (record === undefined) {
    return '';
  }

  return JSON.stringify(
    sharing === 'selection' ? record : { ...record, selection: undefined },
    wellFormed,
  );
}

/**
 * Sends the record of the page on screen to the host until the answered function is called, which clears it there. The host names the window by the call.
 */
export function publishPageContext(
  source: Pick<PageContextSource, 'get' | 'subscribe'>,
  host: PageSharingHost,
  { newDocument = () => crypto.randomUUID(), told }: PublishOptions = {},
): () => void {
  let name = newDocument();
  let sharing: Sharing | undefined;
  // What the host holds of this document: nothing at first; `undefined` once the host may have dropped it, so that the record is sent whatever it says.
  let accepted: string | undefined = '';
  let asked = false;
  let due = true;
  let retried = false;
  let busy = false;
  let stopped = false;
  // The words heard of the host: an answer or an acceptance that one came during is older than it.
  let heard = 0;
  let unsubscribe: (() => void) | undefined;
  let sent: PageShared['sent'];
  const tell = (): void => {
    if (!stopped) {
      told?.(sharing === 'page' || sharing === 'selection' ? { sharing, sent } : undefined);
    }
  };

  const listen = (on: boolean): void => {
    if (on) {
      unsubscribe ??= source.subscribe(changed);
    } else {
      unsubscribe?.();
      unsubscribe = undefined;
    }
  };

  const take = (next: Sharing): void => {
    sharing = next;
    if (next === 'off') {
      sent = undefined;
    }

    listen(next !== 'off');
    tell();
  };

  async function send(): Promise<void> {
    if (!asked) {
      const before = heard;
      const answer = sharingOf(await host.wants(name));
      // A word that came during the question asks it again.
      if (stopped || heard !== before) {
        return;
      }

      asked = true;
      if (answer !== undefined) {
        take(answer);
      }
    }

    if (stopped || sharing === undefined || sharing === 'off') {
      return;
    }

    const record = wireOf(source.get(), sharing);
    if (record === accepted) {
      return;
    }

    const before = heard;
    await host.publish(name, record);
    sent = record === '' ? undefined : { record, at: Date.now() };
    tell();
    if (heard === before) {
      accepted = record;
    }
  }

  // What the host holds of this window goes when the publisher does. A clear that is refused is left: nothing is here to try it again.
  async function clear(): Promise<void> {
    if (sharing !== undefined && sharing !== 'off' && accepted !== '') {
      accepted = '';
      await host.publish(name, '').catch(() => undefined);
    }
  }

  async function drain(): Promise<void> {
    if (busy) {
      return;
    }

    busy = true;
    while (due && !stopped) {
      due = false;
      if (asked && sharing === 'off') {
        continue;
      }

      // One call at a time.
      try {
        await send();
      } catch {
        // The host refuses a document that another one of this window has followed, and only a new name repairs that. Once for each change: what is refused again waits for the next.
        name = newDocument();
        asked = false;
        accepted = '';
        // The host holds nothing of a record that it refused.
        sent = undefined;
        tell();
        // A refused question leaves the level unknown: the next change asks again.
        if ((sharing === undefined || sharing === 'off') && !stopped) {
          listen(true);
        }

        due ||= !retried;
        retried = true;
      }
    }

    busy = false;
    // Stopped while a call was open: the clear follows it, so that it is not the call that arrives first.
    if (stopped) {
      await clear();
    }
  }

  function changed(): void {
    due = true;
    retried = false;
    void drain();
  }

  const unlisten = host.onWants(() => {
    if (stopped) {
      return;
    }

    heard += 1;
    asked = false;
    // The host holds nothing while it wants nothing, and may have dropped what it held: the record is sent again whatever it says.
    accepted = undefined;
    changed();
  });
  void drain();

  return () => {
    stopped = true;
    unlisten();
    listen(false);
    if (!busy) {
      void clear();
    }
  };
}
