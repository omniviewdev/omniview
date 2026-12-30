// The Overview's side of the Pods cluster check (HM3c, plugin PR #287): the page a connection opens on is the cluster Overview, and its numbers must say what kubectl alone says of the cluster. Needs attention is what the plugin's checks found
// (C6), and is held to the faults written in problems.mjs (`compareAttention`), never to kubectl and never to what the Problems tool answered. This file reads a snapshot of the
// page's DOM into a model, makes the expected model from kubectl's output, compares the two, and holds the rules of the page while it loads. Pure functions only (no process, no browser), so `overview.test.mjs` proves each
// failure mode without a cluster. The browser part is `checkOverview` and `readOverviewDom` in parity.mjs; kubectl is read there too.
//
// What the page is (the plugin's `ui/src/overview/`: model.ts, view.tsx, cells.tsx, assess.ts, facts.ts; the host's `ui-next/page/DetailPage.tsx` draws it): a tab of its own, which the press on the connection in the landing's table opens beside the
// landing's (#2699: a tab never changes its connection), titled Overview and on screen; one h1, the connection's NAME; the sidebar's Overview entry current; and up to three sections (the page draws no summary line: Needs attention and the Workloads table carry it), in this order:
//   attention  (`data-detail-section=attention`, always) a count beside the title when something is found, then one row for what one check says of one object: the check's title over `name · namespace`, its objects as the row's value. With
//              nothing found, one row that says `No findings`, which no row of Workloads beside it may contradict. The section keeps its height: a place that no row fills is drawn blank, which is no row.
//   workloads  a table of the kinds Pods, Deployments, StatefulSets, DaemonSets, Jobs and CronJobs: Status (`Needs attention`, `Healthy`, `Loading`), Total, Failing (`None failing`, `3`, `3+`, `Not checked`, a dash)
//   cluster    Kubernetes version, Nodes (`1 · 1 ready`), Namespaces, API server (the address without credentials or query)
// The expected Workloads and Cluster are made from kubectl and the kubeconfig and from no rule of the plugin: each kind fails by a rule written here, in the simple form (a Job whose Failed condition is True, a workload with fewer ready
// than wanted, a Pod by kubectl's own STATUS word), so the two agree only when the plugin's rules do.
import { LANDING_TAB } from './landing.mjs';
import { DERIVED_ID } from './lane.mjs';

export const OVERVIEW_TAB = 'Overview';

/** The kinds of the Workloads table, in its order. */
export const WORKLOAD_KINDS = [
  'Pods',
  'Deployments',
  'StatefulSets',
  'DaemonSets',
  'Jobs',
  'CronJobs',
];

/** The rows of the Cluster section, in its order. */
export const CLUSTER_LABELS = ['Kubernetes version', 'Nodes', 'Namespaces', 'API server'];

// The word for one object of each kind of the Workloads table.
const KIND = new Map([
  ['Pods', 'Pod'],
  ['Deployments', 'Deployment'],
  ['StatefulSets', 'StatefulSet'],
  ['DaemonSets', 'DaemonSet'],
  ['Jobs', 'Job'],
  ['CronJobs', 'CronJob'],
]);

/** The page groups digits as the platform does for English: `1,234`. */
const grouped = (value) => value.toLocaleString('en-US');
const numberOf = (digits) => Number(digits.replaceAll(',', ''));
const NUMBER = '(\\d{1,3}(?:,\\d{3})+|\\d+)';

// --- reading the page -------------------------------------------------------------------------------------------------------------------------------------------------

/**
 * A cell of the Workloads table as the page words it: `None failing`, a count (`25`, `1,234`), at least that many (`3+`), an estimate (`~11`), `Not checked`, the dash of a figure that is not known yet, and
 * `Not available` (a read that failed). Anything else is `other`, and is never taken for a number.
 */
export function readFigure(text) {
  if (text === 'None failing') return { text, kind: 'none' };
  if (text === 'Not checked') return { text, kind: 'notChecked' };
  if (text === 'Not available') return { text, kind: 'unavailable' };
  if (text === '—') return { text, kind: 'dash' };
  let found = new RegExp(`^${NUMBER}$`).exec(text);
  if (found !== null) return { text, kind: 'count', value: numberOf(found[1]) };
  found = new RegExp(`^${NUMBER}\\+$`).exec(text);
  if (found !== null) return { text, kind: 'atLeast', value: numberOf(found[1]) };
  found = new RegExp(`^~${NUMBER}$`).exec(text);
  if (found !== null) return { text, kind: 'estimate', value: numberOf(found[1]) };
  return { text, kind: 'other' };
}

