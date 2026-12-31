// Probes that text in the new UI is not selectable unless it opts in, and that dragging a resize handle never selects text, in WebKit and Chromium at 1440 x 900 and 1280 x 800 (decision A15).
// It reads the host fixture (host-fixture.tsx `?panel=1&logs=1`: the product's own PluginHost over an invented plugin: its sidebar tree, its tab, its list page with a table and a search field, and the bottom panel with a Logs session of the
// fixture plugin) and, for the pane sash, the shell fixture (fixture.tsx `?case=panel`: the real panel model, two sessions of its terminal tool split into panes with `window.__panel.splitPane`). Input is the real mouse and keyboard
// (`page.mouse`, `page.keyboard`); the probe reads the page's selection and styles, and writes into it only what the fixtures offer a probe to set them up with (`window.__panel`, `window.__logs`, `window.__fixtureLogs`): no style, no element, no selection.
//
//   node ui-next/shell/probes/selection-probe.mjs        builds the fixtures into temp dirs, serves them, probes them
//
//   FIXTURE_DIST=<dir>   probe an existing build      FONT_DELAY_MS=40   as a runner serves fonts      ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   (defaults: both of each)      REPORT=<file>   the full report as JSON
//
// What it asserts, per engine and viewport (each failure line starts with the assertion's name):
//   splitter-drag-selects-nothing   the real mouse goes down on the bottom panel's splitter (the `separator` of Panel.tsx) with a Logs session open in the panel and the list page above it, moves 150 px up and then 250 px down in steps
//                                   of 10 px, and is released, at three places along the handle (over the sidebar, over the page's first column of text, over the right side). With the button still down at the end of each leg and
//                                   after the release `getSelection().toString()` is empty and the selection is collapsed: a drag on a handle is not a selection gesture, so not even an empty range may be left. The drag must also have
//                                   resized the panel (100 px lower than it began), or a handle that does nothing would pass.
//   sash-drag-selects-nothing       the same for the sash between two panes (shell fixture, two ended sessions of the terminal tool in panes): 150 px left, then 250 px right, along the row of the panes' first line of text.
//   chrome-not-selectable           a real drag across the sidebar's title and tree rows, across the tab title and the scope lane, across the page's title and its table rows, across the table rows alone, along the status bar and along
//                                   the panel's header (the panel open on the Logs tool with no session, so that no opted-in text is on the page) leaves the selection empty: no text, and collapsed.
//   input-still-selectable          a word typed into the page's search field and double-clicked is the field's selection (`selectionStart` and `selectionEnd`).
//   content-opt-in-selectable       a real drag across an element that carries `data-ov-selectable` selects its text. SKIPPED, loudly, while the fixture draws no such element: nothing is proved then, and the run says so.
//
// What the engines do (WebKit 27.2 and Chromium 156, at 57330b976): a drag that goes down on a handle whose `user-select` is `none` still selects in WebKit, which starts a selection at the nearest selectable text once the mouse moves, so any text
// that has opted in is reached too; Chromium selected nothing on a splitter or a sash drag even with every element made selectable. So the two handle assertions can only fail in WebKit; they run in both engines because the probes do. A negative
// control needs a clean run, and the clean run is red in WebKit until the change this probe accompanies, so the probe has none yet. Exit code 1 when an assertion fails.
import { writeFileSync } from 'node:fs';
import { ENGINES, awaitFonts, launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { NATIVE_VIEWPORTS, buildFixtures, open, serveFixtures, sleep } from './harness.mjs';

const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(NATIVE_VIEWPORTS).join(',')).split(',');

const SPLITTER = 'splitter-drag-selects-nothing';
const SASH = 'sash-drag-selects-nothing';
const CHROME = 'chrome-not-selectable';
const INPUT = 'input-still-selectable';
const OPT_IN = 'content-opt-in-selectable';
const ASSERTIONS = [SPLITTER, SASH, CHROME, INPUT, OPT_IN];

