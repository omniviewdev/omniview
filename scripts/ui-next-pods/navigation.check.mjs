// The navigation measurement: scenarios S1 to S15 driven with Playwright (Chromium) against the real Go host in server mode (`host.sh start`), the Kubernetes plugin installed from its archive and a real
// cluster, recorded by `navigation.recorder.js` (what a person sees, frame by frame, and every bridge call) and analysed by `navigation.mjs`. It writes the numbers to `--out <file>.json` (the recordings of every run next to it, in `<file>.recordings.json`)
// and prints a Markdown table for each scenario, one table of the eight symptoms and the root causes the numbers show. Not a test and not wired to CI (decision D8): `node scripts/ui-next-pods/navigation.check.mjs --scenarios all --out /tmp/flk/baseline.json`.
//
//   OMNIVIEW_CHECK_BASE_URL     http://127.0.0.1:<port> of the host under test
//   OMNIVIEW_CHECK_KUBECONFIG   the kubeconfig the host was started with. A second context named `flk-second` (the same cluster) is S4's second connection and S4 is skipped without it
//   OMNIVIEW_CHECK_FIXTURE_RAIL the accessible name of the rail entry of a second plugin (the seam's fixture plugin): S5 is skipped without it
//   OMNIVIEW_CHECK_PID_FILE     the host's pid file (host.sh writes `<work>/<name>/host.pid`): S11, S12 and S15 sample the host and its plugin processes; without it S11 samples the page only
//   OMNIVIEW_CHECK_PLUGIN       the plugin as its archive lays it out: the check then starts bin/Omniview-server itself, and again for each run of S12, which measures a first connection. S12 is skipped without it
//   OMNIVIEW_CHECK_AUDIT_LOG    the audit log of the cluster's API server: the requests of each step are counted from it
//
// Before a release, or to compare two builds, on a cluster of a real size (navigation.cluster.sh: 300 Pods, 60 Nodes, 60 custom resource types, no kubelet) and with a server that links the graph store, since without it the host holds
// no live list and every number is another app's:
//
//   scripts/ui-next-pods/navigation.cluster.sh start /tmp/ov-nav
//   OMNIVIEW_CHECK_BASE_URL=http://127.0.0.1:34300 OMNIVIEW_CHECK_KUBECONFIG=/tmp/ov-nav/kubeconfig OMNIVIEW_CHECK_AUDIT_LOG=/tmp/ov-nav/audit.log OMNIVIEW_CHECK_PLUGIN=<plugin> \
//     node scripts/ui-next-pods/navigation.check.mjs --scenarios symptoms --runs 3 --out /tmp/ov-nav/main.json
//   scripts/ui-next-pods/navigation.cluster.sh stop /tmp/ov-nav
//
//   --scenarios S1,S4 | all     which (default all); `symptoms` is S2, S10 and S12 to S15, the ones the table of symptoms reads
//   --runs 5                    runs of each scenario
//   --idle-scale 1              multiplies every idle (S2: 60 s, S3: 120 s, S11: 300 s, S12: 60 s, S13: 45 s), for a short try
//   --no-bodies                 does not read the size of each response (the clone it costs shows in the timings of a large reply)
//   --out file.json
//
// Every run opens its own window, from nothing saved (parity.mjs `openWindow`), the plugin's connection and the sidebar's groups opened, at 1440 x 900. The load of the machine is recorded in the file (rule 27): a number taken under load proves neither a budget held nor missed.
import { execFile, spawn } from 'node:child_process';
import {
  closeSync,
  openSync,
  readdirSync,
  readFileSync,
  readSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { parseArgs, promisify } from 'node:util';
import { fileURLToPath } from 'node:url';
import {
  aggregate,
  analyze,
  clusterRequests,
  cpuSeconds,
  idNames,
  signatures,
  symptoms,
  symptomTable,
  table,
} from './navigation.mjs';
import { kubectl, launchBrowser, openConnection, openFromLanding, openWindow } from './parity.mjs';

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));
const VIEWPORT = { width: 1440, height: 900 };
const GROUPS = ['Workloads', 'Config', 'Network', 'Storage', 'Access control', 'Custom resources'];
const SCENARIOS = [
  'S1',
  'S2',
  'S3',
  'S4',
  'S5',
  'S6',
  'S7',
  'S8',
  'S9',
  'S10',
  'S11',
  'S12',
  'S13',
  'S14',
  'S15',
];
const SYMPTOMS = ['S12', 'S2', 'S10', 'S13', 'S14', 'S15'];
const LANDING = 'Kubernetes';
const SECOND = 'flk-second';

const { values: options } = parseArgs({
  options: {
    scenarios: { type: 'string', default: 'all' },
    runs: { type: 'string', default: '5' },
    'idle-scale': { type: 'string', default: '1' },
    'no-bodies': { type: 'boolean', default: false },
    out: { type: 'string' },
    merge: { type: 'string' },
  },
});
const baseURL = process.env.OMNIVIEW_CHECK_BASE_URL;
const kubeconfig = process.env.OMNIVIEW_CHECK_KUBECONFIG;
if (options.out === undefined || (options.merge === undefined && (!baseURL || !kubeconfig))) {
  console.error(
    'usage: OMNIVIEW_CHECK_BASE_URL=... OMNIVIEW_CHECK_KUBECONFIG=... node navigation.check.mjs [--scenarios all|symptoms|S1,S2] [--runs 5] [--idle-scale 1] [--no-bodies] --out <file>.json',
  );
  console.error(
    '       node navigation.check.mjs --merge a.json,b.json --out <file>.json   (the runs of several files, with their recordings beside them, analysed again as one baseline)',
  );
  process.exit(2);
}

