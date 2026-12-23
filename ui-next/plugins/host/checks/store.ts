import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { ApplyAnswer, Explanation, FixOffer, FixRun, OffersAnswer, Suppression } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { ActionPreview } from '../../../../packages/omniviewdev-runtime/src/action/preview';
import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import type { FindingRef } from '../../../shell/panel/problems/types';
import type { PreviewStep } from '../actions/ActionPreview';
import { reading } from '../problems/reading';
import type { HostProblems } from '../problems/store';
import type { FindingApi } from './api';
import { FINDING_KEY, FIXES_FORBIDDEN, OFFER_CHANGED } from './words';

// What a sheet knows of one finding. It holds the finding's id and asks the host again at each change, so a finding that clears, or whose connection drops, is followed while its row has left the list. It changes
// nothing here: an action is run, and what holds then is read.

/** Why the host does not answer the finding: the connection's checks are off, the connection is not checked now, or the host holds it no more. */
export type Absent = 'off' | 'unchecked' | 'forgotten';

/** The fixes of a finding whose check declares some. */
export type FixesRead = {
  /** The offers, and the runs that are remembered. */
  readonly offers: OffersAnswer | undefined;
  readonly runs: readonly FixRun[];
  /** Why they were not read, in the host's words. */
  readonly unread: string | undefined;
};

/** What a person asked to see of one fix before it is run: the offer as the preview answered it, which is what an apply names. */
export type FixPreview = { readonly fix: string; readonly offer: FixOffer | undefined; readonly step: PreviewStep };

export type FindingSnapshot = {
  /** The last that was read: kept when the finding cannot be read any more. */
  readonly explanation: Explanation | undefined;
  readonly absent: Absent | undefined;
  /** The row of the list, which alone says that the problem is snoozed. */
  readonly problem: Row | undefined;
  readonly suppression: Suppression | undefined;
  /** What the window calls the plugin and the connection; the connection's id where it has no name. */
  readonly pluginName: string;
  readonly connectionName: string;
  /** Of a finding that a relist left unconfirmed: why its type is not fully read now, or nothing where it is. */
  readonly typeUnread: string | undefined;
  /** The last read failed: what is shown may be old. */
  readonly failed: boolean;
  readonly fixes: FixesRead | undefined;
  readonly preview: FixPreview | undefined;
  /** Why an apply ran nothing though nobody refused it. */
  readonly fixNote: string | undefined;
  /** An action is out: its question, and then its change. */
  readonly running: string | undefined;
  /** Why the last action changed nothing, or what the host does not know of it. */
  readonly refused: string | undefined;
};

const NOTHING = {
  explanation: undefined, absent: undefined, problem: undefined, suppression: undefined, typeUnread: undefined, failed: false, fixes: undefined, preview: undefined, fixNote: undefined, running: undefined, refused: undefined,
} as const;

export type FindingView = {
  readonly getSnapshot: () => FindingSnapshot;
  /** Reads the finding and follows its changes until the function it answers is called. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly retry: () => void;
  /** Runs an action of the host, `action` its id. Answers whether it was done. */
  readonly run: (action: string, input: Readonly<Record<string, unknown>>) => Promise<boolean>;
  readonly openLink: (url: string) => void;
  /** Asks what one fix would change. Nothing is run. */
  readonly preview: (fix: string) => Promise<void>;
  /** Runs the offer that was previewed, named by its hash alone. */
  readonly apply: (fix: string, offer: string) => Promise<boolean>;
  /** Undoes a run, by its record. */
  readonly rollback: (run: string) => Promise<boolean>;
};

/** `read`, or nothing where the host says that it holds no such thing. */
async function held<T>(read: PromiseLike<T | null>): Promise<T | undefined> {
  try {
    return (await read) ?? undefined;
  } catch (error) {
    if (parseAppError(error).code !== 'NOT_FOUND') {
      throw error;
    }

    return undefined;
  }
}

