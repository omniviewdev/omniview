import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import {
  aggregate,
  analyze,
  analyzeStep,
  callsOf,
  clusterRequests,
  countBlinks,
  cpuSeconds,
  FLASH_MS,
  idNames,
  isBlank,
  median,
  methodOf,
  SETTLE_MS,
  signatures,
  symptoms,
  symptomTable,
  table,
} from './navigation.mjs';
import {
  first as firstObjects,
  objects,
  PROFILE,
  status as statuses,
} from './navigation.profile.mjs';

// The metrics of a navigation (navigation.mjs), each with a control that fakes the defect it counts: a recording that has it must say so, and the same recording without it must say zero (rule 28: a metric that is always zero, or never,
// proves nothing). Nothing here needs a browser or a cluster: the recordings are written by hand, in the shape `navigation.recorder.js` writes, and the recorder itself is run on a jsdom page below.

const PODS = 'Pods';
const DEPLOYMENTS = 'Deployments';
const COUNTS = { Pods: '25', Deployments: '7' };

// One record of the recorder: a change of what the page shows, from `t` ms on, lasting `n` animation frames.
const record = (t, n, changes = {}) => ({
  t,
  last: t,
  n,
  tab: 'Overview, kind-kind',
  slot: 't1',
  heading: DEPLOYMENTS,
  rows: 7,
  first: 'api',
  box: true,
  complete: true,
  skeleton: false,
  empty: false,
  error: false,
  stale: false,
  detail: false,
  chip: null,
  footer: null,
  pending: null,
  lead: '7 Deployments',
  counts: COUNTS,
  staged: false,
  ...changes,
});

// A step from the click at 1000 to the end 3000, on the Pods list, the Deployments' sidebar row pressed.
const step = (changes = {}) => ({
  n: 1,
  label: 'Deployments',
  on: 'click',
  expect: undefined,
  t0: 1000,
  t1: 3000,
  old: PODS,
  oldSlot: 't1',
  ...changes,
});
const recorded = (frames, calls = [], events = []) => ({ frames, calls, events });

// The page as a person wants it: the old page stays until the new one has its rows, then nothing moves. 1000 is the click.
const CLEAN = [
  record(900, 10, { heading: PODS, rows: 25, counts: COUNTS }),
  record(1000, 5, { heading: PODS, rows: 25 }),
  record(1083, 1, { heading: DEPLOYMENTS, rows: 7 }),
  record(1100, 100, { heading: DEPLOYMENTS, rows: 7, lead: '7 Deployments' }),
];

const analysed = (frames, changes, recording = {}) =>
  analyzeStep(step(changes), { ...recorded(frames), ...recording });

test('a clean navigation says zero for every defect and times its three moments', () => {
  const metrics = analysed(CLEAN);
  assert.equal(metrics.clicked, true);
  assert.equal(metrics.timeToTitle, 83);
  assert.equal(metrics.timeToRows, 83);
  assert.equal(metrics.timeToSettled, 100);
  assert.deepEqual(
    [
      metrics.blankFrames,
      metrics.skeletonFrames,
      metrics.skeletonEpisodes,
      metrics.skeletonFlashes,
      metrics.countBlinks,
      metrics.indicatorFlashes,
    ],
    [0, 0, 0, 0, 0, 0],
  );
  assert.equal(metrics.calls.total, 0);
});

test('holdFrames counts the frames after the click that still show the old heading', () => {
  assert.equal(analysed(CLEAN).holdFrames, 5);
  // control: the new page is there at the click's own frame, so nothing was held
  const none = [record(900, 10, { heading: PODS }), record(1000, 3, { heading: DEPLOYMENTS })];
  assert.equal(analysed(none).holdFrames, 0);
});

test('timeToTitle and timeToRows are the first frame with the new heading and the first with a row', () => {
  const frames = [
    record(900, 10, { heading: PODS }),
    record(1000, 1, { heading: PODS }),
    record(1040, 2, { heading: DEPLOYMENTS, rows: 0, skeleton: true }),
    record(1190, 3, { heading: DEPLOYMENTS, rows: 7 }),
  ];
  const metrics = analysed(frames);
  assert.equal(metrics.timeToTitle, 40);
  assert.equal(metrics.timeToRows, 190);
  // control: a page that never gets a row has a title and no rows
  const never = analysed([
    record(900, 10, { heading: PODS }),
    record(1000, 1, { heading: PODS }),
    record(1040, 2, { heading: DEPLOYMENTS, rows: 0, empty: true }),
  ]);
  assert.equal(never.timeToTitle, 40);
  assert.equal(never.timeToRows, null);
});