const wanted =
  options.scenarios === 'all'
    ? SCENARIOS
    : options.scenarios === 'symptoms'
      ? SYMPTOMS
      : options.scenarios.split(',').map((id) => id.trim());
const unknown = wanted.filter((id) => !SCENARIOS.includes(id));
if (unknown.length > 0) {
  console.error(`unknown scenarios: ${unknown.join(', ')}`);
  process.exit(2);
}

const runs = Number(options.runs);
const idleScale = Number(options['idle-scale']);
const recorderSource = readFileSync(path.join(here, 'navigation.recorder.js'), 'utf8');
const log = (message) => {
  console.error(`[${new Date().toISOString().slice(11, 19)}] ${message}`);
};

// The names of the generated bindings, so that a call by id is named in the numbers.
function bindingFiles(directory) {
  return readdirSync(directory, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && entry.name.endsWith('.ts'))
    .map((entry) => {
      const file = path.join(entry.parentPath, entry.name);
      return {
        path: path.relative(directory, file).split(path.sep).join('/'),
        text: readFileSync(file, 'utf8'),
      };
    });
}
const names = idNames(
  bindingFiles(path.resolve(here, '../../packages/omniviewdev-runtime/src/bindings')),
);

// ---- the host, its processes and the cluster ------------------------------------------------------------------------------------

const HOST_NAME = 'navigation';
const hostScript = path.join(here, 'host.sh');
const pluginDirectory = process.env.OMNIVIEW_CHECK_PLUGIN;
let pidFile = process.env.OMNIVIEW_CHECK_PID_FILE;

/** A host of its own, started from nothing: a second call stops the first. */
async function freshHost() {
  await run(hostScript, ['stop', HOST_NAME]);
  await run(hostScript, ['start', HOST_NAME, new URL(baseURL).port, kubeconfig, pluginDirectory]);
  const work = path.join(
    process.env.OMNIVIEW_E2E_WORK ?? path.join(process.env.RUNNER_TEMP ?? '/tmp', 'ui-next-pods'),
    HOST_NAME,
  );
  pidFile = path.join(work, 'host.pid');
  if (!/graph history is open/.test(readFileSync(path.join(work, 'host.log'), 'utf8'))) {
    log(
      'the server has no graph store linked: the host holds no live lists, and the numbers are not those of the app',
    );
  }
}

const auditLog = process.env.OMNIVIEW_CHECK_AUDIT_LOG;
const auditSize = () => (auditLog === undefined ? 0 : statSync(auditLog).size);

/** What the cluster was asked since the audit log was `from` bytes long, or null when there is no log to read. */
function askedSince(from) {
  if (auditLog === undefined) {
    return null;
  }

  const file = openSync(auditLog, 'r');
  try {
    const buffer = Buffer.alloc(statSync(auditLog).size - from);
    const read = readSync(file, buffer, 0, buffer.length, from);
    const text = buffer.subarray(0, read).toString();
    // The last line may still be on its way.
    return clusterRequests(text.slice(0, text.lastIndexOf('\n') + 1));
  } finally {
    closeSync(file);
  }
}

// ---- driving ------------------------------------------------------------------------------------------------------------------

const tree = (page) => page.getByRole('navigation', { name: 'Kubernetes resources' });
// A row is named by its kind and, once it is counted, its number: `Pods, 300`.
const kind = (page, name) =>
  tree(page).getByRole('treeitem', { name: new RegExp(`^${name}(?:,|$)`) });
const tab = (page, name) =>
  page.getByRole('tablist', { name: 'Open tabs' }).getByRole('tab', { name });
const NEW_TAB = { modifiers: ['Meta', 'Shift'] };

/** A window from nothing saved, on the connection's Overview with every group of the sidebar open, the recorder installed and the page quiet. */
async function freshWindow() {
  const page = await openWindow(browser, baseURL, { viewport: VIEWPORT });
  if (!(await openConnection(page, kubeconfig))) {
    throw new Error('the window has no row for the Kubernetes plugin');
  }

  await openGroups(page);

  // The first reads of the counts take a few seconds; the recording starts when they are in.
  await page.waitForTimeout(4000);
  await install(page);
  return page;
}

/** Opens every group of the resource sidebar. */
async function openGroups(page) {
  await tree(page)
    .getByRole('treeitem', { name: 'Workloads', exact: true })
    .waitFor({ timeout: 30_000 });
  for (const group of GROUPS) {
    const item = tree(page).getByRole('treeitem', { name: group, exact: true });
    if ((await item.getAttribute('aria-expanded')) !== 'true') {
      await item.click();
    }
  }
}