const failures = [];
const report = {
  assertions: Object.fromEntries(ASSERTIONS.map((name) => [name, {}])),
  skipped: [],
};
const fail = (where, what) => failures.push(`${where}: ${what}`);

const HANDLE = '[data-shell-part="panelHandle"]';
const SASH_PART = '[data-shell-part="paneSash"]';
const hostUrl = (origin) =>
  `${origin}/shell/probes/host-fixture.html?panel=1&logs=1&inventoryMs=0&loadMs=0&nodesMs=0&dataMs=0`;
const panesUrl = (origin) => `${origin}/shell/probes/fixture.html?case=panel`;

/** The distance of one move of the mouse in a drag, and how long the page is given to settle once the button is up. */
const STEP_PX = 10;
const SETTLE_MS = 250;

// ---------------------------------------------------------------------------------------------------------------------------
// Reads of the page. They run in it and write nothing.

/** What the page holds of its selection, and the element under the pointer with the `-webkit-user-select` it computes (the prefixed property is what both engines report whichever the stylesheet wrote). */
const LOOK = ([x, y]) => {
  const selection = getSelection();
  const under = document.elementFromPoint(x, y);
  const part = under?.closest('[data-shell-part]')?.getAttribute('data-shell-part');
  return {
    text: selection.toString(),
    collapsed: selection.isCollapsed,
    type: selection.type,
    under:
      under === null
        ? 'nothing'
        : `<${under.tagName.toLowerCase()}${under.classList.length > 0 ? `.${under.classList[0]}` : ''}>${part === undefined || part === null ? '' : ` in ${part}`}`,
    underSelect: under === null ? null : getComputedStyle(under).webkitUserSelect,
  };
};

/** The left edge of the page's first column of text: where a drag over the page's text can go down. */
const FIRST_COLUMN = () => {
  const range = document.createRange();
  range.selectNodeContents(document.querySelector('[data-shell-part="page"] tbody td'));
  return range.getBoundingClientRect().x;
};

/** The vertical centre of the first pane's line of text. */
const FIRST_LINE = () => {
  const range = document.createRange();
  range.selectNodeContents(document.querySelector('[data-fixture="stream"]'));
  const box = range.getBoundingClientRect();
  return box.y + box.height / 2;
};

/** Where a drag across each part of the window's chrome goes down and where it is carried to: from the first of its text to the last. */
const PATHS = () => {
  const text = (element) => {
    const range = document.createRange();
    range.selectNodeContents(element);
    return range.getBoundingClientRect();
  };
  const middle = (box) => box.y + box.height / 2;
  const title = text(document.querySelector('[data-shell-part="sidebarHeader"] h2'));
  const items = [...document.querySelectorAll('[role="treeitem"]')].map((item) =>
    item.getBoundingClientRect(),
  );
  const last = items.at(-1);
  const tab = document.querySelector('[data-shell-part="tab"]').getBoundingClientRect();
  const lane = document.querySelector('[data-shell-part="scopeFace"]')?.getBoundingClientRect();
  const heading = text(document.querySelector('[data-shell-part="page"] h1'));
  const cells = [...document.querySelectorAll('[data-shell-part="page"] tbody td')].map(text);
  const bar = document
    .querySelector('[data-shell-part="statusBar"], [data-shell-region="statusBar"]')
    .getBoundingClientRect();
  const header = document.querySelector('[data-shell-part="panelHeader"]').getBoundingClientRect();
  return {
    'the sidebar title and tree rows': {
      from: [title.x + 6, middle(title)],
      to: [last.x + 40, middle(last)],
    },
    'the tab title and the scope lane': {
      from: [tab.x + 8, middle(tab)],
      to: [(lane?.right ?? innerWidth - 40) - 4, middle(tab)],
    },
    'the page title and the table rows': {
      from: [heading.x + 6, middle(heading)],
      to: [cells[7].x + 10, middle(cells[7])],
    },
    'the table rows': {
      from: [cells[0].x + 10, middle(cells[0])],
      to: [cells[7].x + 10, middle(cells[7])],
    },
    'the status bar': { from: [bar.x + 6, middle(bar)], to: [bar.right - 40, middle(bar)] },
    'the panel header': {
      from: [header.x + 6, middle(header)],
      to: [header.right - 6, middle(header)],
    },
  };
};