test("two pages of one heading in two tabs: the new page is the other tab's, and the old one held is counted", () => {
  const frames = [
    record(900, 10, { heading: PODS, slot: 't1' }),
    record(1000, 2, { heading: PODS, slot: 't1' }),
    record(1060, 1, { heading: PODS, slot: 't2', rows: 0 }),
    record(1100, 100, { heading: PODS, slot: 't2', rows: 25 }),
  ];
  const metrics = analysed(frames);
  assert.equal(metrics.holdFrames, 2);
  assert.equal(metrics.timeToTitle, 60);
  assert.equal(metrics.timeToRows, 100);
  assert.equal(metrics.blankFrames, 1);
  // control: the same heading in the same tab is the old page, not a new one
  assert.equal(
    analysed([frames[0], frames[1], record(1060, 1, { heading: PODS, slot: 't1', rows: 0 })])
      .timeToTitle,
    null,
  );
});

test('a step names the heading it ends on when the old heading is not enough', () => {
  const frames = [
    record(900, 1, { heading: PODS }),
    record(1000, 1, { heading: PODS }),
    record(1050, 1, { heading: 'Connecting' }),
    record(1300, 1, { heading: DEPLOYMENTS }),
  ];
  assert.equal(analysed(frames).timeToTitle, 50);
  assert.equal(analysed(frames, { expect: DEPLOYMENTS }).timeToTitle, 300);
});

test('timeToSettled is the last change, and null when the step ended before the page held still for 500 ms', () => {
  assert.equal(analysed(CLEAN).timeToSettled, 100);
  // control: a change 400 ms before the step ended has not settled
  assert.equal(
    analysed([...CLEAN, record(2700, 1, { lead: '7 Deployments loaded' })]).timeToSettled,
    null,
  );
  assert.equal(SETTLE_MS, 500);
  assert.equal(
    analysed([...CLEAN, record(2500, 1, { lead: '7 Deployments loaded' })]).timeToSettled,
    1500,
  );
});

test('blankFrames counts the frames after the new heading that have nothing a person can read', () => {
  const blank = [
    record(900, 10, { heading: PODS }),
    record(1000, 1, { heading: PODS }),
    record(1020, 4, { heading: DEPLOYMENTS, rows: 0 }),
    record(1090, 100, { heading: DEPLOYMENTS, rows: 7 }),
  ];
  assert.equal(analysed(blank).blankFrames, 4);
  // controls: a skeleton, an empty state, an error and a detail are content, and so is the old page held
  for (const content of [{ skeleton: true }, { empty: true }, { error: true }, { detail: true }]) {
    const shown = [
      blank[0],
      blank[1],
      record(1020, 4, { heading: DEPLOYMENTS, rows: 0, ...content }),
      blank[3],
    ];
    assert.equal(analysed(shown).blankFrames, 0, JSON.stringify(content));
  }

  assert.equal(
    analysed([blank[0], record(1000, 9, { heading: PODS, rows: 0 }), blank[3]]).blankFrames,
    0,
    'blank before the new heading is the hold, not a blank body',
  );
  assert.equal(
    isBlank(record(0, 1, { heading: null, rows: 0 })),
    false,
    'a page with no heading is not a page',
  );
});

test('skeletonFrames, skeletonEpisodes and skeletonFlashes count what is visible, in runs, and a run under 100 ms is a flash', () => {
  const frames = [
    record(900, 10, { heading: PODS }),
    record(1000, 1, { heading: PODS }),
    record(1010, 4, { heading: DEPLOYMENTS, rows: 0, skeleton: true }),
    record(1070, 2, { heading: DEPLOYMENTS, rows: 7 }),
    record(1500, 3, { heading: DEPLOYMENTS, rows: 7, skeleton: true }),
    record(1900, 3, { heading: DEPLOYMENTS, rows: 7 }),
  ];
  const metrics = analysed(frames);
  assert.equal(metrics.skeletonFrames, 7);
  assert.equal(metrics.skeletonEpisodes, 2);
  assert.equal(metrics.skeletonFlashes, 1, 'the run of 60 ms is a flash, the one of 400 ms is not');
  assert.equal(FLASH_MS, 100);
  // controls: a skeleton still there at the end of the step is not a flash, and one that was there at the click was not drawn by the step
  assert.equal(
    analysed([
      frames[0],
      frames[1],
      record(1010, 4, { heading: DEPLOYMENTS, rows: 0, skeleton: true }),
    ]).skeletonFlashes,
    0,
  );
  assert.equal(
    analysed([
      record(900, 3, { heading: PODS, skeleton: true }),
      record(1000, 1, { heading: PODS, skeleton: true }),
      record(1050, 2, { heading: DEPLOYMENTS, rows: 7 }),
    ]).skeletonFlashes,
    0,
  );
});

