// The measurement of the navigation scenarios on the native profiling build (docs/development-wkperf.md): the recorder and the scenarios as the body of an async function, for `wkperf record --script` or evalpage.mjs of the PERF-list dev tools
// (`node evalpage.mjs <endpoint-file> navigation.wkperf.js`), run in the page. Dev tool, never part of the product. The recorder below is navigation.recorder.js as it is (navigation.test.mjs holds the two equal).
// <flk-recorder>
// Dev tool, never part of the product (navigation.mjs analyses what this records). Plain browser JavaScript that defines `window.__flk`:
// it is added to a page as a script (`page.addInitScript`, `page.evaluate`) or embedded in an in-page script (`navigation.wkperf.js`), so it names nothing outside the page and imports nothing.
//
// What it records, on the page's own clock (`performance.now()`):
//   frames   the page as a person sees it, one reading for each animation frame, run-length encoded: a record is kept only when its reading differs from the one before (or at the click of a step),
//            with `n`, how many animation frames it lasted. The reading (`readFrame`): the visible page slot and its h1, the rows in it, whether a skeleton is visible (a busy status with
//            `visibility: visible` and `opacity > 0.05`, which is what a person sees: the kit holds one hidden for 250 ms), the empty, error and stale marks, the header's progress chip, the footer's busy
//            status, the pending text, every sidebar row's count, whether a staged page is on screen, whether the first row has its checkbox, and whether the page has all it is going to show: every row
//            of a list (its footer gives the whole count), an empty or an error state, or a detail.
//   calls    every POST to `/wails/runtime`: the method (a name, or the id of a generated binding), request and response bytes, time to the response.
//   events   every Wails event the host dispatches into the page: name and bytes.
//   steps    `step(label)` ... `endStep()` bracket one interaction; its time zero is the first click (or key) the page receives after `step`, taken in the capture phase before the application sees it.
// With `window.__omniviewWKPerf` present (the native profiling build, docs/development-wkperf.md) it also marks the step on the profiler's timeline: `flk.<n>.<label>.click|title|rows|settled` and
// `flk.<n>.summary` with numbers.
(() => {
  if (window.__flk !== undefined) {
    return;
  }

  const SETTLE_MS = 500;
  const norm = (text) => (text ?? '').replace(/\s+/g, ' ').trim();
  const visible = (element) => element.getClientRects().length > 0;
  const probe = () => window.__omniviewWKPerf;
  // The recorder accepts only stage names of letters, digits, dots and underscores; a step label carries spaces and colons.
  const mark = (stage, detail) => {
    const recorder = probe();
    if (recorder !== undefined && typeof recorder.mark === 'function') {
      recorder.mark(stage.replace(/[^A-Za-z0-9.]/g, '_'), detail);
    }
  };

  // Whether a person can see this busy status: it is drawn (a box), it is not hidden by `visibility`, and it and its parents up to the slot are not (almost) transparent.
  const seen = (element, slot) => {
    const box = element.getBoundingClientRect();
    if (box.width <= 4 || box.height <= 4 || getComputedStyle(element).visibility !== 'visible') {
      return false;
    }

    let opacity = 1;
    for (let at = element; at !== null && at !== slot.parentElement; at = at.parentElement) {
      opacity *= Number(getComputedStyle(at).opacity);
    }

    return opacity > 0.05;
  };

  // A footer that counts every row reads `300 Pods`; one that is not there yet reads `120 Pods loaded` or `120 of 300 Pods`.
  const countsAll = (text, rows) =>
    /^[\d,]+ /.test(text) && !/\b(?:loaded|of)\b/.test(text) && (rows > 0 || text.startsWith('0 '));

  const readFrame = () => {
    const slot = [...document.querySelectorAll('[data-page-slot]')].find(visible) ?? null;
    const heading = slot === null ? null : norm(slot.querySelector('h1')?.textContent) || null;
    // A table that loads draws placeholder rows (`tbody[aria-hidden]`, `tr[data-ov-placeholder]`): they are the skeleton, not data.
    const dataRows =
      slot === null
        ? []
        : [...slot.querySelectorAll('tbody tr, [data-ov-part=list-row]')].filter(
            (row) => row.closest('[aria-busy=true], [aria-hidden=true]') === null,
          );
    const root = slot?.querySelector('[data-ov-state]') ?? null;
    const state = root?.getAttribute('data-ov-state') ?? null;
    const alert = slot === null ? false : [...slot.querySelectorAll('[role=alert]')].some(visible);
    const chip = slot?.querySelector('[data-ov-state-chip] [data-ov-role=progress]') ?? null;
    const footer =
      slot?.querySelector('[data-ov-part=footer] [data-ov-part=status][aria-busy=true]') ?? null;
    const pending =
      slot === null
        ? null
        : ([...slot.querySelectorAll('[data-ov-pending]')].find(visible) ?? null);
    const lead = slot?.querySelector('[data-ov-part=footer] [data-ov-cluster=lead]') ?? null;
    const rows = [...document.querySelectorAll('[role=tree] [role=treeitem]')].filter(
      (row) => row.querySelector('[data-ov-part=count]') !== null,
    );
    const counts = {};
    for (const row of rows) {
      const label = norm(row.querySelector('[data-ov-part=label]')?.textContent);
      if (label !== '' && !(label in counts)) {
        const count = row.querySelector('[data-ov-part=count]');
        counts[label] = norm(
          count?.querySelector('[aria-hidden=true]')?.textContent ?? count?.textContent,
        );
      }
    }

    const text = lead === null ? null : norm(lead.textContent) || null;
    const empty = state === 'empty' || state === 'no-match';
    const error = state === 'error' || alert;
    const detail =
      slot === null
        ? false
        : [...slot.querySelectorAll('[data-detail-section], [data-ov-part=key-value]')].some(
            visible,
          );
    return {
      tab:
        norm(
          document
            .querySelector('[role=tablist][aria-label="Open tabs"] [role=tab][aria-selected=true]')
            ?.getAttribute('aria-label'),
        ) || null,
      // The tab whose page is on screen: two pages of two tabs can have the same heading (a list of the same kind in two connections).
      slot: slot?.getAttribute('data-tab-id') ?? null,
      heading,
      rows: dataRows.length,
      first: dataRows.length === 0 ? null : norm(dataRows[0].textContent).slice(0, 60),
      box:
        dataRows.length === 0
          ? null
          : dataRows[0].querySelector('input[type=checkbox], [role=checkbox]') !== null,
      // The kit's two skeletons: a busy status with a box (`LoadingRegion`), and the placeholder rows of a loading table (`table[data-ov-loading] > tbody`); each is held hidden for 250 ms and then faded in.
      skeleton:
        slot === null
          ? false
          : [
              ...slot.querySelectorAll(
                '[role=status][aria-busy=true], table[data-ov-loading] > tbody',
              ),
            ].some((element) => seen(element, slot)),
      empty,
      error,
      stale:
        slot === null
          ? false
          : [...slot.querySelectorAll('[role=img][aria-label]')].some((element) =>
              /out of date/i.test(element.getAttribute('aria-label') ?? ''),
            ),
      detail,
      chip: chip === null ? null : norm(chip.textContent) || null,
      footer: footer === null ? null : norm(footer.textContent) || null,
      pending: pending === null ? null : norm(pending.textContent) || null,
      lead: text,
      complete: empty || error || detail || (text !== null && countsAll(text, dataRows.length)),
      counts: rows.length === 0 ? null : counts,
      staged: document.querySelector('[data-page-slot][inert], [data-page-staged]') !== null,
    };
  };

  const frames = [];
  const calls = [];
  const events = [];
  const steps = [];
  let lastKey = '';
  let active = null;
  let armed = null;
  let raf = 0;
  const started = performance.now();

  const sample = (forceNew) => {
    const now = performance.now();
    const frame = readFrame();
    const key = JSON.stringify(frame);
    const changed = forceNew || key !== lastKey;
    if (changed) {
      lastKey = key;
      frames.push({ t: now, last: now, n: 0, ...frame });
    }

    return { now, frame, changed };
  };

  // The online marks of the profiler's timeline: the same four moments `navigation.mjs` measures, found while the page runs.
  const follow = (now, frame, changed) => {
    if (active === null || active.t0 === null) {
      return;
    }

    if (changed) {
      active.lastChange = now;
    }

    const at = (name) => mark(`flk.${String(active.n)}.${active.label}.${name}`);
    if (
      active.title === undefined &&
      frame.heading !== null &&
      (frame.heading !== active.old || frame.slot !== active.oldSlot) &&
      (active.expect === undefined || frame.heading === active.expect)
    ) {
      active.title = now - active.t0;
      active.heading = frame.heading;
      at('title');
    }

    if (active.title !== undefined && active.rows === undefined && frame.rows > 0) {
      active.rows = now - active.t0;
      at('rows');
    }

    if (active.settled === undefined && now - active.lastChange >= SETTLE_MS) {
      active.settled = active.lastChange - active.t0;
      at('settled');
      mark(`flk.${String(active.n)}.summary`, {
        timeToTitle: active.title ?? -1,
        timeToRows: active.rows ?? -1,
        timeToSettled: active.settled,
        frames: frames.filter((record) => record.t >= active.t0).length,
        calls: calls.filter((call) => call.t >= active.t0).length,
        events: events.filter((event) => event.t >= active.t0).length,
      });
    }
  };

  const tick = () => {
    const { now, frame, changed } = sample(false);
    frames[frames.length - 1].n += 1;
    frames[frames.length - 1].last = now;
    follow(now, frame, changed);
    raf = requestAnimationFrame(tick);
  };

  // The transport: the same wrap as the PERF-list spy. Reading each response's size clones it, so use `spy.bodies = false` for a timing run.
  const spy = { on: true, bodies: true };
  const origFetch = window.fetch;
  window.fetch = async function flkFetch(input, init) {
    const url =
      typeof input === 'string' ? input : input instanceof URL ? input.href : (input?.url ?? '');
    if (!spy.on || !url.endsWith('/wails/runtime') || typeof init?.body !== 'string') {
      return origFetch.apply(this, arguments);
    }

    let name = '?';
    try {
      const body = JSON.parse(init.body);
      name =
        body.args?.methodName ??
        (body.args?.methodID === undefined
          ? `${String(body.object)}.${String(body.method)}`
          : `#${String(body.args.methodID)}`);
    } catch {
      // not JSON
    }

    const entry = { t: performance.now(), name, reqBytes: init.body.length };
    calls.push(entry);
    const response = await origFetch.apply(this, arguments);
    entry.ms = performance.now() - entry.t;
    entry.status = response.status;
    if (spy.bodies) {
      entry.resBytes = (await response.clone().text()).length;
    }

    return response;
  };

  // The runtime installs `_wails` when its module runs, which may be after this script: the events are wrapped as soon as it is there.
  let wrapped = false;
  const wrapEvents = () => {
    const wails = window._wails;
    if (wrapped || wails === undefined || typeof wails.dispatchWailsEvent !== 'function') {
      return;
    }

    wrapped = true;
    const original = wails.dispatchWailsEvent;
    wails.dispatchWailsEvent = function flkDispatch(event) {
      if (spy.on) {
        let bytes = 0;
        try {
          bytes = JSON.stringify(event).length;
        } catch {
          // cyclic
        }

        events.push({ t: performance.now(), name: event?.name ?? '?', bytes });
      }

      return original.apply(this, arguments);
    };
  };

  wrapEvents();
  let waiter = 0;
  if (!wrapped) {
    waiter = setInterval(() => {
      wrapEvents();
      if (wrapped) {
        clearInterval(waiter);
      }
    }, 20);
  }

  const begin = (cause) => {
    if (active === null || active.t0 !== null) {
      return;
    }

    const before = frames.length === 0 ? readFrame() : frames[frames.length - 1];
    active.old = before.heading;
    active.oldSlot = before.slot;
    active.cause = cause;
    // Time zero: a record of its own that holds the page as it was when the click arrived, so that the frames after the click are counted from here.
    const { now } = sample(true);
    active.t0 = now;
    active.lastChange = now;
    mark(`flk.${String(active.n)}.${active.label}.click`);
  };

  // A press comes before its click, and a tab selects on the press: the first of the two is time zero.
  const onClick = () => {
    begin('click');
  };
  const onKey = () => {
    begin('key');
  };

  const disarm = () => {
    document.removeEventListener('pointerdown', onClick, true);
    document.removeEventListener('click', onClick, true);
    document.removeEventListener('keydown', onKey, true);
  };

  const flk = {
    version: 1,
    frames,
    calls,
    events,
    steps,
    spy,
    /**
     * Starts a step. `on` says what is time zero: `click` (default: the next click the page receives), `key` (the next key press) or `now`. `expect` is the heading the step ends on, when the old one is not enough.
     */
    step(label, { on = 'click', expect } = {}) {
      if (active !== null) {
        flk.endStep();
      }

      active = { n: steps.length + 1, label, on, expect, t0: null, t1: null, old: null };
      disarm();
      if (on === 'now') {
        begin('now');
      } else {
        document.addEventListener(
          on === 'key' ? 'keydown' : 'pointerdown',
          on === 'key' ? onKey : onClick,
          { capture: true, once: true },
        );
        if (on !== 'key') {
          document.addEventListener('click', onClick, { capture: true, once: true });
        }
      }
    },
    /** Ends the step and returns its record: `t0` is null when no click came. */
    endStep() {
      disarm();
      if (active === null) {
        return null;
      }

      const step = {
        n: active.n,
        label: active.label,
        on: active.on,
        expect: active.expect,
        t0: active.t0,
        t1: performance.now(),
        old: active.old,
        oldSlot: active.oldSlot,
      };
      steps.push(step);
      active = null;
      return step;
    },
    /** What was recorded, as plain data. */
    snapshot() {
      return JSON.parse(
        JSON.stringify({
          version: 1,
          startedAt: started,
          frames,
          calls,
          events,
          steps,
          userAgent: navigator.userAgent,
          viewport: [innerWidth, innerHeight],
        }),
      );
    },
    /** How long the page has shown what it shows now: a driver waits on it to know the page is quiet. */
    idleMs() {
      return performance.now() - (frames.length === 0 ? started : frames[frames.length - 1].t);
    },
    /** Whether the page the running step opened has a first row (`rows`) or all it is going to show (`complete`): false until the click has come and another page is on screen. */
    opened(key) {
      const frame = frames[frames.length - 1];
      return (
        active !== null &&
        active.t0 !== null &&
        frame.heading !== null &&
        (frame.heading !== active.old || frame.slot !== active.oldSlot) &&
        (key === 'rows' ? frame.rows > 0 || frame.complete : frame.complete)
      );
    },
    /** The one reading of the page now, for a driver that waits on it. */
    read: readFrame,
    /** Forgets what was recorded; the spies and the sampler keep running. */
    reset() {
      frames.length = 0;
      calls.length = 0;
      events.length = 0;
      steps.length = 0;
      lastKey = '';
      active = null;
    },
    stop() {
      cancelAnimationFrame(raf);
      clearInterval(waiter);
      window.fetch = origFetch;
    },
  };

  window.__flk = flk;
  raf = requestAnimationFrame(tick);
})();
// </flk-recorder>