async function suppressionOf(api: FindingApi, { plugin, connection }: FindingRef, id: string): Promise<Suppression | undefined> {
  let cursor = '';
  do {
    let page;
    try {
      page = await api.suppressions(JSON.stringify({ plugin, connection, cursor }));
    } catch (error) {
      // A page of a browser is told no value a person set.
      if (parseAppError(error).code !== 'FORBIDDEN') {
        throw error;
      }

      return undefined;
    }

    const found = page?.suppressions.find((one) => one.id === id);
    if (found !== undefined) {
      return found;
    }

    cursor = page?.next ?? '';
  } while (cursor !== '');

  return undefined;
}

const quoted = (value: string): string => `"${value.replace(/[\\"]/g, '\\$&')}"`;

/** The row of the list that is of a finding, among those of its check on its connection. */
async function listed(api: FindingApi, { plugin, connection, id }: FindingRef, check: string): Promise<Row | undefined> {
  const query = `source:checks plugin:${quoted(plugin)} connection:${quoted(connection)} check:${quoted(check)}`;
  let cursor = '';
  do {
    const page = await api.search(JSON.stringify({ query, cursor, limit: 500 }));
    // The search ignores case, and two connections can hold a finding of one id: the row is of this connection, spelled as it is.
    const found = page?.rows.find((one) => one.source === 'checks' && one.key === `${FINDING_KEY}${id}` && one.subject.plugin === plugin && one.subject.connection === connection);
    if (found !== undefined) {
      return found;
    }

    cursor = page?.cursor ?? '';
  } while (cursor !== '');

  return undefined;
}

async function fixesOf(api: FindingApi, { plugin, connection, id }: FindingRef): Promise<FixesRead> {
  const of = JSON.stringify({ plugin, connection, id });
  try {
    const [offers, runs] = await Promise.all([api.offers(of), api.fixRuns(of)]);
    return { offers: offers ?? undefined, runs: runs?.runs ?? [], unread: undefined };
  } catch (error) {
    const { code, detail } = parseAppError(error);
    return { offers: undefined, runs: [], unread: code === 'FORBIDDEN' ? FIXES_FORBIDDEN : detail };
  }
}