test('emptyFrames and errorFrames count the frames after the new heading that say so', () => {
  const frames = [
    record(900, 10, { heading: PODS }),
    record(1000, 1, { heading: PODS }),
    record(1020, 3, { heading: DEPLOYMENTS, rows: 0, empty: true }),
    record(1090, 2, { heading: DEPLOYMENTS, rows: 0, error: true }),
    record(1200, 50),
  ];
  const metrics = analysed(frames);
  assert.equal(metrics.emptyFrames, 3);
  assert.equal(metrics.errorFrames, 2);
  assert.deepEqual([analysed(CLEAN).emptyFrames, analysed(CLEAN).errorFrames], [0, 0]);
});

test('countBlinks is a number that goes to nothing and comes back, for a label', () => {
  const blink = (value) => [
    record(900, 1, { counts: COUNTS }),
    record(1000, 1, { counts: COUNTS }),
    record(1100, 5, { counts: { Pods: '25', Deployments: value } }),
    record(1500, 5, { counts: COUNTS }),
  ];
  const metrics = analysed(blink(''));
  assert.equal(metrics.countBlinks, 1);
  assert.deepEqual(metrics.countBlinksByLabel, { Deployments: 1 });
  // controls: a number that changes, a count that never had one, and a sidebar that is not on screen for a while are not blinks
  assert.equal(analysed(blink('8')).countBlinks, 0);
  assert.equal(
    analysed([
      record(900, 1, { counts: { Pods: '' } }),
      record(1000, 1, { counts: { Pods: '' } }),
      record(1100, 5, { counts: { Pods: '25' } }),
    ]).countBlinks,
    0,
  );
  assert.equal(
    analysed([record(900, 1), record(1000, 1), record(1100, 5, { counts: null }), record(1500, 5)])
      .countBlinks,
    0,
  );
  // a sidebar that was another plugin's at the click and comes back with blank counts blinks the counts it had before
  const away = [
    record(900, 1, { counts: COUNTS }),
    record(950, 1, { counts: null }),
    record(1000, 1, { counts: null }),
    record(1100, 3, { counts: { Pods: '', Deployments: '' } }),
    record(1300, 3, { counts: COUNTS }),
  ];
  assert.equal(analysed(away.slice(2), {}, { frames: away }).countBlinks, 2);
  // another plugin's sidebar between (its own labels, no Pods) says nothing of this one's: the counts of Pods are still those it had
  const other = [
    record(900, 1, { counts: COUNTS }),
    record(950, 1, { counts: { Things: '' } }),
    record(1000, 1, { counts: { Things: '' } }),
    record(1100, 3, { counts: { Pods: '', Deployments: '' } }),
    record(1300, 3, { counts: COUNTS }),
  ];
  assert.equal(analysed(other.slice(2), {}, { frames: other }).countBlinks, 2);
  // another plugin's sidebar at the click, then this one back with every number in its first frame (a sidebar that kept its counts): no label blinked
  const back = [
    record(900, 1, { counts: COUNTS }),
    record(950, 1, { counts: { Things: '~5' } }),
    record(1000, 1, { counts: { Things: '~5' } }),
    record(1100, 3, { counts: COUNTS }),
  ];
  assert.equal(analysed(back.slice(2), {}, { frames: back }).countBlinks, 0);
  // control: a sidebar that had no number before the click and shows blank counts and then numbers is the first draw, not a blink
  const first = [
    record(900, 1, { counts: null }),
    record(1000, 1, { counts: null }),
    away[3],
    away[4],
  ];
  assert.equal(analysed(first.slice(1), {}, { frames: first }).countBlinks, 0);
  // a row that is gone for a frame is nothing too
  assert.equal(
    countBlinks([record(900, 1), record(1000, 1, { counts: { Pods: '25' } }), record(1100, 1)])
      .total,
    1,
  );
});

test('indicatorFlashes counts a chip, a footer status or a pending text that was on screen under 100 ms', () => {
  for (const [kind, shown] of [
    ['chip', { chip: 'Loading' }],
    ['footer', { footer: 'Refreshing…' }],
    ['pending', { pending: 'Loading values…' }],
  ]) {
    const flash = [
      record(900, 5, { heading: PODS }),
      record(1000, 1, { heading: PODS }),
      record(1050, 4, { ...shown }),
      record(1110, 3, { heading: DEPLOYMENTS }),
      record(1900, 1, { heading: DEPLOYMENTS }),
    ];
    const metrics = analysed(flash);
    assert.equal(metrics.indicatorFlashes, 1, kind);
    assert.equal(metrics.indicatorFlashList[0].kind, kind);
    // controls: 150 ms is read, not a flash; one that is still on screen at the end is not over; one there at the click was not drawn by the step
    assert.equal(
      analysed([flash[0], flash[1], flash[2], record(1200, 3, { heading: DEPLOYMENTS }), flash[4]])
        .indicatorFlashes,
      0,
      `${kind} for 150 ms`,
    );
    assert.equal(
      analysed([flash[0], flash[1], flash[2]]).indicatorFlashes,
      0,
      `${kind} at the end`,
    );
    assert.equal(
      analysed([
        record(900, 5, { heading: PODS, ...shown }),
        record(1000, 1, { heading: PODS, ...shown }),
        record(1050, 4, { heading: PODS }),
        flash[4],
      ]).indicatorFlashes,
      0,
      `${kind} at the click`,
    );
  }
});