/** The parts of the chrome that `PATHS` gives a path across, in the order they are dragged. */
const REGIONS = [
  'the sidebar title and tree rows',
  'the tab title and the scope lane',
  'the page title and the table rows',
  'the table rows',
  'the status bar',
  'the panel header',
];

/** The elements that carry the opt-in, the first that is on screen with text in it (where a drag can go across it) and how many there are. */
const OPT_INS = () => {
  const all = [...document.querySelectorAll('[data-ov-selectable]')];
  const visible = all
    .map((element) => ({ element, box: element.getBoundingClientRect() }))
    .filter(
      ({ element, box }) =>
        (element.textContent ?? '').trim() !== '' &&
        box.width >= 24 &&
        box.height >= 8 &&
        box.x >= 0 &&
        box.y >= 0 &&
        box.right <= innerWidth &&
        box.bottom <= innerHeight,
    )
    .find(
      ({ element, box }) =>
        element.contains(document.elementFromPoint(box.x + 3, box.y + box.height / 2)) &&
        element.contains(
          document.elementFromPoint(Math.min(box.right - 3, box.x + 120), box.y + box.height / 2),
        ),
    );
  return {
    count: all.length,
    target:
      visible === undefined
        ? null
        : {
            x: visible.box.x + 3,
            to: Math.min(visible.box.right - 3, visible.box.x + 120),
            y: visible.box.y + visible.box.height / 2,
            text: visible.element.textContent.trim().slice(0, 60),
          },
  };
};

/** Where a word typed into the page's search field is: the field's inner box, so that a click goes onto the text. */
const SEARCH_FIELD = () => {
  const field = document.querySelector('[data-shell-part="page"] input[type="search"]');
  const box = field.getBoundingClientRect();
  const style = getComputedStyle(field);
  return {
    x: box.x + parseFloat(style.borderLeftWidth) + parseFloat(style.paddingLeft),
    y: box.y + box.height / 2,
    width: box.width,
  };
};

const SEARCH_STATE = () => {
  const field = document.querySelector('[data-shell-part="page"] input[type="search"]');
  return {
    focused: document.activeElement === field,
    value: field.value,
    start: field.selectionStart,
    end: field.selectionEnd,
    selected: field.value.slice(field.selectionStart, field.selectionEnd),
  };
};

const panelHeight = (page) =>
  page.evaluate(
    () => document.querySelector('[data-shell-region="panel"]').getBoundingClientRect().height,
  );

// ---------------------------------------------------------------------------------------------------------------------------
// Pages. Each case opens its own, in a context of its own, so that no selection or focus of one case reaches another.

/**
 * The host fixture drawn at once (no delay for the inventory, the plugin, the sidebar or the data): the list page's rows are there and the plugin has given its page the panel's handle (`window.__logs.ready()`). `panel`: `undefined`
 * leaves the panel closed, `'empty'` opens it on the host's Logs tool with no session, `'logs'` opens a session of the fixture plugin there and holds its lines where they are, so that no line arrives under the drag.
 */
async function hostPage(browser, origin, viewport, where, { panel } = {}) {
  const { page, context, errors } = await open(browser, hostUrl(origin), viewport);
  await page.waitForFunction(
    () =>
      window.__logs?.ready?.() === true &&
      document.querySelectorAll('[data-shell-part="page"] tbody td').length >= 8,
    null,
    { timeout: 15000 },
  );
  if (panel !== undefined) await page.evaluate(() => window.__panel.show({ tool: 'logs' }));
  if (panel === 'logs') {
    await page.evaluate(() => window.__logs.open(0));
    await page.waitForFunction(
      () => document.querySelectorAll('[data-shell-part="logsBody"] [role="row"]').length >= 8,
      null,
      { timeout: 15000 },
    );
    await page.evaluate(() => window.__fixtureLogs.stopSources());
  }

  await awaitFonts(page);
  return { page, close: () => closed(context, errors, where) };
}