/** `opened` is the id of the row the sheet was opened from, where it was opened from one. */
export function createFindingView(host: HostProblems, finding: FindingRef, opened: string | undefined): FindingView {
  const listeners = new Set<() => void>();
  const names = () => ({ pluginName: host.nameOfPlugin(finding.plugin), connectionName: host.nameOfConnection(finding.plugin, finding.connection) ?? finding.connection });
  let row = opened;
  /** The latest preview that was asked for: an answer to an older one is not shown. */
  let previews = 0;
  let snapshot: FindingSnapshot = { ...NOTHING, ...names() };
  let api: FindingApi | undefined;
  let stop: (() => void) | undefined;

  function publish(patch: Partial<FindingSnapshot>): void {
    snapshot = { ...snapshot, ...patch };
    for (const listener of [...listeners]) {
      listener();
    }
  }

  const coverageOf = (from: FindingApi) => from.coverage(JSON.stringify({ plugin: finding.plugin, connection: finding.connection }));

  async function whyAbsent(from: FindingApi): Promise<Absent> {
    const coverage = await coverageOf(from);
    if (coverage?.off === true) {
      return 'off';
    }

    return (coverage?.unread ?? '') === '' ? 'forgotten' : 'unchecked';
  }

  const read = reading(
    async (current) => {
      const from = api;
      if (from === undefined || listeners.size === 0) {
        return;
      }

      const explanation = await held(from.explain(JSON.stringify({ plugin: finding.plugin, connection: finding.connection, id: finding.id })));
      let problem: Row | undefined;
      if (row !== undefined) {
        problem = await held(from.problem(JSON.stringify({ id: row })));
      } else if (explanation !== undefined) {
        problem = await listed(from, finding, explanation.detail.finding.check);
        row = problem?.id;
      }

      const relisted = explanation?.detail.finding.staleCause === 'relist' ? explanation.detail.finding.type : undefined;
      const typeUnread = relisted === undefined ? undefined : (await coverageOf(from))?.types.find((one) => one.type === relisted)?.reason;
      const fixes = (explanation?.detail.finding.fixes?.length ?? 0) === 0 ? undefined : await fixesOf(from, finding);
      const absent = explanation === undefined ? await whyAbsent(from) : undefined;
      const by = explanation?.detail.finding.suppressedBy ?? '';
      const suppression = by === '' ? undefined : await suppressionOf(from, finding, by);
      if (current()) {
        publish({ explanation: explanation ?? snapshot.explanation, absent, problem, suppression, typeUnread, fixes: explanation === undefined ? snapshot.fixes : fixes, failed: false });
      }
    },
    () => {
      publish({ failed: true });
    },
  );

  /** What came of an apply or a rollback: a run, or the offers that stand where the named one no longer does. */
  function ran(answer: ApplyAnswer | null): void {
    const fresh = answer?.fresh ?? undefined;
    publish({
      preview: undefined,
      fixNote: fresh === undefined ? undefined : OFFER_CHANGED,
      ...(fresh === undefined || snapshot.fixes === undefined ? {} : { fixes: { ...snapshot.fixes, offers: fresh } }),
    });
  }

  /** One change at a time: `key` says which is out. A refusal of the code `silent` is the person's own no, and is not said back. */
  async function change(key: string, call: (from: FindingApi) => Promise<void>, silent?: string): Promise<boolean> {
    if (api === undefined || snapshot.running !== undefined) {
      return false;
    }

    publish({ running: key, refused: undefined, fixNote: undefined });
    try {
      await call(api);
    } catch (error) {
      const { code, detail } = parseAppError(error);
      publish({ running: undefined, refused: code === silent ? undefined : detail });
      return false;
    }

    publish({ running: undefined });
    void read();
    return true;
  }

  async function follow(): Promise<void> {
    try {
      api ??= await host.api?.findings();
    } catch {
      publish({ failed: true });
      return;
    }

    // Closed, or followed already, while the calls were loaded.
    if (api === undefined || listeners.size === 0 || stop !== undefined) {
      return;
    }

    const changed = (): void => {
      void read();
    };

    const stops = [api.onChange(changed), host.follow(changed, () => {
      publish(names());
    })];
    stop = () => {
      for (const one of stops) {
        one();
      }
    };

    changed();
  }

  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      void follow();
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop?.();
          stop = undefined;
        }
      };
    },
    retry: () => {
      if (api === undefined) {
        void follow();
      } else {
        void read();
      }
    },
    run: async (action, input) => change(action, async (from) => {
      await from.run(JSON.stringify({ action, input }));
    }, 'DECLINED'),
    preview: async (fix) => {
      const from = api;
      if (from === undefined) {
        return;
      }

      previews += 1;
      const mine = previews;
      publish({ preview: { fix, offer: undefined, step: { status: 'loading' } }, fixNote: undefined, refused: undefined });
      let preview: FixPreview;
      try {
        const answer = await from.previewFix(JSON.stringify({ plugin: finding.plugin, connection: finding.connection, id: finding.id, fix }));
        // What the host's enum names are the operations that the preview's part draws.
        const changes = (answer?.changes ?? []) as unknown as ActionPreview['changes'];
        preview = { fix, offer: answer?.fix, step: { status: 'ready', preview: { changes, warnings: answer?.warnings ?? [], blockers: answer?.blockers ?? [] } } };
      } catch (error) {
        preview = { fix, offer: undefined, step: { status: 'failed', message: parseAppError(error).detail } };
      }

      if (mine === previews) {
        publish({ preview });
      }
    },
    apply: async (fix, offer) => change(`apply:${fix}`, async (from) => {
      ran(await from.applyFix(JSON.stringify({ plugin: finding.plugin, connection: finding.connection, id: finding.id, fix, offer })));
    }),
    rollback: async (run) => change(`rollback:${run}`, async (from) => {
      ran(await from.rollback(JSON.stringify({ plugin: finding.plugin, connection: finding.connection, run })));
    }),
    openLink: (url) => {
      void api?.openLink(url).catch(() => {
        publish({ refused: 'The host did not open this address.' });
      });
    },
  };
}