// The scenarios, driven from inside the page: a click is the element's own `click()` (a modifier click is a MouseEvent with the modifiers), so there is no pointer, and S6 to S8 (which need one) are not here. The native app opens the connection's Overview
// first (a person's two presses: the plugin's row, then the connection in its landing); the script starts from the Overview with the sidebar's groups open. Change `SCENARIO` to S1, S2, S3, S9 or S10.
// Marks on the profiler's timeline: `flk.<n>.<label>.click|title|rows|settled` and `flk.<n>.summary`. The value is the recording: `analyze(recording)` of scripts/ui-next-pods/navigation.mjs makes the metrics from it.
const SCENARIO = 'S1';
const IDLE_SCALE = 1;

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const quiet = async (ms = 600, maxMs = 15000) => {
  const until = performance.now() + maxMs;
  while (window.__flk.idleMs() < ms && performance.now() < until) {
    await wait(50);
  }
};
const visibleOf = (selector) =>
  [...document.querySelectorAll(selector)].find((element) => element.getClientRects().length > 0);
const treeitem = (name) =>
  [...document.querySelectorAll('[role=tree] [role=treeitem]')].find((row) =>
    new RegExp(`^${name}(?: |$)`).test(
      (row.querySelector('[data-ov-part=label]')?.textContent ?? '').trim(),
    ),
  );