/** The shell fixture with its panel open on the terminal tool and two sessions of it split into two panes, which makes the sash. The sessions are ended: no line ticks in a body. */
async function panesPage(browser, origin, viewport, where) {
  const { page, context, errors } = await open(browser, panesUrl(origin), viewport);
  await page.evaluate(() => window.__panel.show({ tool: 'terminal' }));
  await page.waitForFunction(
    () =>
      (document.querySelector('[data-shell-part="panelDeck"]')?.getBoundingClientRect().width ??
        0) > 0,
    null,
    { timeout: 15000 },
  );
  const split = await page.evaluate(() => {
    window.__panel.openSession({
      id: 'a',
      tool: 'terminal',
      plugin: 'host',
      title: 'zsh',
      state: 'ended',
    });
    return window.__panel.splitPane(
      'terminal',
      { id: 'b', plugin: 'host', title: 'bash', state: 'ended' },
      {
        extent: document.querySelector('[data-shell-part="panelDeck"]').getBoundingClientRect()
          .width,
      },
    );
  });
  if (split.status !== 'done')
    throw new Error(
      `the panel model refused the split the sash case needs: ${JSON.stringify(split)}`,
    );
  await page.waitForSelector(SASH_PART);
  await awaitFonts(page);
  return { page, close: () => closed(context, errors, where) };
}

async function closed(context, errors, where) {
  for (const error of errors) fail(`errors ${where}`, error);
  await context.close();
}

// ---------------------------------------------------------------------------------------------------------------------------
// The gesture: the real mouse goes down at `from`, is carried through each leg in steps of STEP_PX, and is released. What the page holds is read with the button still down at the end of each leg and after the release.

async function drag(page, from, legs) {
  const looks = [];
  let at = from;
  await page.mouse.move(at.x, at.y);
  await page.mouse.down();
  for (const leg of legs) {
    await page.mouse.move(leg.x, leg.y, {
      steps: Math.max(1, Math.round(Math.hypot(leg.x - at.x, leg.y - at.y) / STEP_PX)),
    });
    at = leg;
    looks.push({
      when: `${leg.label}, the button down`,
      ...(await page.evaluate(LOOK, [at.x, at.y])),
    });
  }

  await page.mouse.up();
  await sleep(SETTLE_MS);
  looks.push({ when: 'after the release', ...(await page.evaluate(LOOK, [at.x, at.y])) });
  return looks;
}

/** A look as a sentence: what was selected, and what the pointer was over. */
const said = (look) =>
  `${look.when}: the selection is ${look.type}${look.collapsed ? '' : ' and not collapsed'}, holding ${JSON.stringify(look.text.slice(0, 60))} (the pointer is over ${look.under}, whose -webkit-user-select is ${look.underSelect})`;

// ---------------------------------------------------------------------------------------------------------------------------
// The assertions. Each returns `{ problems }`: the sentences that say what failed (none: it held), or `{ skipped }`: why nothing was proved.

/** Three places along the handle: over the sidebar's column, over the first column of the page's text (the Logs session's message column is below it), and over the right side. */
const PLACES = [
  ['over the sidebar', () => 60],
  ['over the first column of the page', ({ column }) => column + 12],
  ['over the right side', ({ handle }) => handle.x + handle.width * 0.85],
];