/**
 * A snapshot of the page (`readOverviewDom` of parity.mjs) as a model:
 *   tabs        the strip's tabs: `{ title, name, selected }`            headings  the texts of the page's headings of level 1      current  the sidebar's current entries, by name
 *   attention   `{ count, rows }`, null when the page draws no such section; a row is `{ title, detail }`
 *   workloads   `[{ kind, status, total, failing }]` (the two figures through `readFigure`), null when the page draws no such section
 *   cluster     `[{ label, value, loading }]`, null when the page draws no such section                                           sections  the ids of the sections the page draws, in order
 * A page that draws no Overview (the plugin's landing, a list of Pods) is a page with no sections, never an Overview with nothing in it.
 */
export function readOverview(dom) {
  const section = (id) => dom.sections.find((candidate) => candidate.id === id);
  const attention = section('attention');
  const workloads = section('workloads');
  const cluster = section('cluster');
  const count =
    attention === undefined ? null : new RegExp(`^${NUMBER}$`).exec(attention.countText);
  return {
    tabs: dom.tabs,
    headings: dom.headings,
    current: dom.current,
    attention:
      attention === undefined
        ? null
        : {
            count: count === null ? null : numberOf(count[1]),
            rows: attention.rows
              .filter(([title]) => title !== '')
              .map(([title, detail = '']) => ({ title, detail })),
          },
    workloads:
      workloads === undefined
        ? null
        : workloads.rows.map(([kind, status, total, failing]) => ({
            kind,
            status,
            total: readFigure(total),
            failing: readFigure(failing),
          })),
    cluster:
      cluster === undefined
        ? null
        : cluster.rows.map(([label, value]) => ({
            label,
            value,
            loading: /\bLoading\b/.test(value),
          })),
    sections: dom.sections.map((candidate) => candidate.id),
  };
}

/** Whether a row of the Workloads table or of the Cluster section still says Loading. */
export function hasLoadingRow(read) {
  return (
    (read.workloads ?? []).some((entry) => entry.status === 'Loading') ||
    (read.cluster ?? []).some((entry) => entry.loading)
  );
}

/** Whether the page has settled: it draws the Workloads table and the Cluster section, and no row of either still says Loading. A page that draws no Overview never settles. */
export function isSettled(read) {
  return read.workloads !== null && read.cluster !== null && !hasLoadingRow(read);
}

// --- the expected page ------------------------------------------------------------------------------------------------------------------------------------------------

/** The server's version in three numbers, as the page says it (`v1.31.4-eks-aeac579` is `v1.31.4`); a version of another shape is said as it is. */
export function shortVersion(version) {
  return /^v?\d+\.\d+\.\d+/.exec(version)?.[0] ?? version;
}

/**
 * The address of the API server as the page says it: the kubeconfig's server without credentials, query and fragment (the plugin's `sanitizedMetadataEndpoint`), and nothing for an address that is not http or https.
 */
export function sanitizedServer(server) {
  let url;
  try {
    url = new URL(server);
  } catch {
    return undefined;
  }

  if ((url.protocol !== 'https:' && url.protocol !== 'http:') || url.host === '') {
    return undefined;
  }

  return `${url.protocol}//${url.host}${url.pathname.replace(/\/$/, '')}`;
}

// The STATUS words of `kubectl get pods` of a Pod that is failing; the Init: forms are decided below. `Unknown` is the word of a Pod whose node stopped reporting. A word that is in no list stops the check:
// a guess would let the page and the oracle agree on a wrong count (oracle.mjs, `quickFilterOf`).
const FAILING_WORDS = [
  'Error',
  'CrashLoopBackOff',
  'ImagePullBackOff',
  'ErrImagePull',
  'ErrImageNeverPull',
  'InvalidImageName',
  'CreateContainerConfigError',
  'CreateContainerError',
  'OOMKilled',
  'Failed',
  'Evicted',
  'NotReady',
  'RunContainerError',
  'ContainerCannotRun',
  'DeadlineExceeded',
  'Unknown',
];
// A Pod that only stays Pending is not failing, and nor is one that finished or is on its way.
const WELL_WORDS = [
  'Completed',
  'Succeeded',
  'Pending',
  'ContainerCreating',
  'PodInitializing',
  'Terminating',
];