const tab = (pattern) =>
  [...document.querySelectorAll('[role=tablist][aria-label="Open tabs"] [role=tab]')].find(
    (element) => pattern.test(element.getAttribute('aria-label') ?? ''),
  );
const press = (element, modifiers = {}) => {
  if (element === undefined) {
    throw new Error('the element to press is not on screen');
  }

  element.dispatchEvent(
    new MouseEvent('click', { bubbles: true, cancelable: true, view: window, ...modifiers }),
  );
};
const NEW_TAB = { metaKey: true, shiftKey: true };
const step = async (label, act, gapMs = 1500) => {
  window.__flk.step(label);
  const started = performance.now();
  act();
  await wait(Math.max(0, gapMs - (performance.now() - started)));
  await quiet();
  window.__flk.endStep();
};

for (const group of [
  'Workloads',
  'Config',
  'Network',
  'Storage',
  'Access control',
  'Custom resources',
]) {
  const row = [...document.querySelectorAll('[role=tree] [role=treeitem]')].find(
    (candidate) =>
      (candidate.querySelector('[data-ov-part=label]')?.textContent ?? '').trim() === group,
  );
  if (row?.getAttribute('aria-expanded') !== 'true') {
    press(row);
  }
}

await wait(4000);
window.__flk.reset();
await quiet(800);

