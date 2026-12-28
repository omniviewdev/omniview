import {
  withCurrentAuthority,
  type Cancellable,
  type GraphHistoryReads,
} from '@omniviewdev/runtime/api';
import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type {
  GraphAnchorV1,
  GraphHandleTargetV1,
  GraphHostV1,
  GraphLinkedByHandleV1,
  GraphReadOptionsV1,
  GraphTarget,
} from '@omniviewdev/runtime/ui/v2';
import { runTitle } from '../actions/runTitle';
import type { ActionStore } from '../actions/store';
import { isHostActionID } from '../actions/types';
import type { PageGraphSource, Rooted } from './graphHost';

// The reads of `ctx.graph`, made by the first one that a handle is asked for (see `graphHost.ts`).

/** The rejection of a read whose page ended it: a cancellation, as `isCancelledError` reads it. */
const cancelled = (): Error =>
  Object.assign(new Error('The read was cancelled.'), { name: 'AbortError' });

/**
 * A call as a promise the page can end: its signal ends the call that was made and the promise rejects as a cancellation, whether or not the host stopped the work in time, and a signal that is aborted already makes no call.
 * Whatever the call rejects with is the page's to read (`parseAppError`).
 */
async function ended<Answer>(
  start: () => Cancellable<Answer>,
  options: GraphReadOptionsV1 | undefined,
): Promise<Answer> {
  const signal = options?.signal;
  if (signal?.aborted === true) {
    throw cancelled();
  }

  const { promise, resolve, reject } = Promise.withResolvers<Answer>();
  const call = start();
  const onAbort = (): void => {
    call.cancel();
    reject(cancelled());
  };

  signal?.addEventListener('abort', onAbort, { once: true });
  call.then(
    (answer) => {
      signal?.removeEventListener('abort', onAbort);
      resolve(answer);
    },
    (error: unknown) => {
      signal?.removeEventListener('abort', onAbort);
      reject(error);
    },
  );
  return promise;
}

/**
 * Whether what a request names as whose it is (the request itself, its target or its two ends, the connections it lists) is of another plugin than the page's. Every other value of a request is the plugin's own words (a label may be called
 * `pluginID`) and says nothing of whose it is.
 */
const namesAnother = (plugin: string, request: Readonly<Record<string, unknown>>): boolean => {
  const { target, from, to, connections } = request;
  return [
    request,
    target,
    from,
    to,
    ...(Array.isArray(connections) ? (connections as unknown[]) : []),
  ].some(
    (value) =>
      typeof value === 'object' &&
      value !== null &&
      'pluginID' in value &&
      value.pluginID !== plugin,
  );
};

/** What the host says of a request that names another plugin, said here before anything is asked: neither the authority's answer nor its time may tell whether what was named exists. */
const refusal = (): Error =>
  Object.assign(new Error('A page reads only the connections of its own plugin.'), {
    code: 'INVALID_REQUEST',
    title: 'Invalid request',
  });

const isAnchor = (value: unknown): value is GraphAnchorV1 =>
  typeof value === 'object' && value !== null && 'anchor' in value;

/** A request whose targets are resources: what is left of a request of a page once every handle in it is opened. */
type Plain<Request> = {
  [Member in keyof Request]: Exclude<Request[Member], GraphHandleTargetV1 | GraphAnchorV1>;
};

/** The reads of a handle. */
export type GraphReads = Omit<GraphHostV1, 'show'>;