/** Puts off the consent sheet a first run draws over the window ten seconds in. The host remembers it, so no window after this one has it. */
const answerConsent = (page) =>
  page
    .getByRole('button', { name: 'Not now', exact: true })
    .click({ timeout: 12_000 })
    .catch(() => undefined);

async function install(page) {
  await page.evaluate(recorderSource);
  await page.evaluate((bodies) => {
    window.__flk.spy.bodies = bodies;
  }, !options['no-bodies']);
  await quiet(page);
}

async function quiet(page, ms = 800, maxMs = 20_000) {
  await page
    .waitForFunction((wait) => window.__flk.idleMs() >= wait, ms, {
      timeout: maxMs,
      polling: 'raf',
    })
    .catch(() => undefined);
}

/** Waits until the page a step opened says `key` (`rows`: a first row, `complete`: all it is going to show), so that a list which takes seconds is timed and not taken for a page that is quiet. */
async function shows(page, key, maxMs) {
  await page
    .waitForFunction((name) => window.__flk.opened(name), key, { timeout: maxMs, polling: 'raf' })
    .catch(() => undefined);
}

/**
 * One interaction: the recorder is armed (its time zero is the first click, or key, the page gets), `act` does it, and the step lasts `gapMs`, until the page has all it is going to show, and until it has shown the same thing for 600 ms (so that the page can be told settled: 500 ms).
 * With `until` the step lasts until the page it opened has a first row (`rows`) or all it is going to show (`complete`), for at most `maxMs`, and no longer than that: the next step comes at once. `until: 'gap'` ends it after
 * `gapMs`, whatever the page shows, and `still` does not wait for a page that says when it is whole (no page opens, or another plugin's does). Returns the step's label.
 */
async function step(
  page,
  label,
  act,
  { gapMs = 1500, on = 'click', expect, until = 'quiet', maxMs = 25_000 } = {},
) {
  const from = auditSize();
  await page.evaluate(
    ([name, how]) => {
      window.__flk.step(name, how);
    },
    [label, { on, expect }],
  );
  const started = Date.now();
  await act();
  if (until === 'rows' || until === 'complete') {
    await shows(page, until, maxMs);
  } else {
    const left = gapMs - (Date.now() - started);
    if (left > 0) {
      await page.waitForTimeout(left);
    }
  }

  if (until === 'quiet') {
    await shows(page, 'complete', maxMs);
  }

  if (until === 'quiet' || until === 'still') {
    await quiet(page, 600, 15_000);
  }

  await page.evaluate((cluster) => {
    const ended = window.__flk.endStep();
    if (ended !== null) {
      ended.cluster = cluster;
    }
  }, askedSince(from));
  return label;
}

const snapshot = (page) => page.evaluate(() => window.__flk.snapshot());
const pick = (items, count) => items.slice(0, count);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const idle = (seconds) => sleep(seconds * 1000 * idleScale);

// ---- scenarios: each opens its window(s), runs its steps and returns the recordings ---------------------------------------------

/** S1: one tab, sidebar clicks 1.5 s apart: RC1, RC2, RC5, RC6, RC8. */
async function s1() {
  const page = await freshWindow();
  const kinds = ['Pods', 'Deployments', 'ReplicaSets', 'Pods', 'Deployments'];
  for (const [index, name] of kinds.entries()) {
    await step(page, `${String(index + 1)}: ${name}`, () => kind(page, name).click());
  }

  return [await snapshot(page)];
}

/** S2: Pods and Nodes, a small list left on screen for 60 s, then both again: a return to a list whose data the host still holds, and RC4 (the linger). */
async function s2() {
  const page = await freshWindow();
  await step(page, '1: Pods', () => kind(page, 'Pods').click());
  await step(page, '2: Nodes', () => kind(page, 'Nodes').click());
  await step(page, '3: IngressClasses', () => kind(page, 'IngressClasses').click());
  await idle(60);
  await step(page, '4: Nodes after 60 s', () => kind(page, 'Nodes').click());
  await step(page, '5: Pods after 60 s', () => kind(page, 'Pods').click());
  return [await snapshot(page)];
}

/** S3: three tabs (Pods, Deployments, Overview) cycled twice 1 s apart, then idle 120 s on B and A: RC2 (hide) and RC4 (the cap). */
async function s3() {
  const page = await freshWindow();
  await kind(page, 'Pods').click();
  await page.waitForTimeout(1500);
  await kind(page, 'Deployments').click(NEW_TAB);
  await page.waitForTimeout(1500);
  await tree(page).getByRole('treeitem', { name: 'Overview', exact: true }).click(NEW_TAB);
  await page.waitForTimeout(2500);
  await quiet(page);
  const tabs = {
    A: tab(page, /^Pods, /),
    B: tab(page, /^Deployments, /),
    C: tab(page, /^Overview, /),
  };
  for (const [index, name] of ['A', 'B', 'C', 'A', 'B', 'C', 'A'].entries()) {
    await step(page, `${String(index + 1)}: tab ${name}`, () => tabs[name].click(), {
      gapMs: 1000,
    });
  }

  await step(page, '8: tab B', () => tabs.B.click(), { gapMs: 1000 });
  await idle(120);
  await step(page, '9: tab A after idle', () => tabs.A.click());
  return [await snapshot(page)];
}

