// The unavailable API group's side of the Pods cluster check (INV4, the demo's finding O2, plugin omniview-plugin-kubernetes#281): one aggregated API that cannot answer (metrics-server down is the usual one)
// must not keep a person out of a working cluster. Before #281 the plugin installed a `partial` catalog and the host refused the connection ("Connection admission requires complete discovered support."): the
// first Pods page of a fresh connection failed, and Retry worked. Now the connection starts, the catalog is complete for every group that answered, and the plugin names the groups that did not in the
// connection fact `kubernetes.unavailable_api_groups`.
// No process and no browser here (the recorder takes any page's events), so `unavailable.test.mjs` proves each failure mode without a cluster. The cluster and the page are `checkUnavailableGroup` in parity.mjs.
import { fileURLToPath } from 'node:url';

/** The made-up API group the check registers (unavailable-group.yaml): a Service with no endpoints behind an APIService. */
export const GROUP = 'inv4-unavailable.example.com';
export const VERSION = 'v1beta1';
export const GROUP_VERSION = `${GROUP}/${VERSION}`;
export const APISERVICE = `${VERSION}.${GROUP}`;
export const MANIFEST = fileURLToPath(new URL('./unavailable-group.yaml', import.meta.url));

/** The connection fact in which the plugin names the API group versions it could not read (plugin README, "Connection/server metadata"). It is absent while every group answers. */
export const FACT = 'kubernetes.unavailable_api_groups';

/** The reason the plugin gives it: a current server's aggregated discovery marks every broken APIService `Stale` (plugin docs, "When is the catalog partial?"); the cluster of the check is one. */
export const REASON = 'stale';

/** `kubectl get apiservice <name> -o jsonpath=...` that prints `<status>/<reason>` of the APIService's Available condition. */
export const AVAILABLE_JSONPATH =
  '{.status.conditions[?(@.type=="Available")].status}/{.status.conditions[?(@.type=="Available")].reason}';

/**
 * What the cluster must hold before the host connects: the APIService, Available=False because its Service has no endpoints. `printed` is what `AVAILABLE_JSONPATH` printed, or `undefined` when kubectl
 * found no such APIService. Returns the problems as readable lines; empty when the group is registered and cannot answer. What cannot be read is a problem, never a pass.
 */
export function compareAvailability(printed) {
  if (printed === undefined) {
    return [`the cluster has no APIService ${APISERVICE}`];
  }
  const text = String(printed).trim();
  if (text !== 'False/MissingEndpoints') {
    return [
      `the APIService ${APISERVICE} is not Available=False because of missing endpoints (its Available condition prints ${JSON.stringify(text)})`,
    ];
  }
  return [];
}

/** The calls of the host's signals service that open a session or end one (`_desktop_service.*` in ui-next/telemetry/bindingNames.gen.ts), by the number the page calls each with. */
const SIGNAL_METHODS = { 573237122: 'Open', 238981985: 'Watch', 3578989126: 'Close' };
export const SIGNAL_CLOSE = 3578989126;

/**
 * The signal session a call opens or closes, from the call's whole body: `{ method, session }`, with the `signal` of an `Open`, and `undefined` for any other call. `Close` is asked with the session; `Open` and `Watch` with the text of a request that
 * holds it (packages/omniviewdev-runtime/src/signals/session.ts).
 */
export function signalCall(posted) {
  try {
    const { methodID, args } = JSON.parse(posted).args;
    const method = SIGNAL_METHODS[methodID];
    if (method === undefined) {
      return undefined;
    }

    if (method === 'Close') {
      return { method, session: args[0] };
    }

    const { session, signal } = JSON.parse(args[0]);
    return signal === undefined ? { method, session } : { method, session, signal };
  } catch {
    return undefined;
  }
}

// The requests a page makes that the host refuses (status 400 or more), each with what was asked and what the host answered, in the way the seam check records them (ui-next/plugins/e2e/seam.check.mjs, `watchRequests`). It is attached to
// the page before the plugin's page is opened, so the first request of the first load is seen. The bodies are read in the background: `settled()` waits for them, and a check calls it before it closes the page.
//
// `settled()` also waits, by their answers, for the Closes that decide what a refused call of a signal session is (`refusedRequests`): one on its way, and the one the runtime sends once the call that opens the session has answered.
// `graceMs` only ends a wait for a Close that never comes; what was refused then stays refused.
export function recordRequests(page, { graceMs = 10_000 } = {}) {
  const failures = [];
  const closed = new Set();
  const closing = new Set();
  const bodies = [];
  let heard = () => undefined;
  const waits = () =>
    closing.size > 0 ||
    failures.some(({ call }) => call !== undefined && !closed.has(call.session));
  page.on('request', (request) => {
    if (signalCall(request.postData() ?? '')?.method === 'Close') {
      closing.add(request);
    }
  });
  page.on('requestfailed', (request) => {
    closing.delete(request);
    heard();
  });
  page.on('response', (response) => {
    const request = response.request();
    const call = signalCall(request.postData() ?? '');
    closing.delete(request);
    if (response.status() >= 400) {
      const failure = {
        status: response.status(),
        method: request.method(),
        path: new URL(response.url()).pathname,
        asked: String(request.postData() ?? '').slice(0, 400),
        call,
        answered: '',
      };
      failures.push(failure);
      bodies.push(
        response.text().then(
          (body) => {
            failure.answered = body.slice(0, 400);
          },
          () => undefined,
        ),
      );
    } else if (call?.method === 'Close') {
      closed.add(call.session);
    }
    heard();
  });
  // One deadline for the whole wait, however much arrives in it. A response that arrives while the bodies are read adds its own and may send another Close, so both are looked at again.
  const settled = async () => {
    let overdue = false;
    let backstop;
    const deadline = new Promise((resolve) => {
      backstop = setTimeout(() => {
        overdue = true;
        resolve();
      }, graceMs);
    });
    do {
      while (!overdue && waits()) {
        await Promise.race([
          deadline,
          new Promise((resolve) => {
            heard = resolve;
          }),
        ]);
      }
      await Promise.all(bodies.splice(0));
    } while (!overdue && (bodies.length > 0 || waits()));
    clearTimeout(backstop);
  };
  return { failures, closed, settled };
}