/** Whether a row of `kubectl get pods -A --no-headers` (`{ status, ready }`) is a Pod that fails: by its STATUS word, or Running with a container that is not ready. */
function podFails({ status, ready }) {
  if (FAILING_WORDS.includes(status)) {
    return true;
  }

  if (status === 'Running') {
    const [have, want] = ready.split('/').map(Number);
    return have < want;
  }

  if (WELL_WORDS.includes(status) || /^Init:\d+\/\d+$/.test(status)) {
    return false;
  }

  if (status.startsWith('Init:')) {
    // An init container that failed takes the word of what follows `Init:`, and one the table has no word for fails (oracle.mjs, `quickFilterOf`).
    return !WELL_WORDS.includes(status.slice('Init:'.length));
  }

  throw new Error(
    `cannot classify the STATUS word ${JSON.stringify(status)}: read what the page's status table says and add it here`,
  );
}

const conditionIs = (object, type, status) =>
  (object.status?.conditions ?? []).some(
    (condition) => condition.type === type && condition.status === status,
  );
const idOf = ({ metadata }) =>
  metadata.namespace === undefined || metadata.namespace === ''
    ? metadata.name
    : `${metadata.namespace}/${metadata.name}`;

// What makes an object of a kind of the table fail, in the simple form: a Job whose Failed condition is True; a Deployment or a StatefulSet with fewer replicas ready than wanted (one when it says nothing); a DaemonSet with fewer ready
// than it wants on nodes. A CronJob fails by none.
const RULES = {
  Deployments: (object) => (object.status?.readyReplicas ?? 0) < (object.spec?.replicas ?? 1),
  StatefulSets: (object) => (object.status?.readyReplicas ?? 0) < (object.spec?.replicas ?? 1),
  DaemonSets: (object) =>
    object.status?.desiredNumberScheduled !== undefined &&
    (object.status.numberReady ?? 0) < object.status.desiredNumberScheduled,
  Jobs: (object) => conditionIs(object, 'Failed', 'True'),
};

/**
 * The page kubectl says. `pods` are the rows of `kubectl get pods -A --no-headers` (`parseKubectlTable`: `{ name: 'namespace/name', ready, status }`), `objects` the items of `kubectl get deployments,statefulsets,
 * daemonsets,jobs,cronjobs -A -o json` and of `kubectl get nodes,namespaces -o json` together (each has its `kind`), `version` the server's `gitVersion` (`kubectl version -o json`) and `server` the kubeconfig's server
 * for the context. Returns
 *   totals    how many objects of each kind of the Workloads table there are
 *   failing   for each kind of the table, the sorted ids (`namespace/name`) of the objects that fail
 *   cluster   the rows of the Cluster section, `[label, value]`
 */
export function expectedOverview({ pods, objects, version, server }) {
  const ofKind = (kind) => objects.filter((object) => object.kind === kind);
  const failing = Object.fromEntries(
    WORKLOAD_KINDS.map((label) => [
      label,
      label === 'Pods'
        ? pods.filter(podFails).map((pod) => pod.name)
        : ofKind(KIND.get(label))
            .filter((object) => RULES[label]?.(object) === true)
            .map(idOf),
    ]),
  );
  for (const ids of Object.values(failing)) {
    ids.sort();
  }

  const nodes = ofKind('Node');
  const address = sanitizedServer(server);
  if (address === undefined) {
    throw new Error(
      `the kubeconfig's server ${JSON.stringify(server)} is not an http or https address: the check cannot say what the API server row must read`,
    );
  }

  return {
    totals: Object.fromEntries(
      WORKLOAD_KINDS.map((label) => [
        label,
        label === 'Pods' ? pods.length : ofKind(KIND.get(label)).length,
      ]),
    ),
    failing,
    cluster: [
      ['Kubernetes version', shortVersion(version)],
      [
        'Nodes',
        `${grouped(nodes.length)} · ${grouped(nodes.filter((node) => conditionIs(node, 'Ready', 'True')).length)} ready`,
      ],
      ['Namespaces', grouped(ofKind('Namespace').length)],
      ['API server', address],
    ],
  };
}

// --- the page against kubectl -----------------------------------------------------------------------------------------------------------------------------------------