/** Opens the second connection from the landing and its Pods list in a tab of its own, then goes to the first connection's Pods: tab A and tab B. */
async function twoConnections() {
  const page = await freshWindow();
  await kind(page, 'Pods').click();
  await page.waitForTimeout(1500);
  await tab(page, LANDING).click();
  await openFromLanding(page, SECOND);
  await openGroups(page);
  await page.waitForTimeout(3000);

  await kind(page, 'Pods').click();
  await page.waitForTimeout(2500);
  await quiet(page);
  return page;
}

/** S4: tab A (connection 1) and tab B (connection 2), Pods in each, three cycles: RC3 (the generation). */
async function s4() {
  const page = await twoConnections();
  const tabs = {
    A: tab(page, new RegExp(`^Pods, (?!${SECOND})`)),
    B: tab(page, new RegExp(`^Pods, ${SECOND}`)),
  };
  for (const [index, name] of ['A', 'B', 'A', 'B', 'A', 'B'].entries()) {
    await step(page, `${String(index + 1)}: tab ${name}`, () => tabs[name].click(), {
      gapMs: 1500,
    });
  }

  return [await snapshot(page)];
}

/**
 * S5: the Kubernetes tab (Pods) and a tab of a second plugin, back and forth: the rail changes with the tab, the sidebar of one plugin unmounts and the other's mounts: RC2 (reset), RC3, the sidebar's remount.
 * The second plugin's tab is the one its rail entry opens.
 */
async function s5() {
  const rail = process.env.OMNIVIEW_CHECK_FIXTURE_RAIL;
  if (!rail) {
    throw new Error('skipped: OMNIVIEW_CHECK_FIXTURE_RAIL names no second plugin');
  }

  const page = await freshWindow();
  await kind(page, 'Pods').click();
  await page.waitForTimeout(1500);
  await quiet(page);
  const known = new Set(
    await page
      .getByRole('tablist', { name: 'Open tabs' })
      .getByRole('tab')
      .evaluateAll((tabs) => tabs.map((element) => element.getAttribute('aria-label'))),
  );
  await page
    .locator('[data-shell-part=rail]')
    .getByRole('button', { name: rail, exact: true })
    .click();
  await page.waitForTimeout(2500);
  const opened = (
    await page
      .getByRole('tablist', { name: 'Open tabs' })
      .getByRole('tab')
      .evaluateAll((tabs) => tabs.map((element) => element.getAttribute('aria-label')))
  ).find((label) => !known.has(label));
  if (opened === undefined) {
    throw new Error(`the second plugin's entry opened no tab (${rail})`);
  }

  const tabs = { Kubernetes: tab(page, /^Pods, /), [rail]: tab(page, opened) };
  await quiet(page);
  for (const [index, name] of [
    'Kubernetes',
    rail,
    'Kubernetes',
    rail,
    'Kubernetes',
    rail,
  ].entries()) {
    await step(
      page,
      `${String(index + 1)}: tab ${name === rail ? 'second plugin' : name}`,
      () => tabs[name].click(),
      { gapMs: 1500, until: 'still' },
    );
  }

  return [await snapshot(page)];
}

const REST_KINDS = ['Services', 'ConfigMaps', 'Secrets', 'DaemonSets', 'StatefulSets'];

/** S6 and S6': a never-visited kind opened after the pointer rested on its row for 200 ms, and without the rest (the pair is the same kind in two windows). */
async function s6(index) {
  const name = REST_KINDS[index % REST_KINDS.length];
  const out = [];
  for (const rest of [true, false]) {
    const page = await freshWindow();
    const label = rest ? 'S6 rest 200 ms' : "S6' no rest";
    await step(
      page,
      label,
      async () => {
        const row = kind(page, name);
        if (rest) {
          await row.hover();
          await page.waitForTimeout(200);
        }

        await row.click();
      },
      { gapMs: 2000 },
    );
    out.push(await snapshot(page));
    await page.close();
  }

  return out;
}

/** S7: the pointer sweeps 20 rows of the sidebar at 40 ms and then at 120 ms a row, with no click: what a prefetch would cost. */
async function s7() {
  const page = await freshWindow();
  const rows = await tree(page)
    .getByRole('treeitem')
    .filter({ has: page.locator('[data-ov-part=count]') })
    .all();
  const boxes = [];
  for (const row of rows) {
    const box = await row.boundingBox();
    if (box !== null) {
      boxes.push(box);
    }
  }

  const sweep = async (list, ms) => {
    for (const box of list) {
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.waitForTimeout(ms);
    }
  };
  await step(page, 'S7 sweep 40 ms a row', () => sweep(pick(boxes, 20), 40), {
    on: 'now',
    gapMs: 2000,
    until: 'still',
  });
  await step(page, 'S7 sweep 120 ms a row', () => sweep(pick([...boxes].reverse(), 20), 120), {
    on: 'now',
    gapMs: 2000,
    until: 'still',
  });
  return [await snapshot(page)];
}