/**
 * The requests the page made that the host refused (status 400 or more), as readable lines. A call the page cancels hangs up on its own request (the Wails runtime patch,
 * `patches/@wailsio__runtime@3.1.0.patch`), so a 422 with code CANCELLED that arrives here is the host cancelling a call the page did not.
 *
 * ONE race is not a refusal. The runtime that leaves a signal session before the call that opens it has answered says Close at once and again after the answer, because either may come before there is a session
 * (packages/omniviewdev-runtime/src/signals/session.ts, `release`). By the order the host takes them in, one Close is answered NOT_FOUND, and so is the `Watch` or `Open` that the first Close overtook. So a session that
 * a Close ended may have ONE Close answered NOT_FOUND and ONE `Watch` or `Open` answered that the session was not found (that sentence: a resource that is not there is NOT_FOUND too). A session no Close ended has none excused.
 *   failures   { status, method, path, asked, call, answered } of each response of 400 or more; `call` is what `signalCall` says of the whole request
 *   closed     the signal sessions a Close of the page ended
 */
export function refusedRequests(failures, closed = new Set()) {
  const excused = new Set();
  return failures
    .filter(({ call, answered }) => {
      if (call === undefined || !closed.has(call.session)) {
        return true;
      }

      const ends = call.method === 'Close';
      const race = `${ends ? 'Close' : 'opening'} ${call.session}`;
      if (
        excused.has(race) ||
        !answered.includes(ends ? 'omniview:resource/not-found' : 'The session was not found.')
      ) {
        return true;
      }

      excused.add(race);
      return false;
    })
    .map(
      (failure) =>
        `${failure.method} ${failure.path} -> ${String(failure.status)}: asked ${failure.asked} | answered ${failure.answered}`,
    );
}

/** The fact's value as an object: the host hands it over as the JSON the plugin put there, an object, or (an older shape) the text of one. */
function factValue(entry) {
  if (typeof entry.value === 'string') {
    try {
      return JSON.parse(entry.value);
    } catch {
      return undefined;
    }
  }
  return entry.value;
}

/**
 * What the host's connection facts must say once the plugin has read a cluster with one unavailable group: the fact `kubernetes.unavailable_api_groups` is there, current, and names exactly the one group
 * version of the check, with the reason a current server gives, and counts it. `metadata` is what `ServiceWrapper.GetConnectionMetadata` returns for the connection (the host's envelope: `supported`,
 * `transportAvailable`, `snapshot.entries`). Returns the problems as readable lines; empty when the facts name the group. What cannot be read is a problem, never a pass.
 */
export function compareFacts(metadata) {
  if (metadata === null || typeof metadata !== 'object') {
    return ['the host returned no connection metadata'];
  }
  if (metadata.supported !== true) {
    return [
      'the host says the plugin does not support connection metadata, so no fact can be read',
    ];
  }
  const entries = metadata.snapshot?.entries;
  if (entries === null || typeof entries !== 'object') {
    return [
      `the host's connection metadata carries no facts (transportAvailable ${String(metadata.transportAvailable)})`,
    ];
  }
  const entry = entries[FACT];
  if (entry === undefined) {
    return [
      `the connection has no fact ${FACT}: the plugin named no unavailable group (the facts it has: ${Object.keys(entries).join(', ') || 'none'})`,
    ];
  }
  const problems = [];
  if (entry.state !== 'current') {
    problems.push(`the fact ${FACT} is "${String(entry.state)}", not current`);
  }
  const value = factValue(entry);
  if (value === null || typeof value !== 'object' || !Array.isArray(value.groups)) {
    problems.push(`the fact ${FACT} is not {count, groups}: ${JSON.stringify(entry.value)}`);
    return problems;
  }
  const named = value.groups.map(
    (group) => `${String(group?.groupVersion)} (${String(group?.reason)})`,
  );
  const wanted = `${GROUP_VERSION} (${REASON})`;
  if (named.length !== 1 || named[0] !== wanted) {
    problems.push(
      `the fact ${FACT} names ${named.length === 0 ? 'no group' : named.join(', ')}; the cluster's one unavailable group is ${wanted}`,
    );
  }
  if (value.count !== 1) {
    problems.push(
      `the fact ${FACT} counts ${JSON.stringify(value.count)} unavailable group versions; the cluster has 1`,
    );
  }
  return problems;
}