// The window: two tabs, the landing's as it was and after it the Overview's, on screen; one heading, the connection's NAME (`context`: what kubectl calls the current context) and never its ID; the sidebar's Overview entry,
// and no other, current.
function compareIdentity(read, { context, id }) {
  const problems = [];
  const { tabs, headings } = read;
  const [landing, overview] = tabs;
  if (!(
    tabs.length === 2 &&
    landing.title === LANDING_TAB &&
    !landing.selected &&
    overview.title === OVERVIEW_TAB &&
    overview.selected
  )) {
    problems.push(
      `tab: the window's tabs are [${tabs.map((tab) => `${JSON.stringify(tab.title)}${tab.selected ? ' on screen' : ''}`).join(', ')}], wanted two, ${JSON.stringify(LANDING_TAB)} and then ${JSON.stringify(OVERVIEW_TAB)} on screen: the connection opens in a tab of its own and the landing stays`,
    );
  }

  const name = JSON.stringify(context);
  if (context === undefined || context === '') {
    problems.push(
      'heading: kubectl has no current context, so the check cannot compare the heading',
    );
  } else if (headings.length === 0) {
    problems.push(
      `heading: the page has no heading of level 1, wanted one: the connection's name ${name}`,
    );
  } else if (headings.length > 1) {
    problems.push(
      `heading: the page has ${String(headings.length)} headings of level 1 (${headings.join(', ')}), wanted one: the connection's name ${name}`,
    );
  } else if (headings[0] === id && id !== context) {
    problems.push(
      `heading: the page's heading is the connection's ID (${id}), where a person reads its name ${name}`,
    );
  } else if (headings[0] !== context) {
    problems.push(
      `heading: the page's heading is ${JSON.stringify(headings[0])}, the connection's name is ${name} (the context kubectl calls current)${DERIVED_ID.test(headings[0]) ? '; the text is shaped like a derived ID (<slug>-<10 hex>)' : ''}`,
    );
  }

  if (!(read.current.length === 1 && read.current[0] === OVERVIEW_TAB)) {
    problems.push(
      `sidebar: the current entries are ${JSON.stringify(read.current)}, wanted only ${JSON.stringify(OVERVIEW_TAB)}`,
    );
  }

  return problems;
}

// The Workloads table: the six kinds in its order; for each, the Total is the number kubectl lists, the Status is Needs attention when an object of the kind fails, Healthy when there are some and none does and a dash when there is none, and
// the Failing figure is their number or None failing.
function compareWorkloads(workloads, expected) {
  const problems = [];
  const kinds = workloads.map((entry) => entry.kind);
  if (JSON.stringify(kinds) !== JSON.stringify(WORKLOAD_KINDS)) {
    problems.push(
      `workloads: the table has the kinds ${kinds.join(', ')}, wanted ${WORKLOAD_KINDS.join(', ')}`,
    );
  }

  for (const entry of workloads.filter((candidate) => WORKLOAD_KINDS.includes(candidate.kind))) {
    const { kind } = entry;
    const total = grouped(expected.totals[kind]);
    if (entry.total.text !== total) {
      problems.push(
        `total: ${kind}: the page says ${JSON.stringify(entry.total.text)}, kubectl lists ${total}`,
      );
    }

    const failing = expected.failing[kind].length;
    // None of a kind is not healthy: its row says no state, only the dash.
    const status = failing > 0 ? 'Needs attention' : expected.totals[kind] === 0 ? '—' : 'Healthy';
    const figure = failing > 0 ? grouped(failing) : 'None failing';
    if (entry.status !== status) {
      problems.push(
        `status: ${kind}: the page says ${JSON.stringify(entry.status)}, wanted ${JSON.stringify(status)} (kubectl lists ${String(failing)} failing)`,
      );
    }

    if (entry.failing.text !== figure) {
      problems.push(
        `failing: ${kind}: the page says ${JSON.stringify(entry.failing.text)}, wanted ${JSON.stringify(figure)} (kubectl lists ${String(failing)} failing)`,
      );
    }
  }

  return problems;
}

// The Cluster section: each row says what kubectl and the kubeconfig say, whole: a fact that is not current says when it was read and is not the same text.
function compareCluster(cluster, expected) {
  const problems = [];
  for (const [label, value] of expected.cluster) {
    const entry = cluster.find((candidate) => candidate.label === label);
    if (entry === undefined) {
      problems.push(`cluster: no row ${JSON.stringify(label)}`);
    } else if (entry.value !== value) {
      problems.push(
        `cluster: ${label}: the page says ${JSON.stringify(entry.value)}, kubectl lists ${JSON.stringify(value)}`,
      );
    }
  }

  return problems;
}

/**
 * Needs attention (the `attention` of a reading) against the faults the cluster holds (`FIXTURE_PROBLEMS` of problems.mjs, or none): each is one row, the check's title over `name · namespace`, the section counts them, and there is no
 * other row. With none, the one row says that there are no findings: a section that is still looking, or that did not check, does not. Returns readable lines, empty when it says so.
 */