async function splitterDrag(browser, origin, viewport, where) {
  const problems = [];
  for (const [place, at] of PLACES) {
    const { page, close } = await hostPage(browser, origin, viewport, where, { panel: 'logs' });
    const handle = await page.locator(HANDLE).boundingBox();
    const x = at({ handle, column: await page.evaluate(FIRST_COLUMN) });
    const y = handle.y + handle.height / 2;
    const own = await page.evaluate(
      (selector) => getComputedStyle(document.querySelector(selector)).webkitUserSelect,
      HANDLE,
    );
    const before = await panelHeight(page);
    const looks = await drag(page, { x, y }, [
      { x, y: y - 150, label: 'after 150 px up' },
      { x, y: y + 100, label: 'after 250 px down' },
    ]);
    const after = await panelHeight(page);
    const bad = looks.find((look) => look.text !== '' || !look.collapsed);
    if (bad !== undefined)
      problems.push(
        `${place} (x=${Math.round(x)}): ${said(bad)}; the handle's own -webkit-user-select is ${own}`,
      );
    if (Math.abs(after - (before - 100)) > 2)
      problems.push(
        `${place} (x=${Math.round(x)}): the panel is ${Math.round(after)} px high after the drag, from ${Math.round(before)}, wanted 100 px lower: the drag did not move the splitter, so it proves nothing`,
      );
    await close();
  }

  return { problems };
}

async function sashDrag(browser, origin, viewport, where) {
  const problems = [];
  const { page, close } = await panesPage(browser, origin, viewport, where);
  const sash = await page.locator(SASH_PART).boundingBox();
  const row = await page.evaluate(FIRST_LINE);
  const x = sash.x + sash.width / 2;
  const own = await page.evaluate(
    (selector) => getComputedStyle(document.querySelector(selector)).webkitUserSelect,
    SASH_PART,
  );
  const looks = await drag(page, { x, y: row }, [
    { x: x - 150, y: row, label: 'after 150 px left' },
    { x: x + 100, y: row, label: 'after 250 px right' },
  ]);
  const moved = (await page.locator(SASH_PART).boundingBox()).x - sash.x;
  const bad = looks.find((look) => look.text !== '' || !look.collapsed);
  if (bad !== undefined)
    problems.push(`${said(bad)}; the sash's own -webkit-user-select is ${own}`);
  if (Math.abs(moved - 100) > 3)
    problems.push(
      `the sash is ${Math.round(moved)} px from where it began after the drag, wanted 100 px to the right: the drag did not move the sash, so it proves nothing`,
    );
  await close();
  return { problems };
}

async function chromeDrags(browser, origin, viewport, where) {
  const problems = [];
  for (const region of REGIONS) {
    // Each drag in a page of its own: a selection that one leaves would be the next one's.
    const { page, close } = await hostPage(browser, origin, viewport, where, { panel: 'empty' });
    const { from, to } = (await page.evaluate(PATHS))[region];
    const looks = await drag(page, { x: from[0], y: from[1] }, [
      { x: to[0], y: to[1], label: 'at the end of the drag' },
    ]);
    const bad = looks.find((look) => look.text !== '' || !look.collapsed);
    if (bad !== undefined) problems.push(`${region}: ${said(bad)}`);
    await close();
  }

  return { problems };
}

async function inputSelection(browser, origin, viewport, where) {
  const problems = [];
  const { page, close } = await hostPage(browser, origin, viewport, where);
  const field = await page.evaluate(SEARCH_FIELD);
  await page.mouse.click(field.x + 40, field.y);
  await page.keyboard.type('widget');
  // A click a few characters in, on the word: the double click selects the word the pointer is on.
  await page.mouse.dblclick(field.x + 14, field.y);
  const state = await page.evaluate(SEARCH_STATE);
  if (!state.focused)
    problems.push(
      'the search field has not got the focus after it was clicked and a word was typed in it',
    );
  if (state.value !== 'widget')
    problems.push(
      `the search field holds ${JSON.stringify(state.value)} after "widget" was typed, wanted "widget"`,
    );
  else if (state.start !== 0 || state.end !== 6)
    problems.push(
      `a double click on the word "widget" in the search field selects ${JSON.stringify(state.selected)} (selectionStart ${String(state.start)}, selectionEnd ${String(state.end)}), wanted the whole word (0 and 6)`,
    );
  await close();
  return { problems };
}