/** S8: the palette: ⌘K, `deploy`, the Deployments page row, 300 ms, Enter. */
async function s8() {
  const page = await freshWindow();
  await page.keyboard.press('Meta+k');
  await page.getByRole('combobox').waitFor({ timeout: 10_000 });
  await page.keyboard.type('deploy', { delay: 40 });
  const option = page.getByRole('option', { name: /^Page: Deployments/ });
  await option.waitFor({ timeout: 10_000 });
  if ((await option.getAttribute('aria-selected')) !== 'true') {
    await page.keyboard.press('ArrowDown');
  }

  await page.waitForTimeout(300);
  await step(page, 'S8 Enter on Deployments', () => page.keyboard.press('Enter'), {
    on: 'key',
    gapMs: 2000,
  });
  return [await snapshot(page)];
}

/** S9: a Pod's name rested on 200 ms and pressed (its detail page), then Back (the list again: warm). */
async function s9() {
  const page = await freshWindow();
  await kind(page, 'Pods').click();
  await page.waitForTimeout(2000);
  await quiet(page);
  const name = page.locator('[data-page-slot] [data-testid=pod-name]').first();
  await step(
    page,
    '1: Pod detail',
    async () => {
      await name.hover();
      await page.waitForTimeout(200);
      await name.click();
    },
    { gapMs: 2000 },
  );
  await step(
    page,
    '2: Back',
    () => page.getByRole('button', { name: 'Back', exact: true }).click(),
    { gapMs: 2000 },
  );
  return [await snapshot(page)];
}

/** S10: a cold small kind (IngressClasses: no object), the largest one (Pods), and, the moment its first rows are there, two more cold kinds in a row, in a window that has opened none of them. */
async function s10() {
  const page = await freshWindow();
  await step(page, '1: cold small, IngressClasses', () => kind(page, 'IngressClasses').click(), {
    gapMs: 2000,
  });
  await step(page, '2: cold large, Pods', () => kind(page, 'Pods').click(), { until: 'rows' });
  await step(page, '3: Services right after Pods', () => kind(page, 'Services').click(), {
    until: 'complete',
  });
  await step(page, '4: cold, ConfigMaps', () => kind(page, 'ConfigMaps').click(), { gapMs: 2000 });
  return [await snapshot(page)];
}

// ---- S11: the resource cost of lingering views ----------------------------------------------------------------------------------

const ps = async () => {
  const { stdout } = await run('ps', ['-A', '-o', 'pid=,ppid=,time=,rss=']);
  return stdout
    .trim()
    .split('\n')
    .map((line) => line.trim().split(/\s+/))
    .map(([pid, ppid, time, rss]) => ({
      pid: Number(pid),
      ppid: Number(ppid),
      seconds: linuxCpuSeconds(pid) ?? cpuSeconds(time),
      rssKb: Number(rss),
    }));
};

/** The CPU seconds of a process from /proc, in hundredths: `ps` on Linux prints whole seconds, too coarse for an interval of half a minute. Undefined where there is no /proc, or no such process any more. */
function linuxCpuSeconds(pid) {
  try {
    const stat = readFileSync(`/proc/${pid}/stat`, 'utf8');
    const fields = stat.slice(stat.lastIndexOf(')') + 2).split(' ');
    return (Number(fields[11]) + Number(fields[12])) / 100;
  } catch {
    return undefined;
  }
}

/** The CPU of the host and of its plugins from now on: the function returned gives each in percent of a core, or nothing when the host's pid is not known. */
async function hostCpu() {
  if (pidFile === undefined) {
    return async () => ({});
  }

  const host = Number(readFileSync(pidFile, 'utf8').trim());
  const read = async () => {
    const all = await ps();
    const seconds = (pids) =>
      all
        .filter((process) => pids.has(process.pid))
        .reduce((total, process) => total + process.seconds, 0);
    return {
      at: performance.now(),
      host: seconds(new Set([host])),
      plugin: seconds(descendants(all, host)),
    };
  };
  const first = await read();
  return async () => {
    const last = await read();
    const percent = (key) => ((last[key] - first[key]) / ((last.at - first.at) / 1000)) * 100;
    return {
      hostCpuPercent: percent('host'),
      pluginCpuPercent: percent('plugin'),
      cpuPercent: percent('host') + percent('plugin'),
    };
  };
}

function descendants(all, pid) {
  const found = new Set();
  const visit = (parent) => {
    for (const process of all.filter((candidate) => candidate.ppid === parent)) {
      found.add(process.pid);
      visit(process.pid);
    }
  };
  visit(pid);
  return found;
}

const CHURN_NAMESPACE = 'flk-churn';
const churnManifest = `apiVersion: v1
kind: Namespace
metadata: {name: ${CHURN_NAMESPACE}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: churn, namespace: ${CHURN_NAMESPACE}}
spec:
  replicas: 2
  selector: {matchLabels: {app: churn}}
  template:
    metadata: {labels: {app: churn}}
    spec:
      containers:
        - {name: pause, image: "registry.k8s.io/pause:3.10", imagePullPolicy: IfNotPresent}
`;