test('calls and events are those between the click and the settled page and 500 ms more, by method, with their bytes', () => {
  const names = { 11: 'resource/servicewrapper.Catalog' };
  const calls = [
    { t: 500, name: 'a/b/resource/servicewrapper.Catalog', reqBytes: 1, resBytes: 1 },
    { t: 1010, name: 'github.com/x/viewdata.Service.Open', reqBytes: 10, resBytes: 100 },
    { t: 1020, name: '#11', reqBytes: 20, resBytes: 200 },
    { t: 1030, name: '#11', reqBytes: 20, resBytes: 200 },
    { t: 1590, name: 'github.com/x/connection.Service.CheckConnection', reqBytes: 5, resBytes: 50 },
    { t: 1610, name: '#99', reqBytes: 1, resBytes: 1 },
  ];
  const events = [
    { t: 900, name: 'e', bytes: 9 },
    { t: 1100, name: 'e', bytes: 30 },
    { t: 1590, name: 'e', bytes: 70 },
    { t: 1700, name: 'e', bytes: 1000 },
  ];
  const metrics = analysed(CLEAN, {}, { calls, events });
  assert.equal(
    metrics.calls.total,
    4,
    "the call before the click and the one after settled + 500 ms are not the step's",
  );
  const named = analyzeStep(step(), recorded(CLEAN, calls, events), { names });
  assert.deepEqual(named.calls.byMethod, {
    'x/viewdata.Service.Open': 1,
    'resource/servicewrapper.Catalog': 2,
    'x/connection.Service.CheckConnection': 1,
  });
  assert.equal(named.calls.bytesIn, 550);
  assert.equal(named.calls.bytesOut, 55);
  assert.deepEqual(named.events, { count: 2, bytes: 100 });
  assert.equal(callsOf(named, 'Catalog'), 2);
  assert.equal(callsOf(named, 'viewdata.Service.Open'), 1);
  assert.equal(callsOf(named, 'CheckConnection'), 1);
  assert.equal(callsOf(named, 'ResolveTarget'), 0);
});

test('an id the page called is named from the generated bindings, and stays an id when it is not there', () => {
  const files = [
    {
      path: 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper.ts',
      text: 'x\nexport function Catalog(pluginID: string): $CancellablePromise<X> {\n    return $Call.ByID(42, pluginID).then(r => r);\n}\n\nexport function Enumerate(): $CancellablePromise<Y> {\n    return $Call.ByID(43);\n}\n',
    },
    {
      path: 'a/b/graph/servicewrapper.ts',
      text: 'export function Catalog(): P {\n return $Call.ByID(7).then(x => x);\n}',
    },
  ];
  const names = idNames(files);
  assert.deepEqual(names, {
    42: 'resource/servicewrapper.Catalog',
    43: 'resource/servicewrapper.Enumerate',
    7: 'graph/servicewrapper.Catalog',
  });
  assert.equal(methodOf('#42', names), 'resource/servicewrapper.Catalog');
  assert.equal(methodOf('#5', names), '#5');
  assert.equal(
    methodOf('github.com/x/y/resource/servicewrapper.Catalog'),
    'resource/servicewrapper.Catalog',
  );
});

test('a step the click never reached has no metrics, and a recording has one result for each step', () => {
  assert.deepEqual(analyzeStep({ n: 2, label: 'Lost', t0: null, t1: 5 }, recorded([])), {
    n: 2,
    label: 'Lost',
    clicked: false,
  });
  const results = analyze({
    ...recorded(CLEAN),
    steps: [step(), step({ n: 2, label: 'Again', t0: 1050 })],
  });
  assert.deepEqual(
    results.map((result) => result.label),
    ['Deployments', 'Again'],
  );
});