async function optIn(browser, origin, viewport, where) {
  const { page, close } = await hostPage(browser, origin, viewport, where, { panel: 'logs' });
  const found = await page.evaluate(OPT_INS);
  if (found.target === null) {
    await close();
    return {
      skipped:
        found.count === 0
          ? 'the fixture draws no element with data-ov-selectable'
          : `none of the ${String(found.count)} elements with data-ov-selectable is on screen with text in it`,
    };
  }

  const problems = [];
  const { x, to, y, text } = found.target;
  const looks = await drag(page, { x, y }, [{ x: to, y, label: 'across the element' }]);
  const last = looks.at(-1);
  const now = [
    text,
    ...(await page.evaluate(() =>
      [...document.querySelectorAll('[data-ov-selectable]')].map((one) => one.textContent),
    )),
  ];
  if (last.text === '')
    problems.push(
      `a real drag across the element that carries data-ov-selectable (${JSON.stringify(text)}) selected nothing: ${said(last)}`,
    );
  // A log goes on under the pointer: another of its lines can stand there by now.
  else if (!now.some((one) => one.includes(last.text.trim().slice(0, 8))))
    problems.push(
      `a real drag across the element that carries data-ov-selectable (${JSON.stringify(text)}) selected ${JSON.stringify(last.text.slice(0, 60))}, which is not its text`,
    );
  await close();
  return { problems };
}

// ---------------------------------------------------------------------------------------------------------------------------
/** Records what an assertion did at one engine and viewport; a failure is a line that starts with the assertion's name. */
function record(assertion, where, { problems = [], skipped }) {
  if (skipped !== undefined) {
    report.assertions[assertion][where] = { status: 'skipped', detail: skipped };
    report.skipped.push(`${assertion} ${where}: ${skipped}`);
    console.warn(`SKIPPED ${assertion} ${where}: ${skipped}: nothing was proved`);
    return;
  }

  report.assertions[assertion][where] = {
    status: problems.length === 0 ? 'pass' : 'fail',
    detail: problems,
  };
  for (const problem of problems) fail(`${assertion} ${where}`, problem);
}

const production = await serveFixtures(buildFixtures('production'));
const wheres = [];
for (const engineName of engineNames) {
  const browser = await launch(engineName);
  try {
    for (const viewportName of viewportNames) {
      const viewport = NATIVE_VIEWPORTS[viewportName];
      const where = `${engineName} ${viewportName}`;
      wheres.push(where);
      const { origin } = production;
      record(SPLITTER, where, await splitterDrag(browser, origin, viewport, where));
      record(SASH, where, await sashDrag(browser, origin, viewport, where));
      record(CHROME, where, await chromeDrags(browser, origin, viewport, where));
      record(INPUT, where, await inputSelection(browser, origin, viewport, where));
      record(OPT_IN, where, await optIn(browser, origin, viewport, where));
      console.log(engineName, viewportName, 'done');
    }
  } finally {
    await browser.close();
  }
}

production.server.close();
if (process.env.REPORT) writeFileSync(process.env.REPORT, `${JSON.stringify(report, null, 2)}\n`);

const cell = (assertion, where) =>
  ({ pass: 'pass', fail: 'FAIL', skipped: 'SKIPPED' })[report.assertions[assertion][where].status];
const width = Math.max(...ASSERTIONS.map((name) => name.length));
const column = Math.max(...wheres.map((where) => where.length)) + 2;
console.log(
  `\n${'assertion'.padEnd(width)}  ${wheres.map((where) => where.padEnd(column)).join('')}`,
);
for (const assertion of ASSERTIONS)
  console.log(
    `${assertion.padEnd(width)}  ${wheres.map((where) => cell(assertion, where).padEnd(column)).join('')}`,
  );

if (report.skipped.length > 0) {
  console.warn(
    `\n${report.skipped.length} SKIPPED, not passed (nothing was proved):\n${report.skipped.map((line) => `  ${line}`).join('\n')}`,
  );
}

if (failures.length > 0) {
  console.error(
    `\n${failures.length} failures:\n${failures.map((line) => `  ${line}`).join('\n')}`,
  );
  process.exit(1);
}

console.log('\nselection probe: no failures');