/** A rollout restart every 10 s of a two-Pod Deployment in a namespace of its own: the churn the plan's S11 runs under. Returns what stops it and removes the namespace. */
async function startChurn() {
  const apply = spawn('kubectl', ['--kubeconfig', kubeconfig, 'apply', '-f', '-'], {
    stdio: ['pipe', 'ignore', 'inherit'],
  });
  apply.stdin.end(churnManifest);
  await new Promise((resolve) => apply.on('close', resolve));
  const loop = spawn(
    'bash',
    [
      '-c',
      `while true; do kubectl --kubeconfig '${kubeconfig}' -n ${CHURN_NAMESPACE} rollout restart deployment/churn >/dev/null 2>&1; sleep 10; done`,
    ],
    { stdio: 'ignore' },
  );
  return async () => {
    loop.kill();
    await kubectl(kubeconfig, ['delete', 'namespace', CHURN_NAMESPACE, '--wait=false']).catch(
      () => undefined,
    );
  };
}

/** S11: eight kinds opened in tabs, Home, then idle under churn: the page's heap, the renderer's, the host's and the plugin's CPU, and the events a second. */
async function s11() {
  const page = await freshWindow();
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Performance.enable');
  const browserCdp = await browser.newBrowserCDPSession();
  const kinds = [
    'Pods',
    'Deployments',
    'ReplicaSets',
    'Services',
    'ConfigMaps',
    'Secrets',
    'DaemonSets',
    'StatefulSets',
  ];
  for (const [index, name] of kinds.entries()) {
    await kind(page, name).click(index === 0 ? undefined : NEW_TAB);
    await page.waitForTimeout(1200);
  }

  await tab(page, LANDING).click();
  await page.waitForTimeout(2000);
  const hostPid = pidFile ? Number(readFileSync(pidFile, 'utf8').trim()) : undefined;
  const stop = await startChurn();
  const seconds = 300 * idleScale;
  const heap = [];
  const rendererCpu = async () =>
    (await browserCdp.send('SystemInfo.getProcessInfo')).processInfo
      .filter((process) => process.type === 'renderer')
      .reduce((total, process) => total + process.cpuTime, 0);
  const heapMb = async () =>
    (await cdp.send('Performance.getMetrics')).metrics.find(
      (metric) => metric.name === 'JSHeapUsedSize',
    ).value / 1_048_576;
  const first = {
    wall: Date.now(),
    renderer: await rendererCpu(),
    processes: await ps(),
    events: await page.evaluate(() => window.__flk.events.length),
  };
  try {
    while (Date.now() - first.wall < seconds * 1000) {
      await sleep(Math.min(5000, Math.max(0, first.wall + seconds * 1000 - Date.now())));
      heap.push(await heapMb());
    }
  } finally {
    await stop();
  }

  const last = {
    wall: Date.now(),
    renderer: await rendererCpu(),
    processes: await ps(),
    events: await page.evaluate(() => window.__flk.events.length),
  };
  const wall = (last.wall - first.wall) / 1000;
  const cpuOf = (pids) => {
    const delta = (end, begin) =>
      [...pids].reduce(
        (total, pid) =>
          total +
          (end.find((process) => process.pid === pid)?.seconds ?? 0) -
          (begin.find((process) => process.pid === pid)?.seconds ?? 0),
        0,
      );
    return (delta(last.processes, first.processes) / wall) * 100;
  };
  const rssOf = (pids) =>
    [...pids].reduce(
      (total, pid) => total + (last.processes.find((process) => process.pid === pid)?.rssKb ?? 0),
      0,
    );
  const figures = {
    seconds: wall,
    webContentCpuPercent: ((last.renderer - first.renderer) / wall) * 100,
    jsHeapMaxMb: Math.max(...heap),
    jsHeapEndMb: heap.at(-1),
    eventsPerSecond: (last.events - first.events) / wall,
  };
  if (hostPid !== undefined) {
    const plugins = descendants(last.processes, hostPid);
    figures.hostCpuPercent = cpuOf(new Set([hostPid]));
    figures.pluginCpuPercent = cpuOf(plugins);
    figures.hostRssMb = rssOf(new Set([hostPid])) / 1024;
    figures.pluginRssMb = rssOf(plugins) / 1024;
  }

  return { recordings: [await snapshot(page)], figures };
}

// ---- S12 to S15: what a person met on a cluster of a real size ------------------------------------------------------------------

const PODS_ROW = /^Pods\D*\d/;

/** S12: a host that was just started, and the first connection: the time to the Overview's Pods total, the sidebar's counts that are still blank after 30 s, and what the first minute costs the cluster and the host. */
async function s12() {
  if (pluginDirectory === undefined) {
    throw new Error('skipped: OMNIVIEW_CHECK_PLUGIN names no plugin to start a host with');
  }

  await freshHost();
  const page = await openWindow(browser, baseURL, { viewport: VIEWPORT });
  const from = auditSize();
  const cpu = await hostCpu();
  const started = performance.now();
  if (!(await openConnection(page, kubeconfig))) {
    throw new Error('the window has no row for the Kubernetes plugin');
  }

  const overviewMs = await page
    .waitForFunction(
      (row) =>
        [...document.querySelectorAll('[data-page-slot] tr')].some((element) =>
          new RegExp(row).test(element.textContent.trim()),
        ),
      PODS_ROW.source,
      { timeout: 60_000, polling: 'raf' },
    )
    .then(
      () => performance.now() - started,
      () => null,
    );
  await answerConsent(page);
  await openGroups(page);
  await page.waitForTimeout(Math.max(0, started + 30_000 * idleScale - performance.now()));
  await page.evaluate(recorderSource);
  const counts = await page.evaluate(() => window.__flk.read().counts);
  const blank = Object.entries(counts ?? {})
    .filter(([, count]) => !/\d/.test(count))
    .map(([label]) => label);
  await page.waitForTimeout(Math.max(0, started + 60_000 * idleScale - performance.now()));
  const cluster = askedSince(from);
  return {
    recordings: [],
    figures: {
      overviewMs,
      counts: Object.keys(counts ?? {}).length,
      blankCounts: counts === null ? null : blank.length,
      blank,
      ...(cluster === null
        ? {}
        : { requests: cluster.total, lists: cluster.list, watches: cluster.watch }),
      ...(await cpu()),
    },
  };
}