test('timeToComplete is the first frame with every row, and timeToBoxes the first with a checkbox', () => {
  const draw = (t, changes) =>
    record(t, 2, { heading: DEPLOYMENTS, rows: 3, box: true, complete: true, ...changes });
  const click = record(1000, 1, { heading: PODS });
  const metrics = analysed([
    click,
    draw(1050, { box: false, complete: false }),
    draw(1100, { complete: false }),
    draw(1400, { rows: 7 }),
  ]);
  assert.deepEqual(
    [metrics.timeToRows, metrics.timeToBoxes, metrics.timeToComplete],
    [50, 100, 400],
  );
  assert.equal(metrics.unboxedFrames, 2);
  // control: a list that never has every row has no such time, and the whole page that was left does not lend it one
  assert.equal(analysed([click, draw(1050, { complete: false })]).timeToComplete, null);
  assert.equal(analysed(CLEAN).unboxedFrames, 0);
});

test('staleRowFrames counts the rows of the page that was left under the title of the one that was opened', () => {
  const click = record(1000, 1, { heading: PODS, first: 'api-7d9c Running' });
  const wrong = [
    click,
    record(1050, 3, { first: 'api-7d9c Running' }),
    record(1100, 9, { first: 'api 2/2' }),
  ];
  assert.equal(analysed(wrong).staleRowFrames, 3);
  // control: the old rows under the old title are the page held on purpose
  assert.equal(
    analysed([
      click,
      record(1050, 3, { heading: PODS, first: 'api-7d9c Running' }),
      record(1100, 9, { first: 'api 2/2' }),
    ]).staleRowFrames,
    0,
  );
});

test('clusterRequests counts what the cluster was asked, a watch once, and leaves out kubectl', () => {
  const event = (verb, stage, userAgent = 'plugin/v1') =>
    JSON.stringify({ verb, stage, userAgent });
  const lines = [
    event('list', 'ResponseComplete'),
    event('watch', 'ResponseStarted'),
    event('watch', 'ResponseComplete'),
    event('get', 'ResponseComplete'),
    event('create', 'ResponseComplete'),
    event('list', 'ResponseComplete', 'kubectl/v1.34'),
  ];
  assert.deepEqual(clusterRequests(`${lines.join('\n')}\n`), {
    total: 4,
    list: 1,
    watch: 1,
    get: 1,
  });
  assert.deepEqual(clusterRequests(''), { total: 0, list: 0, watch: 0, get: 0 });
});

test('symptoms gives the median and the worst of each number, and a list that never loads is not a missing number', () => {
  const run = (timeToComplete) => ({
    clicked: true,
    timeToComplete,
    unboxedFrames: 0,
    staleRowFrames: 0,
    calls: { byMethod: {} },
    cluster: null,
  });
  const rows = symptoms(
    { S2: [{ label: '4: Nodes after 60 s', runs: [run(80), run(null), run(120)] }] },
    {
      S12: [
        { overviewMs: 1500, blankCounts: 2 },
        { overviewMs: 1700, blankCounts: 0 },
      ],
    },
  );
  const row = (name) => rows.find((candidate) => candidate.name === name);
  assert.deepEqual(row('click to every row, Nodes'), {
    symptom: '8 return after 60 s',
    name: 'click to every row, Nodes',
    unit: 'ms',
    median: 120,
    worst: Infinity,
    readings: 3,
  });
  assert.equal(row('counts blank 30 s after connecting').worst, 2);
  assert.equal(row("press to the Overview's Pods total").median, 1600);
  assert.equal(
    row('list requests in the first minute'),
    undefined,
    'without an audit log there is no number, and no zero',
  );
  assert.match(symptomTable(rows), /\| click to every row, Nodes \| ms \| 120 \| never \| 3 \|/);
});

test('the large cluster holds what the check asks of it, each object once, and a status for what has one', () => {
  const kindOf = (list, kind) => list.filter((item) => item.kind === kind).length;
  assert.equal(kindOf(firstObjects(), 'CustomResourceDefinition'), PROFILE.types);
  assert.deepEqual(
    [
      kindOf(objects(), 'Pod'),
      kindOf(objects(), 'Node'),
      kindOf(statuses(), 'Pod'),
      kindOf(statuses(), 'Node'),
    ],
    [PROFILE.pods, PROFILE.nodes, PROFILE.pods, PROFILE.nodes],
  );
  const keys = [...firstObjects(), ...objects()].map(
    (item) => `${item.kind}/${item.metadata.namespace ?? ''}/${item.metadata.name}`,
  );
  assert.equal(new Set(keys).size, keys.length);
  assert.equal(
    objects().some((item) => 'status' in item),
    false,
  );
});