export function compareAttention(attention, expected) {
  if (attention === null) {
    return ['attention: the page draws no Needs attention'];
  }

  const problems = [];
  const left = attention.rows.filter((row) => expected.length > 0 || row.title !== 'No findings');
  if (expected.length === 0 && left.length === attention.rows.length) {
    problems.push('attention: it does not say "No findings"');
  }

  for (const { title, name, namespace } of expected) {
    const detail = `${name} · ${namespace}`;
    const found = left.filter((row) => row.title === title && row.detail === detail);
    for (const row of found) {
      left.splice(left.indexOf(row), 1);
    }

    if (found.length === 0) {
      problems.push(`attention: missing: ${JSON.stringify(title)} of ${detail}`);
    } else if (found.length > 1) {
      problems.push(
        `attention: listed ${String(found.length)} times: ${JSON.stringify(title)} of ${detail}`,
      );
    }
  }

  problems.push(...left.map((row) => `attention: a row too many: ${row.title} (${row.detail})`));
  const count = expected.length === 0 ? null : expected.length;
  if (problems.length === 0 && attention.count !== count) {
    problems.push(
      `attention: the section counts ${String(attention.count)}, wanted ${String(count)}`,
    );
  }

  return problems;
}

/**
 * The page against kubectl, once it has settled: the problems as readable lines, each starting with the rule that found it (tab, heading, sidebar, sections, workloads, total, status, failing, cluster, and the two rules of a row of the
 * page in any frame, loading and healthy); empty when the page says what kubectl says. A page that draws no Overview fails the rules that see it and is never skipped. What needs attention is `compareAttention`'s.
 *   read       `readOverview` of a snapshot                  expected   `expectedOverview`                  context, id   the connection's NAME (the context kubectl calls current) and the ID the host lists for it
 */
export function compareOverview(read, expected, { context, id } = {}) {
  const problems = compareIdentity(read, { context, id });
  const wanted = ['attention', 'cluster', 'workloads'];
  // Pods by state and the recent warnings stand under these where they have something to say; nothing here is held to kubectl.
  const drawn = read.sections.filter(
    (section) => section !== 'pod-states' && section !== 'warnings',
  );
  if (JSON.stringify(drawn) !== JSON.stringify(wanted)) {
    problems.push(
      `sections: the page draws ${drawn.length === 0 ? 'no section' : drawn.join(', ')}, wanted ${wanted.join(', ')}`,
    );
  }

  if (read.workloads !== null) problems.push(...compareWorkloads(read.workloads, expected));
  if (read.attention?.rows.some((row) => row.title === 'No findings')) {
    problems.push(
      ...(read.workloads ?? [])
        .filter((entry) => entry.status === 'Needs attention')
        .map(
          (entry) => `attention: it says "No findings" beside ${entry.kind}, which need attention`,
        ),
    );
  }

  if (read.cluster !== null) problems.push(...compareCluster(read.cluster, expected));
  return [...problems, ...frameProblems(read)];
}

// --- the frames while it loads ----------------------------------------------------------------------------------------------------------------------------------------

/**
 * What the page may never say in any frame, from the press to the end: no fake zero. A row of the Workloads table that says Loading has read nothing whole, so its Failing figure is a dash or Not checked and never None failing
 * or a count; a row of the Cluster section that says Loading shows no number; and a row says Healthy only over None failing. Returns readable
 * lines, each starting with the rule (loading, healthy); empty when the frame breaks none.
 */
export function frameProblems(read) {
  const problems = [];
  for (const entry of read.workloads ?? []) {
    if (
      entry.status === 'Loading' &&
      entry.failing.kind !== 'dash' &&
      entry.failing.kind !== 'notChecked'
    ) {
      problems.push(
        `loading: ${entry.kind} says Loading and its Failing says ${JSON.stringify(entry.failing.text)}: a row that has not finished reads no zero`,
      );
    }

    if (entry.status === 'Healthy' && entry.failing.kind !== 'none') {
      problems.push(
        `healthy: ${entry.kind} says Healthy over ${JSON.stringify(entry.failing.text)}: a Healthy row says None failing`,
      );
    }
  }

  for (const entry of (read.cluster ?? []).filter(
    (candidate) => candidate.loading && /\d/.test(candidate.value),
  )) {
    problems.push(
      `loading: the Cluster row ${entry.label} says Loading and shows a number (${JSON.stringify(entry.value)})`,
    );
  }

  return problems;
}

/** How many of the frames the recorder kept show a row that is Loading: `frames` are `{ read, count }` (a reading and how many samples read exactly that); the distinct frames and the samples that read them. */
export function loadingFrames(frames) {
  const loading = frames.filter(({ read }) => hasLoadingRow(read));
  return {
    distinct: loading.length,
    samples: loading.reduce((total, { count }) => total + count, 0),
  };
}