/** S13: the Overview again after 3 s and after 45 s on a small list. */
async function s13() {
  const page = await freshWindow();
  for (const seconds of [3, 45]) {
    await step(page, `${String(seconds)} s: IngressClasses`, () =>
      kind(page, 'IngressClasses').click(),
    );
    await idle(seconds);
    await step(
      page,
      `Overview after ${String(seconds)} s`,
      () => tree(page).getByRole('treeitem', { name: 'Overview', exact: true }).click(),
      { gapMs: 6000 },
    );
  }

  return [await snapshot(page)];
}

const MANY = 40;

/** S14: 40 lists of 40 custom resource types, each opened the moment the one before has all it is going to show, and how many of them showed an error. */
async function s14() {
  const page = await freshWindow();
  const closed = tree(page).locator('[role=treeitem][aria-expanded=false]');
  while ((await closed.count()) > 0) {
    await closed.first().click();
  }

  const labels = await tree(page)
    .locator('[role=treeitem]:not([aria-expanded]) [data-ov-part=label]')
    .allTextContents();
  const lists = [...new Set(labels.filter((label) => /^Widget/.test(label)))].slice(0, MANY);
  if (lists.length < MANY) {
    throw new Error(
      `skipped: the cluster has ${String(lists.length)} of the ${String(MANY)} types of navigation.cluster.sh`,
    );
  }

  for (const name of lists) {
    await step(page, 'one of 40 lists', () => kind(page, name).click(), {
      until: 'complete',
      maxMs: 12_000,
    });
  }

  const recording = await snapshot(page);
  const failed = analyze(recording, { names }).filter((metrics) => metrics.errorFrames > 0);
  return { recordings: [recording], figures: { lists: lists.length, errors: failed.length } };
}

/** S15: 30 moves between six lists, three every two seconds: what moderately quick navigation costs the host and its plugins. */
async function s15() {
  const page = await freshWindow();
  const kinds = ['Pods', 'Nodes', 'Deployments', 'ConfigMaps', 'Services', 'ReplicaSets'];
  const cpu = await hostCpu();
  for (let index = 0; index < 30; index += 1) {
    const name = kinds[index % kinds.length];
    await step(page, name, () => kind(page, name).click(), { until: 'gap', gapMs: 650 });
  }

  return { recordings: [await snapshot(page)], figures: await cpu() };
}

const DRIVERS = {
  S1: s1,
  S2: s2,
  S3: s3,
  S4: s4,
  S5: s5,
  S6: s6,
  S7: s7,
  S8: s8,
  S9: s9,
  S10: s10,
  S11: s11,
  S12: s12,
  S13: s13,
  S14: s14,
  S15: s15,
};

// ---- running ---------------------------------------------------------------------------------------------------------------------

let browser;
const results = {};
const recordings = {};

/** The steps of a scenario's recordings, each label's runs and their aggregate. */
function stepsOf(list) {
  const byLabel = new Map();
  for (const recording of list) {
    for (const metrics of analyze(recording, { names })) {
      byLabel.set(metrics.label, [...(byLabel.get(metrics.label) ?? []), metrics]);
    }
  }

  return [...byLabel.entries()].map(([label, runsOfLabel]) => ({
    label,
    runs: runsOfLabel,
    aggregate: aggregate(runsOfLabel),
  }));
}

async function runScenario(id) {
  const result = { runs, errors: [], steps: [] };
  recordings[id] = [];
  for (let index = 0; index < runs; index += 1) {
    log(`${id} run ${String(index + 1)} of ${String(runs)}`);
    try {
      const driven = await DRIVERS[id](index);
      const list = Array.isArray(driven) ? driven : driven.recordings;
      if (!Array.isArray(driven)) {
        (result.figures ??= []).push(driven.figures);
      }

      recordings[id].push(...list);
    } catch (error) {
      // The first line says what failed; the rest of a Playwright error is its log of every try.
      const [message] = (error instanceof Error ? error.message : String(error)).split('\n');
      log(`${id} run ${String(index + 1)} failed: ${message}`);
      result.errors.push(message);
      if (message.startsWith('skipped')) {
        break;
      }
    } finally {
      for (const page of browser.contexts().flatMap((context) => context.pages())) {
        await page.close().catch(() => undefined);
      }
    }
  }

  result.steps = stepsOf(recordings[id]);
  return result;
}