test('aggregate takes the median of runs and the largest value, and passes over a run with no click', () => {
  const run = (blank, calls) => ({
    clicked: true,
    label: 'x',
    timeToTitle: 10,
    timeToRows: blank === 4 ? 90 : 20,
    timeToComplete: 40,
    timeToBoxes: null,
    timeToSettled: 30,
    unboxedFrames: 0,
    staleRowFrames: 0,
    cluster: { total: 6, list: 5, watch: 1, get: 0 },
    holdFrames: 0,
    blankFrames: blank,
    skeletonFrames: 0,
    skeletonEpisodes: 0,
    skeletonFlashes: 0,
    countBlinks: 0,
    indicatorFlashes: 0,
    calls: {
      total: calls,
      byMethod: { A: calls, 'backend/viewdata.Service.Open': 1 },
      bytesIn: 2048,
      bytesOut: 1,
    },
    events: { count: 1, bytes: 1024 },
  });
  const result = aggregate([run(0, 1), run(4, 3), run(2, 2), { clicked: false, label: 'x' }]);
  assert.equal(result.blankFrames, 2);
  assert.equal(result.blankFramesMax, 4);
  assert.equal(result.calls.total, 2);
  assert.deepEqual(result.calls.byMethod, { A: 2, 'backend/viewdata.Service.Open': 1 });
  assert.deepEqual(result.cluster, { total: 6, list: 5, watch: 1, get: 0 });
  assert.equal(median([3, 1, 2, null]), 2);
  assert.equal(median([]), null);
  assert.match(
    table([result]),
    /\| x \| 10 \| 20 \(90\) \| 40 \| - \| 30 \| 0 \| 2 \| 0 \| 0 \| 0\/0\/0 \| 0 \| 0 \| 2 \| 1 \| 3 \| 5\/1 \| 1 \|/,
  );
});

test('signatures names the root causes the baseline shows and those it does not', () => {
  const run = (changes = {}) => ({
    clicked: true,
    n: 1,
    countBlinks: 0,
    blankFrames: 0,
    skeletonFlashes: 0,
    indicatorFlashes: 0,
    indicatorFlashList: [],
    calls: { total: 0, byMethod: {} },
    ...changes,
  });
  const quiet = signatures({ S1: [{ label: 'a', runs: [run()] }] });
  assert.deepEqual(
    quiet.map((entry) => entry.shows),
    quiet.map(() => false),
  );
  const loud = signatures({
    S1: [
      {
        label: 'Deployments',
        runs: [
          run({
            countBlinks: 1,
            blankFrames: 3,
            indicatorFlashList: [{ kind: 'footer', text: 'Refreshing…', ms: 40 }],
            indicatorFlashes: 1,
          }),
        ],
      },
    ],
    S4: [
      {
        label: 'back',
        runs: [
          run({
            calls: {
              total: 2,
              byMethod: {
                'resource/servicewrapper.CheckConnection': 1,
                'resource/servicewrapper.Catalog': 1,
              },
            },
          }),
        ],
      },
    ],
  });
  const shown = Object.fromEntries(loud.map((entry) => [entry.cause, entry.shows]));
  assert.deepEqual(shown, {
    RC1: true,
    RC2: false,
    RC3: true,
    RC4: false,
    RC6: true,
    RC7: true,
    RC8: true,
  });
  assert.deepEqual(loud.find((entry) => entry.cause === 'RC3').evidence, ['S4 back (n=1)']);
});

test('cpuSeconds reads the time ps prints, in minutes, hours and days', () => {
  assert.equal(cpuSeconds('0:12.50'), 12.5);
  assert.equal(cpuSeconds('2:03.25'), 123.25);
  assert.equal(cpuSeconds('1:02:03'), 3723);
  assert.equal(cpuSeconds('2-00:00:01'), 172_801);
});

// The recorder, on a page of jsdom: it reads the page as the check's pages are written, and one step of it makes the metrics above.
const RECORDER = fileURLToPath(new URL('./navigation.recorder.js', import.meta.url));
const recorderSource = readFileSync(RECORDER, 'utf8');

function page(body) {
  const dom = new JSDOM(`<!doctype html><body>${body}</body>`, {
    runScripts: 'outside-only',
    pretendToBeVisual: true,
    url: 'http://127.0.0.1/',
  });
  const { window } = dom;
  // jsdom lays nothing out: a box is what the test says it is.
  window.Element.prototype.getClientRects = function boxes() {
    return this.closest('[hidden]') === null ? [{}] : [];
  };
  window.Element.prototype.getBoundingClientRect = function box() {
    return {
      width: 100,
      height: 20,
      top: 0,
      left: 0,
      right: 100,
      bottom: 20,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    };
  };
  window.fetch = async () => ({ status: 200, clone: () => ({ text: async () => 'ok' }) });
  window.eval(recorderSource);
  return window;
}