if (SCENARIO === 'S1') {
  for (const [index, name] of [
    'Pods',
    'Deployments',
    'ReplicaSets',
    'Pods',
    'Deployments',
  ].entries()) {
    await step(`${String(index + 1)}: ${name}`, () => press(treeitem(name)));
  }
} else if (SCENARIO === 'S2') {
  await step('1: Pods', () => press(treeitem('Pods')));
  await step('2: Nodes', () => press(treeitem('Nodes')));
  await step('3: IngressClasses', () => press(treeitem('IngressClasses')));
  await wait(60000 * IDLE_SCALE);
  await step('4: Nodes after 60 s', () => press(treeitem('Nodes')));
  await step('5: Pods after 60 s', () => press(treeitem('Pods')));
} else if (SCENARIO === 'S3') {
  press(treeitem('Pods'));
  await wait(1500);
  press(treeitem('Deployments'), NEW_TAB);
  await wait(1500);
  press(treeitem('Overview'), NEW_TAB);
  await wait(2500);
  await quiet();
  const tabs = { A: /^Pods, /, B: /^Deployments, /, C: /^Overview, / };
  for (const [index, name] of ['A', 'B', 'C', 'A', 'B', 'C', 'A', 'B'].entries()) {
    await step(`${String(index + 1)}: tab ${name}`, () => press(tab(tabs[name])), 1000);
  }

  await wait(120000 * IDLE_SCALE);
  await step('9: tab A after idle', () => press(tab(tabs.A)));
} else if (SCENARIO === 'S9') {
  press(treeitem('Pods'));
  await wait(2000);
  await quiet();
  await step(
    '1: Pod detail',
    () => press(visibleOf('[data-page-slot] [data-testid=pod-name]')),
    2000,
  );
  await step('2: Back', () => press(document.querySelector('button[aria-label="Back"]')), 2000);
} else if (SCENARIO === 'S10') {
  await step('1: cold small, IngressClasses', () => press(treeitem('IngressClasses')), 2000);
  await step('2: cold larger, Pods', () => press(treeitem('Pods')), 2000);
  await step('3: cold, ConfigMaps', () => press(treeitem('ConfigMaps')), 2000);
} else {
  throw new Error(`no scenario ${SCENARIO} in this script`);
}

const recording = window.__flk.snapshot();
window.__flk.stop();
return recording;