export function graphReadsOf(
  plugin: string,
  { reads, authority }: PageGraphSource,
  { subject, shown = () => true, weak = () => false }: Rooted,
  actions?: ActionStore,
): GraphReads {
  // The reads that name one resource are made with the authority that is current for its kind.
  const named = withCurrentAuthority<GraphHistoryReads>(
    {
      info: (request) => reads.info(plugin, request),
      neighbourhood: (request) => reads.neighbourhood(plugin, request),
      history: (request) => reads.history(plugin, request),
      changes: (request) => reads.changes(plugin, request),
      coverage: (request) => reads.coverage(plugin, request),
      actionRuns: (request) => reads.actionRuns(plugin, request),
      find: (request) => reads.find(plugin, request),
    },
    authority,
  );

  /** The one thing a view is told of the page's resource when it cannot be read: why would be the owner's to say. */
  const unreadable = (): Error =>
    Object.assign(new Error('The resource of this page cannot be read now.'), {
      code: 'UNAVAILABLE',
      title: 'Unavailable',
    });

  // The subject as it can be read now. The address the page has carries the authority of when it was saved, which a restart or a reconnect replaces, so its owner is asked for the current one; the
  // view is told nothing of that answer, nor of why there is none.
  const subjectNow = async (
    { pluginID, route, reference }: GraphTarget,
    options: GraphReadOptionsV1 | undefined,
  ): Promise<GraphTarget> => {
    try {
      const { target } = await ended(
        () => authority.resolve(pluginID, { route, type: reference!.address.type }),
        options,
      );
      return {
        pluginID,
        route,
        reference: {
          ...reference!,
          address: { ...reference!.address, authority: target.authority },
        },
      };
    } catch (error) {
      throw options?.signal?.aborted === true ? error : unreadable();
    }
  };

  // A target that names the handle of a row is the resource that the host says the handle names, to the plugin the row was given to. The page's resource is read from by `linked` alone.
  const resolved = async <Request>(
    request: Request,
    options: GraphReadOptionsV1 | undefined,
  ): Promise<Request> => {
    const opened = { ...(request as Record<string, unknown>) };
    for (const member of ['target', 'from', 'to']) {
      const value = opened[member];
      if (isAnchor(value)) {
        throw Object.assign(
          new Error('This read is not offered from a page’s subject: read what is linked to it.'),
          { code: 'INVALID_REQUEST', title: 'Invalid request' },
        );
      }

      const handle = (value as { readonly handle?: string } | undefined)?.handle;
      if (handle !== undefined) {
        const target = await ended(() => reads.open(plugin, handle), options);
        // A row of a type that another plugin lends opens for the person: the contributor's code reads nothing with it, and nothing is asked of its owner in the contributor's name.
        if (target.pluginID !== plugin) {
          throw refusal();
        }

        opened[member] = target;
      }
    }

    return opened as Request;
  };

  // Every read is refused here for another plugin, and then made.
  const own = async <Request, Answer>(
    asked: Request,
    start: (request: Plain<Request>) => Cancellable<Answer>,
    options: GraphReadOptionsV1 | undefined,
  ): Promise<Answer> => {
    if (namesAnother(plugin, asked as Record<string, unknown>)) {
      throw refusal();
    }

    const request = (await resolved(asked, options)) as Plain<Request>;
    return ended(() => start(request), options);
  };

  // What is linked to the resource of the page, for as long as the page shows it. The probable links are followed from it only where the person has them on.
  const fromSubject = async (
    { target: _anchor, ...asked }: GraphLinkedByHandleV1,
    options: GraphReadOptionsV1 | undefined,
  ) => {
    const gone = (): Error =>
      Object.assign(new Error('The page of this view is no longer shown.'), {
        code: 'UNAVAILABLE',
        title: 'Unavailable',
      });
    if (namesAnother(plugin, asked)) {
      throw refusal();
    }

    if (!subject || !shown()) {
      throw gone();
    }

    const target = await subjectNow(subject, options);
    if (!shown()) {
      throw gone();
    }

    const request = {
      ...asked,
      target,
      ...(asked.links === 'all' && !weak() ? { links: 'strong' as const } : {}),
    };
    try {
      return await ended(
        () => reads.linked(plugin, request as Plain<GraphLinkedByHandleV1>, target),
        options,
      );
    } catch (error) {
      // What is wrong with the request is the view's to read. Anything else is of the subject, which it is not told of.
      throw options?.signal?.aborted === true || parseAppError(error).code === 'INVALID_REQUEST'
        ? error
        : unreadable();
    }
  };

  // Each run with the title the window has for its action, once a read of the catalog that is under way has ended. The handle's own plugin names the catalogs, whatever the request says.
  const actionRuns: GraphReads['actionRuns'] = async (asked, options) => {
    let connection = '';
    let type = '';
    const page = await own(
      asked,
      (request) => {
        const { route, reference }: GraphTarget = request.target;
        connection = route.connection;
        type = reference?.address.type ?? '';
        return named.actionRuns(request);
      },
      options,
    );
    if (actions === undefined) {
      return page;
    }

    const loading = page.runs.some((run) => run.role === 'target' && !isHostActionID(run.actionID))
      ? actions.typeLoad(plugin, connection, type)
      : undefined;
    if (loading !== undefined) {
      /* oxlint-disable typescript/promise-function-async -- `ended` takes a promise with a `cancel` of its own, which an async function would wrap away */
      await ended(
        () =>
          Object.assign(
            loading.then(() => undefined),
            { cancel: () => undefined },
          ),
        options,
      );
      /* oxlint-enable typescript/promise-function-async */
    }

    return {
      ...page,
      runs: page.runs.map((run) => {
        const title = runTitle(actions, plugin, connection, type, run);
        return title === undefined ? run : { ...run, ...title };
      }),
    };
  };

  return {
    info: async (request, options) => own(request, (r) => named.info(r), options),
    neighbourhood: async (request, options) => own(request, (r) => named.neighbourhood(r), options),
    linked: async (request, options) =>
      isAnchor(request.target)
        ? fromSubject(request, options)
        : own(request, (r) => reads.linked(plugin, r), options),
    history: async (request, options) => own(request, (r) => named.history(r), options),
    changes: async (request, options) => own(request, (r) => named.changes(r), options),
    find: async (request, options) => own(request, (r) => named.find(r), options),
    path: async (request, options) => own(request, (r) => reads.path(plugin, r), options),
    diff: async (request, options) => own(request, (r) => reads.diff(plugin, r), options),
    explain: async (request, options) => own(request, (r) => reads.explain(plugin, r), options),
    dependents: async (request, options) =>
      own(request, (r) => reads.dependents(plugin, r), options),
    coverage: async (request, options) => own(request, (r) => named.coverage(r), options),
    catalog: async (request, options) => own(request, (r) => reads.catalog(plugin, r), options),
    actionRuns,
  };
}
