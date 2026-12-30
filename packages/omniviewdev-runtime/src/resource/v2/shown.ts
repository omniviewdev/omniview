import { Call, type CancellablePromise } from '@wailsio/runtime';
import type { ResourceReference } from './reference';

// What a window asks about a resource it shows. It is a module of its own, called by name, so that the window's entry
// does not carry it: only an offer at a point of the host that is at a resource, or a `label` condition, calls it.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
const page = crypto.randomUUID();

/** The host's own reading of a resource it holds: nothing of it is what a page said. `scope` is `<dimension>=<value>` in the order of the type's identity dimensions, `null` where a fact could not carry it. */
export type ShownReading = {
  readonly reference: ResourceReference;
  readonly name?: string;
  readonly scope: readonly string[] | null;
  readonly version?: string;
  /** Those of the facts that the ask named which the object has, of the facts its type declares: a text, a number or a list of texts. */
  readonly facts?: Readonly<Record<string, string | number | readonly string[]>>;
};
/** The answers about one resource: one for each label test, and the reading, `null` while the host holds none of it in that connection. */
export type ShownAnswers = {
  readonly labels: ReadonlyArray<'yes' | 'no' | 'unknown'>;
  readonly resource: ShownReading | null;
};

/** The most resources one call names: the host's bound of the asks of a window. */
const CALL_ASKS = 256;

type ShownAsk = {
  readonly key: string;
  readonly number: number;
  readonly tests: ReadonlyArray<{ label: string; equals?: string }>;
  readonly facts: readonly string[];
};
type Waiting<T> = {
  readonly ask: ShownAsk;
  readonly done: (value: T) => void;
  readonly failed: (error: unknown) => void;
};

/**
 * Gathers what one turn of the window asks, or releases, of a connection, and makes one call for it: a list asks about every row it draws at once. `settle` gives each its part of the call's answer.
 */
function gathered<T, R>(
  method: string,
  settle: (waiting: Waiting<T>, answer: R, at: number) => void,
) {
  const held = new Map<string, Array<Waiting<T>>>();
  return (pluginID: string, connectionID: string, ask: ShownAsk) =>
    new Promise<T>((done, failed) => {
      const route = JSON.stringify([pluginID, connectionID]);
      let waiting = held.get(route);
      if (!waiting) {
        const gathering: Array<Waiting<T>> = [];
        held.set(route, (waiting = gathering));
        queueMicrotask(() => {
          held.delete(route);
          for (let from = 0; from < gathering.length; from += CALL_ASKS) {
            const sent = gathering.slice(from, from + CALL_ASKS);
            (
              Call.ByName(
                `${service}.${method}`,
                pluginID,
                connectionID,
                page,
                sent.map((each) => each.ask),
              ) as CancellablePromise<R>
            ).then(
              (answer) => {
                sent.forEach((each, at) => {
                  settle(each, answer, at);
                });
              },
              (error: unknown) => {
                sent.forEach((each) => {
                  each.failed(error);
                });
              },
            );
          }
        });
      }

      waiting.push({ ask, done, failed });
    });
}

const asking = gathered<ShownAnswers, ReadonlyArray<ShownAnswers | null>>(
  'ShownResource',
  (waiting, answers, at) => {
    const answer = answers[at];
    if (answer) {
      waiting.done(answer);
    } else {
      waiting.failed(new Error('The window already asks about as many resources as it may.'));
    }
  },
);
const releasing = gathered<void, unknown>('ShownRelease', (waiting) => {
  waiting.done();
});

/**
 * What the host says of the resource at `key`: its reading of it with the named facts, and whether it has each label. The window is told when an answer changes (`resource/shown/changed`), until it releases the ask.
 * `number` is the window's count of the ask: a release ends the ask of its number and no later one, and an older ask never replaces a newer one, whatever order they arrive in.
 * The count is of this life of the page, which `page` names: a page that is loaded again counts from one.
 */
export const askShown = (
  pluginID: string,
  connectionID: string,
  key: string,
  number: number,
  tests: ReadonlyArray<{ label: string; equals?: string }>,
  facts: readonly string[] = [],
) => asking(pluginID, connectionID, { key, number, tests, facts });
export const releaseShown = (pluginID: string, connectionID: string, key: string, number: number) =>
  releasing(pluginID, connectionID, { key, number, tests: [], facts: [] });