// Objects a jsdom page makes are of its own realm: deepEqual compares prototypes.
const plain = (value) => JSON.parse(JSON.stringify(value));
const SLOT = (inner, attributes = '') => `<div data-page-slot="" ${attributes}>${inner}</div>`;
const LIST = (heading, rows) =>
  `<h1>${heading}</h1><div data-ov-state="ready"><table><tbody>${rows.map((row) => `<tr><td>${row}</td></tr>`).join('')}</tbody></table><div data-ov-part="footer"><span data-ov-cluster="lead" role="status">${rows.length} ${heading}</span></div></div>`;
const frameOf = (window, markup) => {
  window.document.body.innerHTML = markup;
  return window.__flk.read();
};

test('the recorder reads the visible page slot, its heading and its rows, and not a hidden slot', () => {
  const window = page('');
  const read = frameOf(
    window,
    `${SLOT(LIST('Hidden', ['x']), 'hidden=""')}${SLOT(LIST('Pods', ['a', 'b']))}`,
  );
  assert.equal(read.heading, 'Pods');
  assert.equal(read.rows, 2);
  assert.equal(read.first, 'a');
  assert.equal(read.lead, '2 Pods');
  assert.equal(read.box, false);
  assert.equal(read.complete, true);
  assert.equal(frameOf(window, SLOT(LIST('Pods', ['<input type="checkbox">a']))).box, true);
  assert.equal(read.empty, false);
  assert.equal(read.counts, null, 'no sidebar on screen says nothing about counts');
  window.__flk.stop();
  window.close();
});

test('the recorder sees a skeleton only when a person can: drawn, visible and not transparent; and names empty, error, chip and footer', () => {
  const window = page('');
  const skeleton = (style) =>
    `<div role="status" aria-busy="true" aria-label="Loading Pods" style="${style}"></div>`;
  const draw = (inner) =>
    frameOf(window, SLOT(`<h1>Pods</h1><div data-ov-state="loading">${inner}</div>`));
  assert.equal(draw(skeleton('')).skeleton, true);
  assert.equal(
    draw(skeleton('opacity: 0')).skeleton,
    false,
    'the kit holds it at opacity 0 for 250 ms',
  );
  assert.equal(draw(skeleton('visibility: hidden')).skeleton, false);
  assert.equal(
    draw(`<div style="opacity: 0.02">${skeleton('')}</div>`).skeleton,
    false,
    'its parent is transparent',
  );
  assert.equal(
    draw('<span role="status" aria-label="Loading Pods"></span>').skeleton,
    false,
    'a status that is not busy is not a skeleton',
  );
  // a loading table: its placeholder rows are the skeleton once the kit has faded them in, and they are never data rows
  const placeholder = (style) =>
    `<table data-ov-loading=""><tbody aria-hidden="true" style="${style}"><tr data-ov-placeholder=""><td></td></tr></tbody></table>`;
  assert.equal(draw(placeholder('')).skeleton, true);
  assert.equal(draw(placeholder('')).rows, 0);
  assert.equal(
    draw(placeholder('opacity: 0')).skeleton,
    false,
    'the kit holds the rows at opacity 0 for 250 ms',
  );
  assert.equal(draw(placeholder('visibility: hidden')).skeleton, false);
  assert.equal(frameOf(window, SLOT('<h1>Pods</h1><div data-ov-state="empty"></div>')).empty, true);
  assert.equal(frameOf(window, SLOT('<h1>Pods</h1><div data-ov-state="error"></div>')).error, true);
  assert.equal(
    frameOf(
      window,
      SLOT(
        '<h1>Pods</h1><span data-ov-state-chip=""><span data-ov-role="progress">Loading</span></span>',
      ),
    ).chip,
    'Loading',
  );
  assert.equal(
    frameOf(
      window,
      SLOT(
        '<h1>Pods</h1><span data-ov-state-chip=""><span data-ov-role="success">Running</span></span>',
      ),
    ).chip,
    null,
    'a state is not a progress chip',
  );
  assert.equal(
    frameOf(
      window,
      SLOT(
        '<h1>Pods</h1><div data-ov-part="footer"><span data-ov-part="status" aria-busy="true">Refreshing…</span></div>',
      ),
    ).footer,
    'Refreshing…',
  );
  assert.equal(
    frameOf(
      window,
      SLOT(
        '<h1>Pods</h1><div data-ov-part="footer"><span data-ov-part="status">Updated just now</span></div>',
      ),
    ).footer,
    null,
    'a status that is not busy is not an indicator',
  );
  assert.equal(
    frameOf(window, `${SLOT('<h1>Pods</h1>')}<div data-page-slot="" inert=""></div>`).staged,
    true,
  );
  window.__flk.stop();
  window.close();
});