let meta;
if (options.merge === undefined) {
  const { stdout: uptime } = await run('uptime');
  meta = {
    date: new Date().toISOString(),
    uptime: uptime.trim(),
    cpus: os.cpus().length,
    baseURL,
    runs,
    idleScale,
    bodies: !options['no-bodies'],
    viewport: VIEWPORT,
    scenarios: wanted,
  };
  try {
    meta.cluster = {
      version: JSON.parse(await kubectl(kubeconfig, ['version', '-o', 'json'])).serverVersion
        ?.gitVersion,
      pods: (await kubectl(kubeconfig, ['get', 'pods', '-A', '--no-headers'])).trim().split('\n')
        .length,
    };
  } catch (error) {
    meta.cluster = { error: String(error) };
  }

  browser = await launchBrowser();
  try {
    // S12 starts a host itself, for each of its runs, and what comes after it runs on its last one.
    if (wanted[0] !== 'S12' || pluginDirectory === undefined) {
      if (pluginDirectory !== undefined) {
        await freshHost();
      }

      const page = await openWindow(browser, baseURL, { viewport: VIEWPORT });
      await answerConsent(page);
      await page.close();
    }

    for (const id of wanted) {
      results[id] = await runScenario(id);
      writeFileSync(options.out, JSON.stringify({ meta, scenarios: results }, null, 2));
      writeFileSync(options.out.replace(/\.json$/, '.recordings.json'), JSON.stringify(recordings));
    }
  } finally {
    await browser.close();
    if (pluginDirectory !== undefined) {
      await run(hostScript, ['stop', HOST_NAME]);
    }
  }
} else {
  // The runs of several invocations (a scenario that idles for minutes is run apart from the rest, and paired runs alternate two hosts one run at a time), analysed again with the analysis as it is now: the runs of a scenario that
  // several files hold are added up.
  const metas = [];
  for (const file of options.merge.split(',')) {
    const from = JSON.parse(readFileSync(file, 'utf8'));
    const recorded = JSON.parse(readFileSync(file.replace(/\.json$/, '.recordings.json'), 'utf8'));
    metas.push(from.meta);
    for (const [id, scenario] of Object.entries(from.scenarios)) {
      const before = results[id];
      recordings[id] = [...(recordings[id] ?? []), ...(recorded[id] ?? [])];
      const figures = [...(before?.figures ?? []), ...(scenario.figures ?? [])];
      results[id] = {
        runs: (before?.runs ?? 0) + scenario.runs,
        errors: [...(before?.errors ?? []), ...scenario.errors],
        ...(figures.length === 0 ? {} : { figures }),
      };
    }
  }

  for (const [id, result] of Object.entries(results)) {
    result.steps = stepsOf(recordings[id]);
  }

  meta = {
    ...metas[0],
    date: new Date().toISOString(),
    uptime: metas.map((entry) => entry.uptime).join(' | '),
    merged: metas.map((entry) => ({
      date: entry.date,
      runs: entry.runs,
      idleScale: entry.idleScale,
      scenarios: entry.scenarios,
      uptime: entry.uptime,
    })),
    scenarios: Object.keys(results),
  };
  writeFileSync(options.out.replace(/\.json$/, '.recordings.json'), JSON.stringify(recordings));
}

const shown = Object.fromEntries(Object.entries(results).map(([id, result]) => [id, result.steps]));
const found = signatures(shown);
const symptomRows = symptoms(
  shown,
  Object.fromEntries(Object.entries(results).map(([id, result]) => [id, result.figures ?? []])),
);
writeFileSync(
  options.out,
  JSON.stringify({ meta, scenarios: results, symptoms: symptomRows, signatures: found }, null, 2),
);

console.log(`uptime: ${meta.uptime}\n`);
for (const [id, result] of Object.entries(results)) {
  console.log(
    `### ${id}${result.errors.length > 0 ? ` (${String(result.errors.length)} failed: ${[...new Set(result.errors)].join('; ')})` : ''}\n`,
  );
  if (result.steps.length > 0) {
    console.log(`${table(result.steps.map((entry) => entry.aggregate))}\n`);
    const calls = result.steps.map(
      (entry) =>
        `${entry.label}: ${
          Object.entries(entry.aggregate.calls.byMethod)
            .filter(([, count]) => count > 0)
            .map(([name, count]) => `${name.replace(/^.*\//, '')} ${String(count)}`)
            .join(', ') || 'none'
        }`,
    );
    console.log(`calls (median) ${calls.join(' | ')}\n`);
  }

  if (result.figures) {
    console.log(`resources: ${JSON.stringify(result.figures)}\n`);
  }
}

if (symptomRows.length > 0) {
  console.log(`### The eight symptoms\n\n${symptomTable(symptomRows)}\n`);
}

console.log('### Root causes the numbers show\n');
for (const entry of found) {
  console.log(
    `- ${entry.cause}: ${entry.shows ? 'SHOWS' : 'does not show'}: ${entry.description}${entry.evidence.length > 0 ? ` (${entry.evidence.join('; ')})` : ''}`,
  );
}