test("the recorder reads each sidebar row's count, the number drawn and not the words said for it", () => {
  const window = page('');
  const row = (label, count) =>
    `<li role="treeitem"><svg></svg><span data-ov-part="label">${label}</span><span data-ov-part="count" aria-hidden="true">${count}</span></li>`;
  const read = frameOf(
    window,
    `<ul role="tree">${row('Pods', '25')}${row('Deployments', '')}${row('Services', '~11')}</ul>${SLOT('<h1>Pods</h1>')}`,
  );
  assert.deepEqual(plain(read.counts), { Pods: '25', Deployments: '', Services: '~11' });
  window.__flk.stop();
  window.close();
});

test('one step: the recorder keeps the changes of the page and the click, and the metrics read from them', async () => {
  const window = page(SLOT(LIST(PODS, ['a', 'b'])));
  const flk = window.__flk;
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  await sleep(60);
  flk.step('Deployments');
  window.document.body.dispatchEvent(new window.MouseEvent('click', { bubbles: true }));
  window.document.body.innerHTML = SLOT(
    `<h1>${DEPLOYMENTS}</h1><div data-ov-state="loading"><div role="status" aria-busy="true" aria-label="Loading"></div></div>`,
  );
  await sleep(80);
  window.document.body.innerHTML = SLOT(LIST(DEPLOYMENTS, ['x', 'y', 'z']));
  await sleep(120);
  const ended = flk.endStep();
  const snapshot = flk.snapshot();
  flk.stop();
  window.close();
  assert.notEqual(ended.t0, null);
  assert.equal(ended.old, PODS);
  assert.equal(snapshot.frames[0].heading, PODS);
  const metrics = analyze(snapshot, { settleMs: 50 })[0];
  assert.equal(metrics.clicked, true);
  assert.ok(
    metrics.timeToTitle >= 0 && metrics.timeToRows > metrics.timeToTitle,
    JSON.stringify(metrics),
  );
  assert.ok(metrics.skeletonFrames > 0, 'the skeleton of the second page was seen');
  assert.equal(metrics.blankFrames, 0);
});

test('a press is time zero where the click comes after the page has changed (a tab selects on the press)', async () => {
  const window = page(SLOT(LIST(PODS, ['a', 'b'])));
  const flk = window.__flk;
  const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  await sleep(40);
  flk.step('Deployments');
  window.document.body.dispatchEvent(new window.MouseEvent('pointerdown', { bubbles: true }));
  window.document.body.innerHTML = SLOT(LIST(DEPLOYMENTS, ['x']));
  await sleep(60);
  window.document.body.dispatchEvent(new window.MouseEvent('click', { bubbles: true }));
  await sleep(40);
  const ended = flk.endStep();
  const snapshot = flk.snapshot();
  flk.stop();
  window.close();
  const first = snapshot.frames.find((frame) => frame.t >= ended.t0);
  assert.equal(
    first.heading,
    PODS,
    'the record at time zero holds the page as it was before the press',
  );
  assert.equal(
    snapshot.frames.some((frame) => frame.heading === DEPLOYMENTS && frame.t > ended.t0),
    true,
  );
});

test('a step that is never clicked has no time zero, and the transport spy counts the calls of a step', async () => {
  const window = page(SLOT(LIST(PODS, ['a'])));
  const flk = window.__flk;
  flk.step('Lost');
  assert.equal(flk.endStep().t0, null);
  flk.step('Calls', { on: 'now' });
  await window.fetch('http://127.0.0.1/wails/runtime', {
    method: 'POST',
    body: JSON.stringify({ object: 0, method: 0, args: { methodID: 42 } }),
  });
  await window.fetch('http://127.0.0.1/wails/runtime', {
    method: 'POST',
    body: JSON.stringify({
      object: 0,
      method: 0,
      args: { methodName: 'a/b/resource/servicewrapper.Catalog' },
    }),
  });
  await window.fetch('http://127.0.0.1/other', { method: 'POST', body: '{}' });
  const ended = flk.endStep();
  flk.stop();
  window.close();
  assert.notEqual(ended.t0, null);
  assert.deepEqual(plain(flk.calls.map((call) => call.name)), [
    '#42',
    'a/b/resource/servicewrapper.Catalog',
  ]);
  assert.equal(flk.calls[0].resBytes, 2);
});

test('the in-page script for the native profiling build carries the recorder as it is', () => {
  const wkperf = readFileSync(
    fileURLToPath(new URL('./navigation.wkperf.js', import.meta.url)),
    'utf8',
  );
  const start = wkperf.indexOf('// <flk-recorder>\n');
  const end = wkperf.indexOf('\n// </flk-recorder>');
  assert.ok(start >= 0 && end > start, 'the recorder sits between its two markers');
  assert.equal(wkperf.slice(start + '// <flk-recorder>\n'.length, end), recorderSource.trimEnd());
});
