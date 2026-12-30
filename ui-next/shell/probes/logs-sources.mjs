// The sections of the logs probe (logs-probe.mjs) that are about the SOURCES of a Logs session (LOGS-MS S4b): the strip in the log's filter row, the picker over the feed's catalog, what a source is doing and says it is, what turning a source
// off does to the log, the order the lines of several sources come out in, and the card of the session. They run on the host fixture (`?logs=1&panel=1`) over the fixture plugin's two sets of sources (plugins/fixture/src/sourcesFeed.ts, opened
// through `window.__logs.open(8)` and `open(9)`): `many`, a catalog of 340 sources over two dimensions (unit and part, 34 and 10 values) with a limit of 20 and a ceiling of 100, whose strip is the summary and whose picker is the way to the
// rest; and `few`, a catalog of six (units u1 and u2, parts a to c), small enough for the strip to draw a chip for each. The fixture's own numbers are pinned by its tests (sourcesFeed.test.ts); a check here that names one says so.
// The page's hooks (`window.__fixtureLogs`, logs.ts) make what the host must cope with: a selection that is refused, a source that fails or is removed, a page of the catalog that comes late, the lines a check writes at a time of its own.
//
//   sources-strip   (few) the strip is a chip for each source while they fit the box it has and one summary button that opens the picker when they do not (D7): the box is swept from its natural width down to under what the chips need and
//                   back up, 10 px at a time, by the width of the filter row (a window that is narrower would do the same to the box, and the row's other controls would stay where they are). Chips while they fit (nothing of them is cut), the
//                   summary when they do not, the chips back only when they fit with the room that is kept (24 px), one change of the mode each way and no more, the keyboard focus that was in the strip is in it after each change (on the chip, then on the
//                   summary button, then on a chip), the row's other controls and the row's height do not move, and the page raised no ResizeObserver loop error
//   sources-picker  (many) the summary button says how many of the catalog stream and how many more match and fail, and opens the picker with the keyboard in its search field; the search narrows the catalog and an answer to a query that was left
//                   (a feed that answers late and does not look at its signal) is not shown; a dimension offers its twenty most frequent values and, from "More values", every one of them, and a choice narrows the list; the list asks for a page
//                   of the catalog when it is scrolled to its end and for no page before it, and for none after the last; "Select all N matching" adds a rule to the selection; Apply tells the feed (the rules, the limit) and the footer says what the
//                   selection is, what the dialog changed and was not applied, and how many stream at the limit that was raised
//   source-states   (few, many) a state is never colour alone: a source that waits, failed, ended, is not openable yet or was removed has a mark on its chip and says why in words (its tip and its description), the picker's rows say their state in
//                   a word with the reason in the tip, and a source that was removed stays listed, with its lines, while the log holds them
//   sources-filter  (few) turning a source off hides its lines in the log and keeps the others', and turning it on again shows what it had and a line that says it resumed; every source off is a list that says so and offers "Choose sources",
//                   whatever the level filter says, and the offer puts the keyboard on the chips; a selection the feed refuses puts the source back and says why
//   ordering        (many) the lines of two sources that reached the view out of the order of their times come out in the order of their times, and a source's own lines come out in the order they came in, whatever their times say
//   card            (many) the hover card of the session has the host's fact for its sources: how many of how many stream and how many failed, as the feed counts them, and it follows what the feed says (a source that fails, one that is removed)
//   since-previous  (app, many, few, reads) Since and Previous are in the filter row only for a feed that declares them: the three sessions that declare neither have neither, and `reads` (index 10: three sources, the feed declares Since and Previous
//                   in its own words, writes lines tagged with the number of the read that made them, and has no previous instance for one source) has both with those words. Choosing a range reads the log again in the SAME tab (the id and the title are
//                   the same, the strip says "Read again: ..." and the feed was opened once more with the time that range means and the selection it had), the list holds the lines of the new read only, and what the reader had set is kept: the level
//                   filter, the find text and a source turned off. A reopen the plugin cannot make keeps the lines, restores the control and says why; a new read that fails while it is starting (the feed is made, says `starting` and then fails with a cause) keeps the old lines drawn while it starts, with both controls off and the reason in them, and when it fails has them as they were, the lines kept and the cause in the strip, which says it for about 8 s and takes it away; pressing the range that is checked reads the log again from a time worked out then; with Previous on, the source with no previous instance ends and says so, and when no source has one
//                   the list says "Every source has ended: No previous instance"; both controls are Tab stops, and the engine's own Tab key (Option+Tab in WebKit on a Mac, which stops at no plain button without it) walks the row from the level filter
//                   to Since, to Previous and to the strip's chip, and back with Shift
//
//   export          (few) Export, the toolbar's last button (LOGS-MS 4.5, D12): its menu is Text and JSON lines; the text file is what Copy writes, with a line feed after each line, and the JSON file is an object a line with the time (the clock of its text), the level, the source,
//                   its name and its values and the text, and `origin: "system"` on a line the engine wrote itself (a source that was removed); both are named for the session and the time in UTC, with the extension of their format; a log of 2,500 lines is written in
//                   chunks (the strip says how far it is, in the page where the turn between two chunks, a message of the export to itself, is made long enough to be seen), and the Export button is busy, unavailable and says why while it runs, and a second press writes no second file
//
// The controls of these sections each plant ONE fault in the page right before the check they are named for and take it back right after (a baseline the probe needs and does not find is a failure of its own, with a message the control's
// pattern does not match, so a page that rendered nothing is no detection). Each trips its own assertion and no other (logs-probe.mjs: the end of the file), and the same fault passes undetected with that assertion removed (ASSERTION_OFF).
import { open, sleep } from './harness.mjs';
import { tabKeys } from './settings-lib.mjs';

/** The sections of this file, in the order they run, and the controls each is named for. */
export const SOURCES_SECTIONS = [
  'sources-strip',
  'sources-picker',
  'source-states',
  'sources-filter',
  'ordering',
  'card',
  'since-previous',
  'export',
];

export const SOURCES_CONTROLS = {
  // The box of the strip is sized by its content: a ResizeObserver on it that changes its own padding by a pixel each time it is told its size changed, which the engine answers with a loop error. Only that is seen: the box's width, the mode and the focus are what they were.
  'chips-thrash': {
    sections: ['sources-strip'],
    expected:
      /^sources-strip .*: the page raised \d+ ResizeObserver loop error\(s\) during the sweep/,
  },
  // The list of a query that was left is in the picker after the answer to the query that replaced it: the first row says a source of the other query.
  'picker-stale-response': {
    sections: ['sources-picker'],
    expected: /^sources-picker .*: stale answer: the list shows/,
  },
  // The picker asks for one page more than the catalog has: the call that no scroll made is in the feed's log of calls.
  'picker-unbounded-pages': {
    sections: ['sources-picker'],
    expected: /^sources-picker .*: paging: \d+ pages of the catalog were asked/,
  },
  // The chip of the source that failed draws no mark and says nothing in words (its tip and its description are gone).
  'failed-hidden': {
    sections: ['source-states'],
    expected: /^source-states .*: a failed source is hidden: its chip/,
  },
  // Every source is off and the level filter is on, and the list says only what the level says ("No lines match the filters." and "Clear filters").
  'empty-level-only': {
    sections: ['sources-filter'],
    expected: /^sources-filter .*: sources and level: the list says/,
  },
  // The rows of two sources are in the order they came in and not in the order of their times.
  'order-arrival': { sections: ['ordering'], expected: /^ordering .*: time order: / },
  // Two lines of one source change places: the one that came second is above the one that came first.
  'order-source-swap': { sections: ['ordering'], expected: /^ordering .*: a source's own order: / },
  // The log is read again with the level filter on All, the find field empty and the source that was turned off turned on again, as a host that forgot what the reader had set would leave it.
  'reopen-loses-filters': {
    sections: ['since-previous'],
    expected: /^since-previous .*: filters kept: /,
  },
  // The control of what is read is inert while the Tab key walks the filter row, as a control that is taken out of the Tab order by anything but a `tabindex` of -1 or `disabled` (which the check of its attributes reads) would be: the walk from the level filter reaches the strip's chip after Since.
  'previous-skipped': { sections: ['since-previous'], expected: /^since-previous .*: tab walk: / },
  // The JSON file is as a host that never wrote the origin of the engine's own lines would have written it: no `origin` in any object. (The control rewrites the file as it is read, in the page; the lines are not touched.)
  'export-origin-lost': { sections: ['export'], expected: /^export .*: json: origin: / },
};

/** The numbers of `many` the picker's words are made of (plugins/fixture/src/sourcesFeed.test.ts pins them): the catalog, the default rule's selection, and who streams, waits, fails, ends and is not openable at the start. */
const MANY = {
  total: 340,
  selected: 272,
  streaming: 20,
  waiting: 245,
  failed: 3,
  pending: 2,
  ended: 2,
  limit: 20,
  ceiling: 100,
  page: 50,
  units: 34,
  parts: 10,
};
/** The row has other things before the sources: a chip for each of six stands in a window this wide, and in a narrower one the summary button does. */
const CHIPS_WINDOW = { width: 2400, height: 900 };
const MANY_INDEX = 8;
const FEW_INDEX = 9;
const READS_INDEX = 10;
const NUMBER = new Intl.NumberFormat('en-US');
const n = (value) => NUMBER.format(value);

/** What the strip's summary button says of a session that streams `streaming` of its `selected` sources (of `total` when it is not told how many are selected: the host's words, `triggerText`). */
const triggerOf = ({ streaming, selected, total, waiting, limit, failed }) =>
  [
    `${n(streaming)} of ${n(selected ?? total)} sources`,
    ...(waiting > 0 ? [`${n(waiting)} more match (limit ${n(limit)})`] : []),
    ...(failed > 0 ? [`${n(failed)} failed`] : []),
  ].join(' · ');
/**
 * What the picker's footer says of the selection that is applied, of the `many` catalog (the host's words, `footerText`). Moved for the first real run of LOGS-MS (evidence 10-c-picker-limit-40-draft): the sentence that says the changes in the
 * dialog are not applied comes FIRST (it was the last words of a footer that was cut), the sentences are told apart by a full stop, and the footer wraps onto a second line instead of being cut.
 */
const footerOf = ({ selected, streaming, waiting, limit }, differs = false) =>
  `${differs ? 'Changes not applied. ' : ''}${[`${n(selected)} of ${n(MANY.total)} selected`, `${n(streaming)} stream`, ...(waiting > 0 ? [`${n(waiting)} more match`] : [])].join(', ')} (limit ${n(limit)})`;

const STRIP = '[data-log-session] [data-ov-part="source-chips"]';
const CHIP = `${STRIP} button[aria-pressed]`;
const DIALOG = '[role=dialog][aria-label="Sources"]';
const GRID = '[data-log-session] [role=grid]';
const TRIGGER = '[data-log-sources-picker]';
const RO_LISTENER = `(() => { window.__roLoops = []; window.addEventListener('error', (event) => { if (/ResizeObserver loop/.test(event.message)) window.__roLoops.push(event.message); }); })();`;

/**
 * The page of the section `export`: what Copy writes to the clipboard and what the host saves are kept (an anchor that carries a download is not followed: the file is read from its Blob), and the turn that the export gives up between two chunks of rows
 * can be made long. That turn is a message the export sends to itself over a channel it makes at its first turn (turn.ts), so a channel made while `window.__turnMs` is above 0 delivers its messages that many ms late. The probe sets it for the long
 * export only, so that the probe's pointer, which needs a few milliseconds between two presses, finds an export of three chunks still running; React's own channel (made when the page loaded) and every other are as they were.
 */
const EXPORT_SPY = `(() => {
  window.__copied = [];
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (text) => { window.__copied.push(text); } } });
  window.__saved = [];
  const blobs = new Map();
  const create = URL.createObjectURL.bind(URL);
  URL.createObjectURL = (blob) => { const address = create(blob); blobs.set(address, blob); return address; };
  HTMLAnchorElement.prototype.click = function () { window.__saved.push({ name: this.download, blob: blobs.get(this.href) ?? null }); };
  window.__turnMs = 0;
  const later = window.setTimeout.bind(window);
  const Channel = window.MessageChannel;
  window.MessageChannel = class extends Channel {
    constructor() {
      super();
      const ms = window.__turnMs;
      if (ms > 0) {
        const send = this.port2.postMessage.bind(this.port2);
        this.port2.postMessage = (message) => { later(() => send(message), ms); };
      }
    }
  };
})();`;

/** The lines the section writes, each from one of the first chips' sources: the three levels, and the characters that a JSON string and a line of text have to carry. */
const EXPORT_LINES = [
  { at: -30, text: 'exp-1 plain', level: 'info' },
  { at: -20, text: 'exp-2 "quoted" and a back\\slash', level: 'warn' },
  { at: -10, text: 'exp-3 ünï — ✓', level: 'error' },
];
/** The long log of the section's last check: three chunks of the export's 1,000 rows. */
const EXPORT_BULK = 2500;
const EXPORT_KEYS = 'time,level,source,label,labels,text';

/** Waits for two frames in the page: React has drawn what the last event changed and the engine has laid it out. */
const FRAMES = () =>
  new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));

/** The chips of the strip, in the order they are drawn, each as the page says it: its words, its state, whether it is pressed, its tip and description, whether it has a mark and which glyph. */
const READ_CHIPS = () => {
  const strip = document.querySelector('[data-log-session] [data-ov-part="source-chips"]');
  if (strip === null) return null;
  return {
    mode: strip.getAttribute('data-ov-mode'),
    trigger: strip.querySelector('button[aria-haspopup="dialog"]')?.textContent ?? null,
    chips: [...strip.querySelectorAll('button[aria-pressed]')].map((chip) => {
      const tip = chip.getAttribute('data-ov-tip') ?? '';
      const described = (chip.getAttribute('aria-describedby') ?? '')
        .split(' ')
        .filter(Boolean)
        .map((id) => document.getElementById(id)?.textContent ?? '')
        .join(' ');
      const mark = chip.querySelector('[class*="mark"]');
      return {
        id: tip.split('\n')[0],
        text: chip.querySelector('[class*="text"]')?.textContent ?? '',
        state: chip.getAttribute('data-ov-state'),
        pressed: chip.getAttribute('aria-pressed') === 'true',
        tip,
        described,
        mark: mark !== null,
        glyph: mark?.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph') ?? null,
      };
    }),
  };
};

/**
 * Every line of the log of the session on screen, read by scrolling its list from the top to the end (the list mounts a window of its rows), by the number of the entry: the source its cell names ('' for a marker row), its text,
 * and the clock. The list is left at its end, where a list that follows is.
 */
const READ_LOG = async () => {
  const grid = document.querySelector('[data-log-session] [role=grid]');
  const frames = () =>
    new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  const seen = new Map();
  const take = () => {
    for (const row of grid.querySelectorAll('[role=row][data-n]')) {
      const cells = [...row.querySelectorAll('[role=gridcell]')];
      seen.set(
        Number(row.getAttribute('data-n')),
        cells.length >= 4
          ? {
              source: cells[2].textContent ?? '',
              text: cells[3].textContent ?? '',
              clock: cells[0].textContent ?? '',
              level: row.getAttribute('data-ov-level') ?? '',
            }
          : { source: '', text: row.textContent ?? '', clock: '', level: '' },
      );
    }
  };
  grid.scrollTop = 0;
  await frames();
  take();
  for (
    let guard = 0;
    guard < 60 && grid.scrollTop + grid.clientHeight < grid.scrollHeight - 1;
    guard += 1
  ) {
    grid.scrollTop += Math.max(24, grid.clientHeight - 48);
    await frames();
    take();
  }
  grid.scrollTop = grid.scrollHeight;
  await frames();
  take();
  return [...seen].sort((a, b) => a[0] - b[0]).map(([entry, row]) => ({ n: entry, ...row }));
};

/** The picker's dialog as the page shows it, in one task. */
const READ_PICKER = () => {
  const dialog = document.querySelector('[role=dialog][aria-label="Sources"]');
  const trigger = document.querySelector('[data-log-sources-picker]');
  if (dialog === null) return { open: false, trigger: trigger?.textContent ?? null };
  const list = dialog.querySelector('[role=listbox][aria-label="Sources"]');
  const summary = [...dialog.querySelectorAll('span')].find(
    (one) =>
      one.children.length === 0 && /[\d,]+ selected, [\d,]+ stream/.test(one.textContent ?? ''),
  );
  const field = dialog.querySelector('input:not([type="search"])');
  return {
    open: true,
    trigger: trigger?.textContent ?? null,
    focus:
      document.activeElement?.matches('input[type="search"]') === true
        ? 'search'
        : (document.activeElement?.tagName ?? 'none'),
    live: dialog.querySelector('[aria-live="polite"]')?.textContent ?? '',
    filters: [...dialog.querySelectorAll('[role=group][aria-label="Filters"] button')].map(
      (button) => button.textContent ?? '',
    ),
    loaded: Number(list?.firstElementChild?.style.getPropertyValue('--_count') ?? -1),
    labels: [...(list?.querySelectorAll('[role=option]') ?? [])].map(
      (option) => option.querySelector('[class*="label"]')?.textContent ?? '',
    ),
    scroll:
      list === null
        ? null
        : { top: list.scrollTop, height: list.scrollHeight, client: list.clientHeight },
    tail: dialog.querySelector('[class*="tail"]')?.textContent ?? null,
    footer: summary?.textContent ?? null,
    // The first real run of LOGS-MS (evidence 10-c-picker-limit-40-draft): the footer was one line that cut what it did not fit ("10 more match (limi…"). It wraps now: no ellipsis and no line that never breaks.
    footerCut:
      summary === undefined
        ? null
        : getComputedStyle(summary).textOverflow === 'ellipsis' ||
          getComputedStyle(summary).whiteSpace === 'nowrap',
    buttons: [...dialog.querySelectorAll('button')].map(
      (button) => button.textContent?.trim() ?? '',
    ),
    limit: field?.value ?? null,
  };
};

const lists = (page) =>
  page.evaluate(() =>
    window.__fixtureLogs.catalogCalls
      .filter((call) => call.call === 'list')
      .map((call) => ({
        cursor: call.asked.cursor ?? null,
        text: call.asked.query?.text ?? '',
        answered: call.answered,
        aborted: call.aborted,
      })),
  );
const calls = (page, kind) =>
  page.evaluate(
    (one) =>
      window.__fixtureLogs.catalogCalls
        .filter((call) => call.call === one)
        .map((call) => ({ ...call.asked, answered: call.answered, aborted: call.aborted })),
    kind,
  );
const summaryOf = (page) => page.evaluate(() => window.__fixtureLogs.summary());

/**
 * The sections, over what the probe gives them: `fail` (the probe's: a line of what differs, which the control's pattern reads), `report`, the control that runs, the address of the host fixture and the probe's two waits (`ready`: the host
 * fixture's handles are there; `until`: a condition of the page, false when it did not come in time).
 */
export function createSourcesSections({ fail, report, control, url, ready, until }) {
  /** A page of the host fixture with the session `index` open and drawn; `init` is a script that runs before the page's own. */
  async function start(browser, viewport, origin, index, init) {
    const { page, context, errors } = await open(
      browser,
      url(origin),
      viewport,
      init === undefined ? {} : { init },
    );
    await ready(page);
    const id = await page.evaluate((one) => window.__logs.open(one), index);
    await page.waitForSelector(
      '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [role=grid]',
    );
    return { page, context, errors, id };
  }

  const finish = async (where, { context, errors }) => {
    for (const error of errors) fail(`errors ${where}`, error);
    await context.close();
  };

  // ---------------------------------------------------------------------------------------------------------------------------
  // The strip: chips while they fit, the summary when they do not.
  const STEP_PX = 10;
  /** The strip as it is after the row it sits in is capped at `cap` px wide (none: left as it is), read three frames later in one task: its mode, its box and what the box holds, where the focus is, and where the row and the controls beside the strip stand. */
  const STEP = async (cap) => {
    const box = document.querySelector('[data-log-session] [data-ov-part="source-chips"]');
    const row = box.parentElement;
    row.style.maxWidth = cap === null ? '' : `${cap}px`;
    await new Promise((resolve) =>
      requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(resolve))),
    );
    const rect = (element) => {
      const found = element.getBoundingClientRect();
      return [found.x, found.y, found.width, found.height].map(
        (value) => Math.round(value * 100) / 100,
      );
    };
    const chips = [...box.querySelectorAll('button[aria-pressed]')];
    const active = document.activeElement;
    const focus =
      active === null || !box.contains(active)
        ? `outside:${active?.tagName ?? 'none'}`
        : active.matches('button[aria-pressed]')
          ? 'chip'
          : active.matches('button[aria-haspopup="dialog"]')
            ? 'summary'
            : 'strip';
    const first = chips[0]?.getBoundingClientRect();
    const last = chips.at(-1)?.getBoundingClientRect();
    return {
      mode: box.getAttribute('data-ov-mode'),
      client: box.clientWidth,
      scroll: box.scrollWidth,
      chips: chips.length,
      trigger: box.querySelector('button[aria-haspopup="dialog"]')?.textContent ?? null,
      chipsWidth:
        first === undefined || last === undefined ? 0 : Math.round(last.right - first.left),
      focus,
      row: rect(row),
      box: rect(box),
      // What stands before the strip; the tools after it stand at the row's end, wherever that is.
      beside: [...row.children].slice(0, [...row.children].indexOf(box)).map(rect),
    };
  };

  async function sourcesStrip(browser, engine, viewportName, viewport, origin) {
    const where = `sources-strip ${engine} ${viewportName}`;
    const session = await start(browser, CHIPS_WINDOW, origin, FEW_INDEX, RO_LISTENER);
    const { page } = session;
    const step = (cap) => page.evaluate(STEP, cap);
    await page.evaluate(`window.__roLoops.length = 0`);
    const drawn = await until(
      page,
      () =>
        document.querySelectorAll(
          '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
        ).length === 6,
    );
    if (!drawn) {
      const [find, held] = await page.evaluate(() => {
        const group = document.querySelector('[data-log-session] [data-ov-part="source-chips"]')
          .parentElement.firstElementChild;
        return [
          group.getBoundingClientRect().width,
          group.lastElementChild.getBoundingClientRect().right -
            group.firstElementChild.getBoundingClientRect().left,
        ];
      });
      fail(
        where,
        `the strip drew no chip for each of the six sources in time (the find group is ${String(find)} px wide for ${String(held)} px of field and buttons)`,
      );
      return finish(where, session);
    }

    // The sources have written what they held and the strip's words are what they are going to be.
    await sleep(800);
    const natural = await step(null);
    if (natural.mode !== 'chips' || natural.chips !== 6 || natural.trigger !== null)
      fail(
        where,
        `natural width: the strip is ${JSON.stringify({ mode: natural.mode, chips: natural.chips, trigger: natural.trigger })} at a box of ${String(natural.client)} px, wanted the six chips and no summary button`,
      );
    const needed = natural.chipsWidth;
    if (natural.client < needed || natural.scroll > natural.client + 1)
      fail(
        where,
        `natural width: the box is ${String(natural.client)} px and the chips need ${String(needed)} px (${String(natural.scroll)} px of content): the probe's sweep starts from chips that fit`,
      );
    // The control `chips-thrash`: a box whose size changes the page's own answer to being told its size, which the engine reports as a loop.
    if (control === 'chips-thrash') {
      await page.evaluate(() => {
        const box = document.querySelector('[data-log-session] [data-ov-part="source-chips"]');
        let told = 0;
        new ResizeObserver(() => {
          told += 1;
          box.style.paddingRight = told % 2 === 0 ? '0px' : '1px';
        }).observe(box);
      });
    }

    await page.locator(CHIP).first().focus();
    const floor = Math.max(needed - 160, 160);
    const capOf = (box) => natural.row[2] - (natural.client - box);
    const down = [];
    for (let box = natural.client - STEP_PX; box >= floor; box -= STEP_PX) down.push(box);
    const up = [];
    for (let box = (down.at(-1) ?? floor) + STEP_PX; box < natural.client; box += STEP_PX)
      up.push(box);
    const steps = [];
    for (const box of down) steps.push({ way: 'down', want: box, ...(await step(capOf(box))) });
    for (const box of up) steps.push({ way: 'up', want: box, ...(await step(capOf(box))) });
    steps.push({ way: 'up', want: natural.client, ...(await step(null)) });
    const loops = await page.evaluate(() => window.__roLoops.length);

    const said = (read) => `${read.way} at a box of ${String(read.client)} px`;
    const cut = steps.filter((read) => read.mode === 'chips' && read.scroll > read.client + 1);
    if (cut.length > 0)
      fail(
        where,
        `chips: ${String(cut.length)} of ${String(steps.length)} steps show chips that are cut (${said(cut[0])}: ${String(cut[0].scroll)} px of content in ${String(cut[0].client)} px)`,
      );
    const early = steps.filter(
      (read) => read.way === 'down' && read.mode === 'summary' && read.client >= needed + 8,
    );
    if (early.length > 0)
      fail(
        where,
        `summary: the summary shows while the chips fit (${said(early[0])}, the chips need ${String(needed)} px)`,
      );
    const late = steps.filter(
      (read) => read.way === 'up' && read.mode === 'summary' && read.client >= needed + 24 + 8,
    );
    if (late.length > 0)
      fail(
        where,
        `summary: the chips did not come back though they fit with the room that is kept (${said(late[0])}, the chips need ${String(needed)} px and 24 px)`,
      );
    const lowest = steps.filter((read) => read.way === 'down' && read.mode === 'summary');
    if (lowest.length === 0)
      fail(
        where,
        `summary: the box was narrowed to ${String(steps.filter((read) => read.way === 'down').at(-1)?.client)} px, under what the chips need (${String(needed)} px), and the strip never showed the summary`,
      );
    const flips = (way) =>
      steps.filter(
        (read, index) =>
          read.way === way && (index === 0 ? natural.mode : steps[index - 1].mode) !== read.mode,
      ).length;
    if (flips('down') !== 1 || flips('up') !== 1)
      fail(
        where,
        `flips: the strip changed mode ${String(flips('down'))} time(s) going down and ${String(flips('up'))} going up, wanted once each`,
      );
    const left = steps.find((read) => read.way === 'down' && read.mode === 'summary');
    const back = steps.find((read) => read.way === 'up' && read.mode === 'chips');
    if (left !== undefined && back !== undefined && back.client - left.client < 16)
      fail(
        where,
        `hysteresis: the chips left at a box of ${String(left.client)} px and came back at ${String(back.client)} px, wanted 24 px of room between the two`,
      );
    const lost = steps.filter(
      (read) => read.focus !== (read.mode === 'chips' ? 'chip' : 'summary'),
    );
    if (lost.length > 0)
      fail(
        where,
        `focus: the keyboard focus was on ${lost[0].focus} in ${lost[0].mode} mode (${said(lost[0])}), wanted the chip and then the summary button, in the strip, across each change`,
      );
    const moved = steps.filter(
      (read) =>
        JSON.stringify(read.beside) !== JSON.stringify(natural.beside) ||
        read.row[3] !== natural.row[3] ||
        read.box[3] !== natural.box[3] ||
        read.box[1] !== natural.box[1],
    );
    if (moved.length > 0)
      fail(
        where,
        `row: the controls beside the strip or the row's height moved (${said(moved[0])}: ${JSON.stringify(moved[0].beside)} and a row ${String(moved[0].row[3])} px high, were ${JSON.stringify(natural.beside)} and ${String(natural.row[3])} px)`,
      );
    const words = steps.filter(
      (read) => read.mode === 'summary' && !/^\d+ of 6 sources/.test(read.trigger ?? ''),
    );
    if (words.length > 0)
      fail(
        where,
        `summary: the summary button says ${JSON.stringify(words[0].trigger)} (${said(words[0])}), wanted "N of 6 sources" first`,
      );
    if (loops > 0)
      fail(
        where,
        `the page raised ${String(loops)} ResizeObserver loop error(s) during the sweep, wanted none`,
      );
    report['sources-strip'][`${engine} ${viewportName}`] = {
      natural: { box: natural.client, chips: needed },
      steps: steps.length,
      leftAt: left?.client ?? null,
      backAt: back?.client ?? null,
      hysteresis: left === undefined || back === undefined ? null : back.client - left.client,
      loops,
    };
    await finish(where, session);
  }

  // ---------------------------------------------------------------------------------------------------------------------------
  // The picker: search, a dimension, pages on scroll, select all matching, Apply, and the words of the footer.
  async function sourcesPicker(browser, engine, viewportName, viewport, origin) {
    const where = `sources-picker ${engine} ${viewportName}`;
    const session = await start(browser, viewport, origin, MANY_INDEX);
    const { page } = session;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    const reading = () => page.evaluate(READ_PICKER);
    const settled = (text) =>
      until(
        page,
        (wanted) =>
          document.querySelector('[role=dialog][aria-label="Sources"] [aria-live="polite"]')
            ?.textContent === wanted,
        text,
      );
    const field = page.locator(`${DIALOG} input[type="search"]`);
    const opened = await until(
      page,
      () => document.querySelector('[data-log-sources-picker]') !== null,
    );
    ok(opened, 'the strip drew no summary button in time');
    const wanted = {
      total: MANY.total,
      selected: MANY.selected,
      streaming: MANY.streaming,
      waiting: MANY.waiting,
      failed: MANY.failed,
      limit: MANY.limit,
    };
    const shown = await reading();
    ok(
      shown.trigger === triggerOf(wanted),
      `words: the summary button says ${JSON.stringify(shown.trigger)}, wanted ${JSON.stringify(triggerOf(wanted))}`,
    );
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));

    // open: the dialog, the keyboard in its search field, the first page of the catalog and the counts that come with it, the footer.
    await page.locator(TRIGGER).click();
    await page.waitForSelector(DIALOG);
    ok(
      await settled(`${n(MANY.total)} match`),
      'open: the first query of the catalog did not settle in time',
    );
    const first = await reading();
    ok(
      first.focus === 'search',
      `open: the keyboard is on ${first.focus} when the dialog opens, wanted its search field`,
    );
    ok(
      first.loaded === MANY.page && first.labels[0] === 'unit-01/part-a',
      `open: the list holds ${String(first.loaded)} rows and starts at ${JSON.stringify(first.labels[0])}, wanted the first page of ${String(MANY.page)} from unit-01/part-a`,
    );
    ok(
      JSON.stringify(first.filters) === JSON.stringify(['Unit', 'Part', 'Any state']),
      `open: the filters are ${JSON.stringify(first.filters)}, wanted Unit, Part and Any state`,
    );
    ok(
      first.footer ===
        footerOf({
          selected: MANY.selected,
          streaming: MANY.streaming,
          waiting: MANY.waiting,
          limit: MANY.limit,
        }),
      `footer: the footer says ${JSON.stringify(first.footer)} before anything is chosen, wanted ${JSON.stringify(footerOf({ selected: MANY.selected, streaming: MANY.streaming, waiting: MANY.waiting, limit: MANY.limit }))}`,
    );
    ok(
      first.buttons.includes(`Select all ${n(MANY.total)} matching`) &&
        first.buttons.includes(`Raise limit to ${n(MANY.ceiling)}`),
      `footer: the buttons are ${JSON.stringify(first.buttons)}, wanted Select all ${n(MANY.total)} matching and Raise limit to ${n(MANY.ceiling)}`,
    );
    ok(
      first.footerCut === false,
      `footer: the footer is one line that is cut (the page says ${String(first.footerCut)}), wanted a footer that wraps and cuts nothing`,
    );
    const firstCalls = await lists(page);
    ok(
      firstCalls.length === 1 && firstCalls[0].cursor === null && firstCalls[0].text === '',
      `open: the catalog was asked ${JSON.stringify(firstCalls)} when the dialog opened, wanted one page from the start with no text`,
    );

    // search: the catalog narrows to the text, with its count and the button that selects what matches.
    await field.fill('unit-07');
    ok(await settled('10 match'), 'search: "unit-07" did not settle on 10 matches in time');
    const searched = await reading();
    ok(
      searched.loaded === 10 && searched.labels.every((label) => label.startsWith('unit-07/')),
      `search: "unit-07" lists ${JSON.stringify(searched.labels.slice(0, 3))} of ${String(searched.loaded)} rows, wanted the ten sources of unit-07`,
    );
    ok(
      searched.buttons.includes('Select all 10 matching'),
      `search: the buttons are ${JSON.stringify(searched.buttons)}, wanted Select all 10 matching`,
    );

    // stale: a query is asked and answers late, the text changes, and the answer of the first (the feed does not look at its signal) comes when the second is on the screen: it is not shown.
    await field.fill('');
    ok(
      await settled(`${n(MANY.total)} match`),
      'stale answer: the empty query did not settle in time',
    );
    await page.evaluate(() => window.__fixtureLogs.slowNext(1500, true));
    await field.fill('unit-0');
    const asked = await until(page, () =>
      window.__fixtureLogs.catalogCalls.some(
        (call) => call.call === 'list' && call.asked.query?.text === 'unit-0',
      ),
    );
    ok(asked, 'stale answer: the picker did not ask for "unit-0" in time');
    await field.fill('unit-07');
    ok(await settled('10 match'), 'stale answer: "unit-07" did not settle on 10 matches in time');
    const late = await until(
      page,
      () =>
        window.__fixtureLogs.catalogCalls.some(
          (call) => call.call === 'list' && call.asked.query?.text === 'unit-0' && call.answered,
        ),
      undefined,
      8000,
    );
    const stale = (await lists(page)).find((call) => call.text === 'unit-0');
    // Without the late answer, or with one that was not cut, the check proves nothing: that is a failure of its own, which the control does not look for.
    ok(
      late && stale?.aborted === true,
      `stale answer: the feed answered "unit-0" ${late ? 'before the picker had left it' : 'never'} (${JSON.stringify(stale)}): the check needs an answer that comes after the query was left`,
    );
    await sleep(300);
    const after = await page.evaluate((plant) => {
      const dialog = document.querySelector('[role=dialog][aria-label="Sources"]');
      // The control `picker-stale-response`: the first row of the list says a source of the query that was left.
      if (plant)
        dialog.querySelector(
          '[role=listbox][aria-label="Sources"] [role=option] [class*="label"]',
        ).textContent = 'unit-01/part-a';
      const list = dialog.querySelector('[role=listbox][aria-label="Sources"]');
      const found = {
        labels: [...list.querySelectorAll('[role=option]')].map(
          (option) => option.querySelector('[class*="label"]')?.textContent ?? '',
        ),
        loaded: Number(list.firstElementChild.style.getPropertyValue('--_count')),
        live: dialog.querySelector('[aria-live="polite"]')?.textContent ?? '',
      };
      return found;
    }, control === 'picker-stale-response');
    ok(
      after.labels.length > 0 &&
        after.labels.every((label) => label.startsWith('unit-07/')) &&
        after.loaded === 10 &&
        after.live === '10 match',
      `stale answer: the list shows ${JSON.stringify(after.labels.slice(0, 2))} of ${String(after.loaded)} rows and says ${JSON.stringify(after.live)} after the answer to a query that was left came in, wanted the ten sources of unit-07`,
    );
    await field.fill('');
    ok(await settled(`${n(MANY.total)} match`), 'search: the empty query did not settle in time');

    // facet: the twenty most frequent values of a dimension with their counts, more of them on request, and a choice narrows the list.
    await page.locator(`${DIALOG} button`, { hasText: /^Unit$/ }).click();
    await page.waitForSelector('[role=dialog][aria-label="Unit"]');
    const facet = () =>
      page.evaluate(() => {
        const popup = document.querySelector('[role=dialog][aria-label="Unit"]');
        if (popup === null) return null;
        return {
          options: [...popup.querySelectorAll('[role=option]')].map(
            (option) => option.textContent ?? '',
          ),
          buttons: [...popup.querySelectorAll('button')].map(
            (button) => button.textContent?.trim() ?? '',
          ),
          search: popup.querySelector('input[type="search"]') !== null,
        };
      });
    const values = await facet();
    ok(
      values !== null &&
        values.options.length === 20 &&
        values.options[0] === 'unit-0110' &&
        values.buttons.includes('More values'),
      `facet: the dimension lists ${String(values?.options.length)} values starting ${JSON.stringify(values?.options[0])} with ${JSON.stringify(values?.buttons)}, wanted its twenty most frequent (unit-01 with 10 sources) and "More values"`,
    );
    await page
      .locator('[role=dialog][aria-label="Unit"] button', { hasText: 'More values' })
      .click();
    const countOfValues = (count) =>
      until(
        page,
        (wanted) =>
          document
            .querySelector('[role=dialog][aria-label="Unit"] [role=listbox]')
            ?.firstElementChild?.style.getPropertyValue('--_count') === wanted,
        String(count),
      );
    ok(await countOfValues(34), 'facet: "More values" did not list all 34 values in time');
    const valueCalls = await calls(page, 'facetValues');
    ok(
      valueCalls.length === 2 &&
        valueCalls[0].cursor === undefined &&
        typeof valueCalls[1].cursor === 'string',
      `facet: the values were asked ${JSON.stringify(valueCalls.map((call) => call.cursor ?? null))}, wanted a first page and then one from the cursor it gave`,
    );
    const search = page.locator('[role=dialog][aria-label="Unit"] input[type="search"]');
    await search.fill('unit-3');
    ok(await countOfValues(5), 'facet: "unit-3" did not narrow the values to five in time');
    await search.fill('unit-12');
    ok(await countOfValues(1), 'facet: "unit-12" did not narrow the values to one in time');
    await page.locator('[role=dialog][aria-label="Unit"] [role=option]').first().click();
    ok(await settled('10 match'), 'facet: choosing unit-12 did not settle on 10 matches in time');
    const chosen = await reading();
    ok(
      chosen.labels.length > 0 &&
        chosen.labels.every((label) => label.startsWith('unit-12/')) &&
        chosen.filters.includes('Unit: unit-12'),
      `facet: choosing unit-12 lists ${JSON.stringify(chosen.labels.slice(0, 2))} with the filters ${JSON.stringify(chosen.filters)}, wanted only its sources and the button saying "Unit: unit-12"`,
    );
    await page
      .locator('[role=dialog][aria-label="Unit"] button', { hasText: 'Clear Unit' })
      .click();
    ok(
      await settled(`${n(MANY.total)} match`),
      'facet: clearing the dimension did not bring the whole catalog back in time',
    );
    await page.keyboard.press('Escape');
    await page.waitForSelector('[role=dialog][aria-label="Unit"]', { state: 'detached' });

    // paging: one page is asked for when the dialog opens and the next each time the list is scrolled to its end, up to the last, which has no cursor after it, and no page is asked for after it.
    await page.keyboard.press('Escape');
    await page.waitForSelector(DIALOG, { state: 'detached' });
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));
    await page.locator(TRIGGER).click();
    await page.waitForSelector(DIALOG);
    ok(
      await settled(`${n(MANY.total)} match`),
      'paging: the reopened dialog did not settle in time',
    );
    const loadedOf = () =>
      page.evaluate(() =>
        Number(
          document
            .querySelector('[role=listbox][aria-label="Sources"]')
            ?.firstElementChild?.style.getPropertyValue('--_count') ?? -1,
        ),
      );
    const loaded = [await loadedOf()];
    for (let guard = 0; guard < 10; guard += 1) {
      await page.evaluate(() => {
        const list = document.querySelector('[role=listbox][aria-label="Sources"]');
        list.scrollTop = list.scrollHeight;
      });
      const grew = await until(
        page,
        (previous) =>
          Number(
            document
              .querySelector('[role=listbox][aria-label="Sources"]')
              ?.firstElementChild?.style.getPropertyValue('--_count') ?? -1,
          ) > previous,
        loaded.at(-1),
        1500,
      );
      if (!grew) break;
      loaded.push(await loadedOf());
    }

    ok(
      JSON.stringify(loaded) === JSON.stringify([50, 100, 150, 200, 250, 300, 340]),
      `paging: the list held ${JSON.stringify(loaded)} rows after the open and each scroll to its end, wanted 50, 100, 150, 200, 250, 300 and 340 (the catalog)`,
    );
    await page.evaluate(() => {
      const list = document.querySelector('[role=listbox][aria-label="Sources"]');
      list.scrollTop = list.scrollHeight;
    });
    await sleep(500);
    // The control `picker-unbounded-pages`: a page was asked for after the last, which no scroll made.
    if (control === 'picker-unbounded-pages')
      await page.evaluate(() =>
        window.__fixtureLogs.catalogCalls.push({
          call: 'list',
          asked: { query: { text: '', where: [] }, cursor: '["unit-34/part-j","unit-34/part-j"]' },
          answered: true,
          aborted: false,
        }),
      );
    const paged = await lists(page);
    if (control === 'picker-unbounded-pages')
      await page.evaluate(() => window.__fixtureLogs.catalogCalls.pop());
    ok(
      paged.length === 7 &&
        paged[0].cursor === null &&
        paged.slice(1).every((call) => typeof call.cursor === 'string') &&
        new Set(paged.map((call) => call.cursor)).size === 7,
      `paging: ${String(paged.length)} pages of the catalog were asked for ${String(MANY.total)} sources that seven of ${String(MANY.page)} hold, each from the cursor of the page before: ${JSON.stringify(paged.map((call) => call.cursor))}`,
    );

    // select all matching and Apply: what the footer says before and after, what the feed was told, and how many stream at the limit that was raised.
    await field.fill('unit-07');
    ok(await settled('10 match'), 'select all: "unit-07" did not settle on 10 matches in time');
    await page.getByRole('button', { name: 'Select all 10 matching', exact: true }).click();
    const drafted = await reading();
    const base = {
      selected: MANY.selected,
      streaming: MANY.streaming,
      waiting: MANY.waiting,
      limit: MANY.limit,
    };
    ok(
      drafted.footer === footerOf(base, true),
      `footer: with the ten sources of unit-07 chosen and not applied the footer says ${JSON.stringify(drafted.footer)}, wanted ${JSON.stringify(footerOf(base, true))}`,
    );
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));
    await page.getByRole('button', { name: 'Apply', exact: true }).click();
    await page.waitForSelector(DIALOG, { state: 'detached' });
    const told = await until(page, () =>
      window.__fixtureLogs.catalogCalls.some((call) => call.call === 'select' && call.answered),
    );
    ok(told, 'apply: the feed was not told of the selection in time');
    const selects = await calls(page, 'select');
    ok(
      selects.length === 1 &&
        JSON.stringify(selects[0].selection) ===
          JSON.stringify({
            rules: [{ defaultsOnly: true }, { text: 'unit-07' }],
            include: [],
            exclude: [],
          }) &&
        selects[0].limit === MANY.limit,
      `apply: the feed was told ${JSON.stringify(selects.map((call) => ({ selection: call.selection, limit: call.limit })))}, wanted one selection of the defaults and a rule for the text unit-07, at the limit of ${String(MANY.limit)}`,
    );
    const applied = {
      selected: MANY.selected + 2,
      streaming: MANY.streaming,
      waiting: MANY.waiting + 2,
      limit: MANY.limit,
    };
    const drawnApplied = await until(
      page,
      (text) => document.querySelector('[data-log-sources-picker]')?.textContent === text,
      triggerOf({ ...applied, total: MANY.total, failed: MANY.failed }),
    );
    ok(
      drawnApplied,
      `apply: the summary button says ${JSON.stringify((await reading()).trigger)} after the selection was applied, wanted ${JSON.stringify(triggerOf({ ...applied, total: MANY.total, failed: MANY.failed }))} (the two sources of unit-07 outside the defaults wait)`,
    );
    const kept = await page.evaluate(
      () => document.activeElement?.matches('[data-log-sources-picker]') === true,
    );
    ok(kept, 'apply: the keyboard is not on the summary button after the dialog closed');
    await page.locator(TRIGGER).click();
    await page.waitForSelector(DIALOG);
    ok(
      await settled(`${n(MANY.total)} match`),
      'apply: the reopened dialog did not settle in time',
    );
    const reopened = await reading();
    ok(
      reopened.footer === footerOf(applied),
      `footer: after Apply the footer says ${JSON.stringify(reopened.footer)}, wanted ${JSON.stringify(footerOf(applied))}`,
    );
    await page
      .getByRole('button', { name: `Raise limit to ${n(MANY.ceiling)}`, exact: true })
      .click();
    const raised = await reading();
    ok(
      raised.limit === String(MANY.ceiling) && raised.footer === footerOf(applied, true),
      `footer: after "Raise limit to ${n(MANY.ceiling)}" the limit field says ${JSON.stringify(raised.limit)} and the footer ${JSON.stringify(raised.footer)}, wanted ${String(MANY.ceiling)} and ${JSON.stringify(footerOf(applied, true))}`,
    );
    await page.getByRole('button', { name: 'Apply', exact: true }).click();
    await page.waitForSelector(DIALOG, { state: 'detached' });
    const fed = await summaryOf(page);
    const wide = {
      total: MANY.total,
      selected: MANY.selected + 2,
      streaming: MANY.ceiling,
      waiting: fed?.waiting ?? -1,
      failed: MANY.failed,
      limit: MANY.ceiling,
    };
    ok(
      fed?.streaming === MANY.ceiling &&
        fed.limit === MANY.ceiling &&
        fed.waiting === MANY.waiting + 2 - (MANY.ceiling - MANY.streaming),
      `apply: the feed counts ${JSON.stringify(fed)} after the limit was raised to ${String(MANY.ceiling)}, wanted ${String(MANY.ceiling)} streaming and ${String(MANY.waiting + 2 - (MANY.ceiling - MANY.streaming))} waiting`,
    );
    ok(
      await until(
        page,
        (text) => document.querySelector('[data-log-sources-picker]')?.textContent === text,
        triggerOf(wide),
      ),
      `apply: the summary button says ${JSON.stringify((await reading()).trigger)} after the limit was raised, wanted ${JSON.stringify(triggerOf(wide))}`,
    );
    report['sources-picker'][`${engine} ${viewportName}`] = {
      trigger: shown.trigger,
      first: { rows: first.loaded, footer: first.footer },
      paged: loaded,
      lists: paged.length,
      applied: selects[0],
      raised: wide,
    };
    await finish(where, session);
  }

  // ---------------------------------------------------------------------------------------------------------------------------
  // What a source is doing and says it is: never by colour alone.
  const CHIP_STATES = [
    ['u1/a', 'streaming', undefined],
    ['u1/b', 'failed', 'Failed: Forbidden: reading this source is not allowed'],
    ['u1/c', 'ended', 'Ended: The source finished'],
    ['u2/a', 'streaming', undefined],
    ['u2/b', 'pending', 'Pending: No instance to read yet'],
    ['u2/c', 'waiting', 'Waiting: limit 2 reached'],
  ];

  async function sourceStates(browser, engine, viewportName, viewport, origin) {
    const where = `source-states ${engine} ${viewportName}`;
    const few = await start(browser, CHIPS_WINDOW, origin, FEW_INDEX);
    const { page } = few;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    ok(
      await until(
        page,
        () =>
          document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ).length === 6,
      ),
      'the strip drew no chip for each of the six sources in time',
    );
    await sleep(800);
    let read = await page.evaluate(READ_CHIPS);
    // The control `failed-hidden`: the chip of the source that failed draws no mark and says nothing in words (its tip is its name only, which is how the probe knows the chip, and its description is empty).
    if (control === 'failed-hidden') {
      await page.evaluate(() => {
        const chip = [
          ...document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ),
        ].find((one) => one.getAttribute('data-ov-state') === 'failed');
        chip.querySelector('[class*="mark"]')?.remove();
        chip.setAttribute('data-ov-tip', (chip.getAttribute('data-ov-tip') ?? '').split('\n')[0]);
        for (const id of (chip.getAttribute('aria-describedby') ?? '').split(' '))
          if (id !== '') document.getElementById(id).textContent = '';
        chip.removeAttribute('aria-describedby');
      });
      read = await page.evaluate(READ_CHIPS);
    }

    ok(
      read.mode === 'chips' &&
        JSON.stringify(read.chips.map((chip) => [chip.id, chip.state])) ===
          JSON.stringify(CHIP_STATES.map(([id, state]) => [id, state])),
      `chips: the strip draws ${JSON.stringify(read.chips.map((chip) => [chip.id, chip.state]))} in ${read.mode} mode, wanted a chip for each of the six sources, in the states ${JSON.stringify(CHIP_STATES.map(([id, state]) => `${id} ${state}`))}`,
    );
    const glyphs = new Map();
    for (const [id, state, said] of CHIP_STATES) {
      const chip = read.chips.find((one) => one.id === id);
      if (chip === undefined) continue;
      glyphs.set(state, chip.glyph);
      if (said === undefined) {
        ok(
          !chip.mark && chip.described === '',
          `states: the chip of ${id}, which streams, draws a mark (${String(chip.glyph)}) or a description (${JSON.stringify(chip.described)}): a source that streams is the chip being pressed`,
        );
      } else if (state === 'failed') {
        ok(
          chip.mark &&
            chip.glyph !== null &&
            chip.tip === `${id}\n${said}` &&
            chip.described === said,
          `a failed source is hidden: its chip draws a mark ${JSON.stringify(chip.glyph)}, has the tip ${JSON.stringify(chip.tip)} and the description ${JSON.stringify(chip.described)}, wanted a mark, the tip ${JSON.stringify(`${id}\n${said}`)} and that description`,
        );
      } else {
        ok(
          chip.mark &&
            chip.glyph !== null &&
            chip.tip === `${id}\n${said}` &&
            chip.described === said,
          `states: the chip of ${id} (${state}) draws a mark ${JSON.stringify(chip.glyph)}, has the tip ${JSON.stringify(chip.tip)} and the description ${JSON.stringify(chip.described)}, wanted a mark, the tip ${JSON.stringify(`${id}\n${said}`)} and that description`,
        );
      }
    }

    const ink = await page
      .locator('[data-log-session] [data-ov-part="source-chips"] button[aria-pressed="true"]')
      .evaluateAll((chips) =>
        Object.fromEntries(
          chips.map((chip) => [
            chip.getAttribute('data-ov-state'),
            getComputedStyle(chip.querySelector('[class*="text"]')).color,
          ]),
        ),
      );
    ok(
      ink.streaming !== undefined && ink.pending === ink.streaming && ink.waiting === ink.streaming,
      `states: selected pending and waiting chips use ordinary selected text ink; found ${JSON.stringify(ink)}`,
    );

    // The states that mean different things have glyphs that differ, so that no state is told by its colour: a source that waits (the clock), one that ended (stopped) and one that failed (the error).
    const marks = ['waiting', 'ended', 'failed'].map((state) => glyphs.get(state));
    ok(
      control === 'failed-hidden' || new Set(marks).size === 3,
      `states: waiting, ended and failed are drawn with the glyphs ${JSON.stringify(marks)}, wanted three that differ`,
    );
    // A source that is gone from the catalog stays listed, as removed, with its mark and its lines, for as long as the log holds them.
    const before = (await page.evaluate(READ_LOG)).filter((row) => row.source === 'u1 · a').length;
    await page.evaluate(() => window.__fixtureLogs.removeSource('u1/a'));
    ok(
      await until(page, () =>
        [
          ...document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ),
        ].some((chip) => chip.getAttribute('data-ov-state') === 'removed'),
      ),
      'removed: the chip of the source that was removed never said removed',
    );
    const gone = (await page.evaluate(READ_CHIPS)).chips.find((chip) => chip.state === 'removed');
    ok(
      gone !== undefined &&
        gone.id === 'u1/a' &&
        gone.mark &&
        gone.tip === 'u1/a\nRemoved' &&
        gone.described === 'Removed',
      `states: the chip of the source that was removed is ${JSON.stringify(gone)}, wanted u1/a with a mark, the tip "u1/a\\nRemoved" and the description "Removed"`,
    );
    // The line that says it was removed comes with the rest of the lines the list holds back for their order, so it is waited for.
    let after = [];
    for (let tries = 0; tries < 20; tries += 1) {
      after = (await page.evaluate(READ_LOG)).filter((row) => row.source === 'u1 · a');
      if (after.some((row) => /removed/.test(row.text))) break;
      await sleep(250);
    }

    ok(
      after.length > before && after.some((row) => /removed/.test(row.text)),
      `states: the log holds ${String(after.length)} lines of the source that was removed (it held ${String(before)}), wanted them all and a line that says it was removed`,
    );
    await page.evaluate(() => window.__fixtureLogs.stopSources());
    report['source-states'][`${engine} ${viewportName}`] = {
      chips: read.chips.map((chip) => `${chip.id} ${chip.state}${chip.mark ? ' +mark' : ''}`),
      glyphs: Object.fromEntries(glyphs),
      ink,
      removed: gone?.tip ?? null,
    };
    await finish(where, few);

    // The picker's rows say their state in a word, with the reason in their tip, for a catalog the strip cannot draw as chips.
    const many = await start(browser, viewport, origin, MANY_INDEX);
    const { page: big } = many;
    const bigOk = (condition, what) => {
      if (!condition) fail(where, what);
    };
    bigOk(
      await until(big, () => document.querySelector('[data-log-sources-picker]') !== null),
      'the strip drew no summary button in time',
    );
    await big.evaluate(() => window.__fixtureLogs.removeSource('unit-05/part-a'));
    await sleep(500);
    await big.locator(TRIGGER).click();
    await big.waitForSelector(DIALOG);
    const rowsOf = () =>
      big.evaluate(() =>
        [...document.querySelectorAll('[role=listbox][aria-label="Sources"] [role=option]')].map(
          (option) => ({
            label: option.querySelector('[class*="label"]')?.textContent ?? '',
            state: option.querySelector('[class*="state"]')?.textContent ?? '',
            glyph:
              option
                .querySelector('[class*="state"] [data-ov-glyph]')
                ?.getAttribute('data-ov-glyph') ?? null,
            tip: option.getAttribute('data-ov-tip'),
          }),
        ),
      );
    const wantedRows = [
      ['Failed', FAILED_ROWS, 'Failed: Forbidden: reading this source is not allowed'],
      ['Waiting', null, 'Waiting: limit 20 reached'],
      ['Pending', ['unit-02/part-g', 'unit-04/part-a'], 'Pending: No instance to read yet'],
      ['Ended', ['unit-01/part-e', 'unit-02/part-f'], 'Ended: The source finished'],
      ['Removed', ['unit-05/part-a'], null],
    ];
    const seen = {};
    for (const [word, labels, tip] of wantedRows) {
      await big.locator(`${DIALOG} button`, { hasText: /^(Any state|\d+ selected)$/ }).click();
      await big.getByRole('option', { name: word, exact: true }).click();
      await big.keyboard.press('Escape');
      const text =
        word === 'Waiting' ? `${n(MANY.waiting - 1)} match` : `${String(labels?.length)} match`;
      bigOk(
        await until(
          big,
          (said) =>
            document.querySelector('[role=dialog][aria-label="Sources"] [aria-live="polite"]')
              ?.textContent === said,
          text,
        ),
        `rows: the state filter ${word} did not settle on ${text} in time`,
      );
      const rows = await rowsOf();
      seen[word] = rows.length;
      bigOk(
        rows.length > 0 &&
          rows.every(
            (row) => row.state === word && row.glyph !== null && (tip === null || row.tip === tip),
          ) &&
          (labels === null ||
            JSON.stringify(rows.map((row) => row.label)) === JSON.stringify(labels)),
        `states: the rows of the state ${word} are ${JSON.stringify(rows.slice(0, 2))}, wanted rows that say ${word} in a word and a glyph${tip === null ? '' : ` with the tip ${JSON.stringify(tip)}`}${labels === null ? '' : ` for ${JSON.stringify(labels)}`}`,
      );
      // The filter is taken off for the next state.
      await big.locator(`${DIALOG} button`, { hasText: /^1 selected$/ }).click();
      await big.getByRole('option', { name: word, exact: true }).click();
      await big.keyboard.press('Escape');
      await sleep(150);
    }

    report['source-states'][`${engine} ${viewportName} picker`] = seen;
    await finish(where, many);
  }

  const FAILED_ROWS = ['unit-01/part-c', 'unit-02/part-b', 'unit-03/part-d'];

  // ---------------------------------------------------------------------------------------------------------------------------
  // Turning a source off hides its lines; every source off is a list that says so.
  const OFF_WORDS = 'No lines from the shown sources';
  /** The count of the lines of each source in a log read by `READ_LOG`. */
  const bySource = (rows) => {
    const counts = {};
    for (const row of rows) counts[row.source] = (counts[row.source] ?? 0) + 1;
    return counts;
  };

  async function sourcesFilter(browser, engine, viewportName, viewport, origin) {
    const where = `sources-filter ${engine} ${viewportName}`;
    const session = await start(browser, CHIPS_WINDOW, origin, FEW_INDEX);
    const { page } = session;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    const chip = (id) => page.locator(`${CHIP}[data-ov-tip^="${id}"]`);
    ok(
      await until(
        page,
        () =>
          document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ).length === 6,
      ),
      'the strip drew no chip for each of the six sources in time',
    );
    await sleep(1200);
    // The sources go quiet, so that what the log holds is what it is counted from.
    await page.evaluate(() => window.__fixtureLogs.stopSources());
    await sleep(300);
    const full = bySource(await page.evaluate(READ_LOG));
    ok(
      ['u1 · a', 'u2 · a', 'u1 · c'].every((source) => (full[source] ?? 0) >= 6),
      `the log holds ${JSON.stringify(full)}, wanted at least six lines of u1 · a, u2 · a and u1 · c (their replay) before a source is turned off`,
    );
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));

    // off: the chip is off at once, the feed is told after the pause, and the lines of that source are not in the log; the lines of the others are.
    await chip('u1/a').click();
    ok(
      await until(page, () =>
        window.__fixtureLogs.catalogCalls.some((call) => call.call === 'select' && call.answered),
      ),
      'off: the feed was not told that a source was turned off in time',
    );
    const told = await calls(page, 'select');
    ok(
      told.length === 1 && JSON.stringify(told[0].selection.exclude) === JSON.stringify(['u1/a']),
      `off: the feed was told ${JSON.stringify(told.map((call) => call.selection))}, wanted one selection that leaves u1/a out`,
    );
    ok(
      await until(page, () =>
        [
          ...document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ),
        ].some(
          (one) =>
            one.getAttribute('data-ov-tip') === 'u1/a' &&
            one.getAttribute('data-ov-state') === 'available' &&
            one.getAttribute('aria-pressed') === 'false',
        ),
      ),
      'off: the chip of the source that was turned off is not off and only in the catalog',
    );
    const hidden = bySource(await page.evaluate(READ_LOG));
    ok(
      (hidden['u1 · a'] ?? 0) === 0 &&
        hidden['u2 · a'] === full['u2 · a'] &&
        hidden['u1 · c'] === full['u1 · c'],
      `off: the log holds ${JSON.stringify(hidden)} with u1/a turned off, wanted none of its ${String(full['u1 · a'])} lines and the ${JSON.stringify({ 'u2 · a': full['u2 · a'], 'u1 · c': full['u1 · c'] })} of the others`,
    );
    // on: what it had comes back, and the line that says it resumed.
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));
    await chip('u1/a').click();
    ok(
      await until(page, () =>
        window.__fixtureLogs.catalogCalls.some((call) => call.call === 'select' && call.answered),
      ),
      'on: the feed was not told that the source was turned on again in time',
    );
    ok(
      await until(page, () =>
        [
          ...document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ),
        ].some(
          (one) =>
            one.getAttribute('data-ov-tip') === 'u1/a' &&
            one.getAttribute('aria-pressed') === 'true' &&
            one.getAttribute('data-ov-state') === 'streaming',
        ),
      ),
      'on: the chip of the source is not on and streaming again',
    );
    await sleep(300);
    const backRows = await page.evaluate(READ_LOG);
    const back = bySource(backRows);
    ok(
      (back['u1 · a'] ?? 0) === full['u1 · a'] + 1 &&
        backRows.some((row) => row.source === 'u1 · a' && row.text === 'resumed'),
      `on: the log holds ${String(back['u1 · a'])} lines of u1 · a, wanted the ${String(full['u1 · a'])} it had and one that says it resumed`,
    );

    // every source off: the list says so and offers the choice, whatever the level filter says, and the offer puts the keyboard on the chips.
    for (
      let pressed = await page.locator(`${CHIP}[aria-pressed="true"]`).count();
      pressed > 0;
      pressed -= 1
    )
      await page.locator(`${CHIP}[aria-pressed="true"]`).first().click();
    ok(
      await until(
        page,
        () =>
          [...document.querySelectorAll('[data-log-session] [role=status]')].some((one) =>
            one.textContent?.includes('No lines from the shown sources'),
          ),
        undefined,
        8000,
      ),
      'every source off: the list never said that no line is from the shown sources',
    );
    await page.getByRole('radio', { name: 'Error+' }).click();
    await sleep(300);
    // The control `empty-level-only`: the list says only what the level says.
    const empty = await page.evaluate((plant) => {
      const overlay = [...document.querySelectorAll('[data-log-session] [role=status]')].find(
        (one) => /^No lines/.test(one.textContent ?? ''),
      );
      if (overlay === undefined) return { text: '', buttons: [] };
      const words = overlay.firstChild;
      const action = overlay.querySelector('button');
      const was = { text: words?.textContent ?? '', action: action?.textContent ?? '' };
      if (plant && words !== null && action !== null) {
        words.textContent = 'No lines match the filters.';
        action.textContent = 'Clear filters';
      }

      const read = {
        text: words?.textContent ?? '',
        buttons: [...overlay.querySelectorAll('button')].map((button) => button.textContent ?? ''),
      };
      // The fault is undone as soon as it is read: the steps after it press the page's own offer.
      if (plant && words !== null && action !== null) {
        words.textContent = was.text;
        action.textContent = was.action;
      }

      return read;
    }, control === 'empty-level-only');
    ok(
      empty.text === OFF_WORDS &&
        JSON.stringify(empty.buttons) === JSON.stringify(['Choose sources']),
      `sources and level: the list says ${JSON.stringify(empty.text)} with ${JSON.stringify(empty.buttons)} while every source is off and the level filter is Error, wanted ${JSON.stringify(OFF_WORDS)} with "Choose sources" (the sources come before the level)`,
    );
    await page.getByRole('radio', { name: 'All' }).click();
    await page.getByRole('button', { name: 'Choose sources' }).click();
    const focus = await page.evaluate(() =>
      document.activeElement?.closest('[data-ov-part="source-chips"]') !== null &&
      document.activeElement?.matches('button[aria-pressed]')
        ? 'chip'
        : (document.activeElement?.tagName ?? 'none'),
    );
    ok(
      focus === 'chip',
      `every source off: "Choose sources" left the keyboard on ${focus}, wanted a chip of the strip`,
    );
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));
    await chip('u2/a').click();
    ok(
      await until(
        page,
        () =>
          ![...document.querySelectorAll('[data-log-session] [role=status]')].some((one) =>
            one.textContent?.includes('No lines from the shown sources'),
          ),
        undefined,
        8000,
      ),
      'every source off: the list still says that no line is from the shown sources after one was turned on',
    );
    ok(
      await until(page, () =>
        window.__fixtureLogs.catalogCalls.some((call) => call.call === 'select' && call.answered),
      ),
      'every source off: the feed was not told that a source was turned on in time',
    );
    await page.evaluate(() => window.__fixtureLogs.stopSources());
    await sleep(400);
    const some = bySource(await page.evaluate(READ_LOG));
    ok(
      (some['u2 · a'] ?? 0) > 0 && (some['u1 · a'] ?? 0) === 0,
      `every source off: with u2/a turned on the log holds ${JSON.stringify(some)}, wanted the lines of u2 · a and none of u1 · a`,
    );

    // refused: the feed says no; the source is back on, the lines are shown, and the strip says why.
    await page.evaluate(() => window.__fixtureLogs.refuseSelect('The sources are read only'));
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));
    await chip('u2/a').click();
    ok(
      await until(
        page,
        () =>
          (
            document.querySelector('[data-log-session] [aria-label="Session status"]')
              ?.textContent ?? ''
          ).includes('The sources were not changed: The sources are read only.'),
        undefined,
        8000,
      ),
      'refused: the strip never said that the sources were not changed',
    );
    ok(
      await until(page, () =>
        [
          ...document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ),
        ].some(
          (one) =>
            one.getAttribute('data-ov-tip') === 'u2/a' &&
            one.getAttribute('aria-pressed') === 'true',
        ),
      ),
      'refused: the chip of the source is not back on after the feed refused to turn it off',
    );
    const kept = bySource(await page.evaluate(READ_LOG));
    ok(
      (kept['u2 · a'] ?? 0) === some['u2 · a'],
      `refused: the log holds ${String(kept['u2 · a'])} lines of u2 · a, wanted the ${String(some['u2 · a'])} it held (a change the feed refused hid nothing)`,
    );
    await page.evaluate(() => window.__fixtureLogs.refuseSelect(undefined));
    report['sources-filter'][`${engine} ${viewportName}`] = { full, hidden, back, empty, some };
    await finish(where, session);
  }

  // ---------------------------------------------------------------------------------------------------------------------------
  // The order the lines of several sources come out in.
  const ORDERED = [
    { source: 'unit-01/part-a', at: -400, text: 'ord-a1' },
    { source: 'unit-01/part-a', at: -360, text: 'ord-a2' },
    { source: 'unit-01/part-b', at: -390, text: 'ord-b1' },
    { source: 'unit-01/part-b', at: -370, text: 'ord-b2' },
    // Older than the line of its own source before it: it keeps its place after it.
    { source: 'unit-01/part-b', at: -395, text: 'ord-b3' },
  ];

  /** What the two controls of this section put the five lines in: the order they came in, and the order of their times with the two last lines of one source changing places. */
  const PLANTED = {
    'order-arrival': ['ord-a1', 'ord-a2', 'ord-b1', 'ord-b2', 'ord-b3'],
    'order-source-swap': ['ord-a1', 'ord-b1', 'ord-b3', 'ord-b2', 'ord-a2'],
  };

  async function ordering(browser, engine, viewportName, viewport, origin) {
    const where = `ordering ${engine} ${viewportName}`;
    const session = await start(browser, viewport, origin, MANY_INDEX);
    const { page } = session;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    ok(
      await until(
        page,
        () =>
          Number(
            document
              .querySelector('[data-log-session] [role=grid]')
              ?.getAttribute('aria-rowcount') ?? 0,
          ) > 60,
        undefined,
        15000,
      ),
      'the first screen of the log never filled in time',
    );
    // The sources go quiet and what they wrote is shown, so that the five lines of the check are the last, written in one batch (one frame reads them all, and the hold puts them in order).
    await page.evaluate(() => window.__fixtureLogs.stopSources());
    await sleep(700);
    await page.evaluate((lines) => window.__fixtureLogs.write(lines), ORDERED);
    const drawn = await until(
      page,
      () =>
        ['ord-a1', 'ord-a2', 'ord-b1', 'ord-b2', 'ord-b3'].every((text) =>
          [...document.querySelectorAll('[data-log-session] [role=grid] [role=row][data-n]')].some(
            (row) => row.textContent?.endsWith(text),
          ),
        ),
      undefined,
      8000,
    );
    ok(drawn, 'the five lines of the check were not drawn in time');
    await sleep(300);
    // The rows in the order they are in the list. A control puts the five in another order in the page right before they are read, each in the place of another of the five (nothing else of the page changes): `order-arrival` in the order they came in, `order-source-swap` with the two last lines of one source changing places.
    const order = await page.evaluate((arrangement) => {
      const lines = () => [
        ...document.querySelectorAll('[data-log-session] [role=grid] [role=row][data-n]'),
      ];
      const textOf = (row) => row.textContent?.match(/ord-[ab]\d$/)?.[0] ?? '';
      if (arrangement !== null) {
        const targets = arrangement.map((text) => lines().find((row) => textOf(row) === text));
        const slots = lines()
          .filter((row) => targets.includes(row))
          .map((row) => {
            const slot = document.createComment('');
            row.before(slot);
            return slot;
          });
        slots.forEach((slot, index) => slot.after(targets[index]));
        for (const slot of slots) slot.remove();
      }

      return lines()
        .map(textOf)
        .filter((text) => text !== '');
    }, PLANTED[control] ?? null);
    const at = (text) => order.indexOf(text);
    const arrangement = JSON.stringify(order);
    ok(order.length === 5, `the five lines of the check are ${arrangement} in the list`);
    ok(
      at('ord-a1') < at('ord-b1') && at('ord-b1') < at('ord-a2') && at('ord-b2') < at('ord-a2'),
      `time order: the lines of two sources that came in as a1 a2 b1 b2 b3, written at -400 -360 -390 -370 -395 ms, are in the list as ${arrangement}, wanted a1 b1 b2 b3 a2 (b1 and b2 are older than a2 and come before it)`,
    );
    ok(
      at('ord-b1') < at('ord-b2') && at('ord-b2') < at('ord-b3') && at('ord-a1') < at('ord-a2'),
      `a source's own order: the lines of the sources are in the list as ${arrangement}, wanted a1 before a2 and b1, b2 and b3 in the order they came in (b3 is written older than b2 and stays after it)`,
    );
    report.ordering[`${engine} ${viewportName}`] = { order };
    await finish(where, session);
  }

  // ---------------------------------------------------------------------------------------------------------------------------
  // The hover card of the session: the host's fact for its sources.
  async function card(browser, engine, viewportName, viewport, origin) {
    const where = `card ${engine} ${viewportName}`;
    const session = await start(browser, viewport, origin, MANY_INDEX);
    const { page, id } = session;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    ok(
      await until(page, () => document.querySelector('[data-log-sources-picker]') !== null),
      'the strip drew no summary button in time',
    );
    const read = async () => {
      await page.mouse.move(1, 1);
      await sleep(400);
      const box = await page
        .locator(`[data-shell-part="sessionTab"][data-tab-id="${id}"] [role=tab]`)
        .boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 2 });
      const shown = await until(
        page,
        () =>
          document.querySelector('[popover]:popover-open [data-shell-part="sessionCard"]') !== null,
        undefined,
        6000,
      );
      if (!shown) return null;
      return page.evaluate(() => {
        const content = document.querySelector(
          '[popover]:popover-open [data-shell-part="sessionCard"]',
        );
        // The facts are the pairs of the card that sit between the resource and the state: a label and its words.
        return {
          text: content.innerText.replace(/\s+/g, ' '),
          facts: [...content.querySelectorAll('dt')].map((term) => [
            term.textContent ?? '',
            term.nextElementSibling?.textContent ?? '',
          ]),
        };
      });
    };
    const said = (found) => found?.facts.find(([label]) => label === 'Sources')?.[1] ?? null;
    const words = ({ streaming, selected, failed }) =>
      `${n(streaming)} of ${n(selected)} streaming${failed > 0 ? ` · ${n(failed)} failed` : ''}`;
    const wanted = (summary) =>
      words({
        streaming: summary.streaming,
        selected: summary.selected ?? summary.total,
        failed: summary.failed,
      });
    let found = await read();
    ok(found !== null, 'no card opened on the session');
    const start_ = await summaryOf(page);
    ok(
      said(found) === wanted(start_) &&
        said(found) ===
          words({ streaming: MANY.streaming, selected: MANY.selected, failed: MANY.failed }),
      `the card says ${JSON.stringify(said(found))} of its sources (${JSON.stringify(found?.facts)}), wanted ${JSON.stringify(words({ streaming: MANY.streaming, selected: MANY.selected, failed: MANY.failed }))}, as the feed counts them`,
    );
    ok(
      found !== null &&
        found.facts.map(([label]) => label).indexOf('Sources') >= 0 &&
        found.facts.map(([label]) => label).indexOf('Sources') < found.facts.length,
      `the card has the facts ${JSON.stringify(found?.facts.map(([label]) => label))}, wanted one that says Sources`,
    );
    // A source that fails and one that is removed: the card is made again when it opens, and says what the feed says now.
    await page.mouse.move(1, 1);
    await page.evaluate(() => window.__fixtureLogs.failSource('unit-01/part-a'));
    await sleep(500);
    found = await read();
    const failed = await summaryOf(page);
    ok(
      said(found) === wanted(failed) && failed.failed === MANY.failed + 1,
      `the card says ${JSON.stringify(said(found))} after a source failed, wanted ${JSON.stringify(wanted(failed))} (${String(MANY.failed + 1)} failed)`,
    );
    await page.mouse.move(1, 1);
    await page.evaluate(() => window.__fixtureLogs.removeSource('unit-05/part-a'));
    await sleep(500);
    found = await read();
    const removed = await summaryOf(page);
    ok(
      said(found) === wanted(removed) && removed.total === MANY.total - 1,
      `the card says ${JSON.stringify(said(found))} after a source was removed, wanted ${JSON.stringify(wanted(removed))} of ${String(MANY.total - 1)}`,
    );
    await page.mouse.move(1, 1);
    report.card[`${engine} ${viewportName}`] = { facts: found?.facts };
    await finish(where, session);
  }

  // ---------------------------------------------------------------------------------------------------------------------------
  // Since and Previous: shown for a feed that declares them, and the log is read again in the same tab when the reader changes one.
  const ROOT = '[data-shell-part="panelBody"]:not([hidden]) [data-log-session]';
  /** One control says how the log is read, and its menu has the ranges and the previous reading. */
  const READS = `${ROOT} [data-log-reads]`;
  const NO_PREVIOUS = 'No previous instance';
  const EVERY_ENDED = `Every source has ended: ${NO_PREVIOUS}`;
  const FIND = `${ROOT} input[aria-label="Search logs"]`;

  /** The session on screen as the page says it, in one task: the two controls, the strip's note, the level and find filters, the words the list says in place of lines, and the tabs. */
  const READ_READS = () => {
    const root = document.querySelector(
      '[data-shell-part="panelBody"]:not([hidden]) [data-log-session]',
    );
    if (root === null) return null;
    const described = (element) =>
      (element.getAttribute('aria-describedby') ?? '')
        .split(' ')
        .filter(Boolean)
        .map((id) => document.getElementById(id)?.textContent ?? '')
        .join(' ');
    const control = (element) =>
      element === null
        ? null
        : {
            text: element.textContent ?? '',
            label: element.getAttribute('data-ov-menu-label'),
            previous: element.closest('[data-previous]') !== null,
            disabled: element.getAttribute('aria-disabled'),
            tabindex: element.tabIndex,
            described: described(element),
          };
    return {
      reads: control(root.querySelector('[data-log-reads]')),
      options: root.querySelector('[data-ov-part="read-options"]') !== null,
      note: root.querySelector('[aria-label="Session status"] [role=status]')?.textContent ?? '',
      unread: root.querySelector('[data-ov-part="log-unread"]')?.textContent ?? '',
      find: root.querySelector('input[aria-label="Search logs"]')?.value ?? null,
      level:
        root.querySelector('[role=radiogroup][aria-label="Minimum level"] [aria-checked="true"]')
          ?.textContent ?? null,
      empty: [...root.querySelectorAll('[role=status]')]
        .filter((one) => one.closest('[aria-label="Session status"]') === null)
        .map((one) => one.textContent ?? '')
        .filter((text) => /^(No lines|Every source)/.test(text)),
      tabs: [...document.querySelectorAll('[data-shell-part="sessionTab"]')].map((tab) => [
        tab.getAttribute('data-tab-id'),
        tab.querySelector('[role=tab]')?.textContent ?? '',
      ]),
    };
  };

  /** The options each open of the `reads` set received, as plain data: the time in ms, the previous reading, the limit and the selection's exclusions. */
  const opensOf = (page) =>
    page.evaluate(() =>
      window.__fixtureLogs.opens.map((one) => ({
        since: one.since === undefined ? null : one.since.getTime(),
        previous: one.previous ?? null,
        limit: one.limit ?? null,
        exclude: one.selection?.exclude ?? null,
      })),
    );

  /** The menu, opened and one choice pressed. */
  const chooseSince = async (page, label) => {
    await page.locator(READS).click();
    await page.getByRole('menuitemradio', { name: label, exact: true }).click();
  };

  async function sincePrevious(browser, engine, viewportName, viewport, origin) {
    const where = `since-previous ${engine} ${viewportName}`;
    // The sessions that declare neither option have neither control (and no row for them).
    const bare = await start(browser, viewport, origin, 0);
    const absent = {};
    for (const [name, index] of [
      ['app', 0],
      ['many', MANY_INDEX],
      ['few', FEW_INDEX],
    ]) {
      const shown =
        index === 0 ? bare.id : await bare.page.evaluate((one) => window.__logs.open(one), index);
      await bare.page.waitForSelector(
        `[data-shell-part="panelBody"]:not([hidden]) [data-log-session="${shown}"] [role=grid]`,
      );
      await sleep(600);
      const read = await bare.page.evaluate(READ_READS);
      absent[name] = read === null ? null : { reads: read.reads, options: read.options };
      if (read === null || read.reads !== null || read.options)
        fail(
          where,
          `absent: the session ${name}, whose feed declares neither Since nor Previous, shows ${JSON.stringify(absent[name])} in its filter row, wanted no control and no row for them`,
        );
    }

    await finish(where, bare);

    const session = await start(browser, CHIPS_WINDOW, origin, READS_INDEX);
    const { page, id } = session;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    const chip = (name) => page.locator(`${CHIP}[data-ov-tip^="${name}"]`);
    ok(
      await until(
        page,
        () =>
          document.querySelectorAll(
            '[data-log-session] [data-ov-part="source-chips"] button[aria-pressed]',
          ).length === 3,
      ),
      'the strip drew no chip for each of the three sources in time',
    );
    const idle = async () =>
      until(
        page,
        () =>
          ![
            ...document.querySelectorAll(
              '[data-shell-part="panelBody"]:not([hidden]) [data-log-reads]',
            ),
          ].some((one) => one.hasAttribute('aria-disabled')),
      );
    ok(await idle(), 'Since and Previous were still unavailable when the log had started');
    await sleep(800);

    // a feed that declares both: the controls, in the words the plugin gave.
    const first = await page.evaluate(READ_READS);
    await page.locator(READS).click();
    const offered = await page
      .locator('[role=menu] :is([role=menuitemradio], [role=menuitemcheckbox])')
      .evaluateAll((items) => items.map((item) => item.textContent));
    await page.keyboard.press('Escape');
    ok(
      first.options &&
        first.reads?.text === 'Latest lines' &&
        first.reads.label === 'What is read' &&
        !first.reads.previous &&
        JSON.stringify(offered) ===
          JSON.stringify([
            'Latest lines',
            'Last 5 minutes',
            'Last 15 minutes',
            'Last hour',
            'Last 6 hours',
            'Last 24 hours',
            'Previous run',
          ]),
      `present: the filter row of a feed that declares Since and Previous shows ${JSON.stringify(first.reads)} with ${JSON.stringify(offered)}, wanted "Latest lines" and a menu of the ranges and "Previous run"`,
    );

    // what the reader sets before the log is read again: the minimum level, a find text, and a source turned off.
    await page.getByRole('radio', { name: 'Warn+', exact: true }).click();
    await page.locator(FIND).fill('read');
    await page.evaluate(() => window.__fixtureLogs.catalogCalls.splice(0));
    await chip('u1/a').click();
    ok(
      await until(page, () =>
        window.__fixtureLogs.catalogCalls.some((call) => call.call === 'select' && call.answered),
      ),
      'the feed was not told that u1/a was turned off in time',
    );
    await sleep(1000);
    const before = await page.evaluate(READ_READS);
    const rowsBefore = await page.evaluate(READ_LOG);
    ok(
      rowsBefore.length >= 4 && rowsBefore.every((row) => row.text.startsWith('[read 1] ')),
      `the log of the first read holds ${JSON.stringify(rowsBefore.map((row) => row.text).slice(0, 3))}, wanted lines of "[read 1]" (at least four of the levels the filter keeps)`,
    );

    // Since: the log is read again, in the same tab.
    const chose = Date.now();
    await chooseSince(page, 'Last 5 minutes');
    ok(
      await until(page, () => window.__fixtureLogs.opens.length === 2),
      'since: the feed was not opened again after "Last 5 minutes" was chosen',
    );
    ok(
      await until(
        page,
        () =>
          (document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [aria-label="Session status"] [role=status]',
          )?.textContent ?? '') !== '',
      ),
      'since: the strip never said that the log was read again',
    );
    await idle();
    await sleep(1200);
    let opens = await opensOf(page);
    const second = opens[1];
    ok(
      second !== undefined &&
        second.since !== null &&
        Math.abs(second.since - (chose - 5 * 60_000)) < 20_000 &&
        second.previous !== true &&
        second.limit === 3 &&
        JSON.stringify(second.exclude) === JSON.stringify(['u1/a']),
      `since: the feed was opened with ${JSON.stringify(second)}, wanted the time five minutes before the choice (${String(chose - 5 * 60_000)}), no previous reading, the limit 3 and the selection that leaves u1/a out`,
    );
    const afterSince = await page.evaluate(READ_READS);
    ok(
      JSON.stringify(afterSince.tabs) === JSON.stringify(before.tabs) &&
        afterSince.tabs.some(([tab, text]) => tab === id && text.includes('orders-api/reads')),
      `since: the tabs are ${JSON.stringify(afterSince.tabs)} after the log was read again, wanted ${JSON.stringify(before.tabs)} (the same tab, with its id and its title)`,
    );
    ok(
      afterSince.note === 'Read again: last 5 minutes' &&
        afterSince.reads?.text === 'Last 5 minutes',
      `since: the strip says ${JSON.stringify(afterSince.note)} and the control ${JSON.stringify(afterSince.reads?.text)}, wanted "Read again: last 5 minutes" and "Last 5 minutes"`,
    );
    const rowsAfter = await page.evaluate(READ_LOG);
    ok(
      rowsAfter.length >= 4 && rowsAfter.every((row) => row.text.startsWith('[read 2] ')),
      `since: the list holds ${JSON.stringify(
        rowsAfter
          .map((row) => row.text)
          .filter((text) => !text.startsWith('[read 2] '))
          .slice(0, 3),
      )} besides the lines of the new read, wanted the lines of "[read 2]" only (${String(rowsAfter.length)} rows)`,
    );

    // The control `reopen-loses-filters`: what the page says of the filters is what a host that forgot them says (the level filter on All, the find field empty, the chip of the source that was turned off pressed), for the time of the read.
    if (control === 'reopen-loses-filters') {
      await page.evaluate(() => {
        const root = document.querySelector(
          '[data-shell-part="panelBody"]:not([hidden]) [data-log-session]',
        );
        const radios = [
          ...root.querySelectorAll('[role=radiogroup][aria-label="Minimum level"] [role=radio]'),
        ];
        const find = root.querySelector('input[aria-label="Search logs"]');
        const chip = root.querySelector(
          '[data-ov-part="source-chips"] button[data-ov-tip^="u1/a"]',
        );
        const was = {
          checked: radios.map((radio) => radio.getAttribute('aria-checked')),
          find: find.value,
          pressed: chip.getAttribute('aria-pressed'),
        };
        radios.forEach((radio) =>
          radio.setAttribute('aria-checked', radio.textContent === 'All' ? 'true' : 'false'),
        );
        find.value = '';
        chip.setAttribute('aria-pressed', 'true');
        window.__undoLoss = () => {
          radios.forEach((radio, index) => radio.setAttribute('aria-checked', was.checked[index]));
          find.value = was.find;
          chip.setAttribute('aria-pressed', was.pressed);
        };
      });
    }

    const kept = await page.evaluate(READ_READS);
    const hidden = await chip('u1/a').getAttribute('aria-pressed');
    if (control === 'reopen-loses-filters') await page.evaluate(() => window.__undoLoss());
    const rowsKept = await page.evaluate(READ_LOG);
    ok(
      kept.level === 'Warn+' &&
        kept.find === 'read' &&
        hidden === 'false' &&
        !rowsKept.some((row) => row.source === 'a') &&
        rowsKept.length > 0 &&
        rowsKept.every((row) => row.source === '' || row.level === 'warn' || row.level === 'error'),
      `filters kept: after the log was read again the level filter says ${JSON.stringify(kept.level)}, the find field ${JSON.stringify(kept.find)}, the chip of u1/a is pressed ${JSON.stringify(hidden)} and the list holds ${JSON.stringify([...new Set(rowsKept.map((row) => `${row.source}:${row.level}`))])}, wanted "Warn+", "read", u1/a not pressed and only warnings and errors of the other sources`,
    );

    // A reopen the plugin cannot make: the lines stay, the control is as it was, and the strip says why.
    const rowsHeld = await page.evaluate(READ_LOG);
    await page.evaluate(() => window.__fixtureLogs.failNextOpen('This range is not kept'));
    const triedAt = Date.now();
    await chooseSince(page, 'Last hour');
    ok(
      await until(page, () => window.__fixtureLogs.opens.length === 3),
      'failed: the plugin was not asked to open the log again after "Last hour" was chosen',
    );
    ok(
      await until(page, () =>
        (
          document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [aria-label="Session status"] [role=status]',
          )?.textContent ?? ''
        ).startsWith('The log was not read again'),
      ),
      'failed: the strip never said that the log was not read again',
    );
    await idle();
    await sleep(500);
    opens = await opensOf(page);
    const failed = await page.evaluate(READ_READS);
    const rowsFailed = await page.evaluate(READ_LOG);
    const heldTexts = new Set(rowsFailed.map((row) => row.text));
    ok(
      failed.note === 'The log was not read again: This range is not kept.',
      `failed: the strip says ${JSON.stringify(failed.note)}, wanted "The log was not read again: This range is not kept."`,
    );
    ok(
      opens[2] !== undefined &&
        opens[2].since !== null &&
        Math.abs(opens[2].since - (triedAt - 60 * 60_000)) < 20_000,
      `failed: the plugin was asked for ${JSON.stringify(opens[2])}, wanted the time an hour before the choice`,
    );
    ok(
      rowsHeld.length > 0 &&
        rowsHeld.every((row) => heldTexts.has(row.text)) &&
        rowsFailed.every((row) => row.text.startsWith('[read 2] ')),
      `failed: the list holds ${String(rowsFailed.length)} lines (${JSON.stringify([...heldTexts].filter((text) => !text.startsWith('[read 2] ')).slice(0, 2))} of another read), wanted the ${String(rowsHeld.length)} lines of the read it had and none of another`,
    );
    ok(
      JSON.stringify(failed.tabs) === JSON.stringify(before.tabs) &&
        failed.reads?.text === 'Last 5 minutes' &&
        failed.reads.disabled === null &&
        !failed.reads.previous,
      `failed: the tabs are ${JSON.stringify(failed.tabs)}, Since says ${JSON.stringify(failed.reads?.text)} and Previous is pressed ${String(failed.reads?.previous)}, wanted the same tab, "Last 5 minutes" and the controls as they were, available`,
    );

    // A new read that fails while it is starting (the hook `failNextStart`: the feed is made and says it is starting for as long as the check holds it, then fails with a cause). While it starts the old lines stay drawn, the face says the range that was asked for
    // and both controls are off with their reason (Tab stops all the same); when it fails the controls are as they were, the old lines are still there and the strip says why, for a while: the note goes away on its own.
    const rowsToStart = await page.evaluate(READ_LOG);
    await page.evaluate(() => {
      window.__fixtureLogs.hold(true);
      window.__fixtureLogs.failNextStart('The unit is not ready');
    });
    await chooseSince(page, 'Last 15 minutes');
    ok(
      await until(page, () => window.__fixtureLogs.opens.length === 4),
      'starting: the plugin was not asked to open the log again after "Last 15 minutes" was chosen',
    );
    await page.evaluate(() => window.__fixtureLogs.hold(false));
    const offSelector = [
      '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [data-log-reads]',
    ];
    ok(
      await until(
        page,
        (selectors) =>
          selectors.every(
            (one) => document.querySelector(one)?.getAttribute('aria-disabled') === 'true',
          ),
        offSelector,
      ),
      'starting: Since and Previous were not off while the new read started',
    );
    const starting = await page.evaluate(READ_READS);
    const rowsStarting = await page.evaluate(READ_LOG);
    const toStart = new Set(rowsStarting.map((row) => row.text));
    ok(
      starting.reads?.text.startsWith('Last 15 minutes') &&
        starting.reads.disabled === 'true' &&
        starting.reads.described.includes('The log is connecting') &&
        starting.reads.tabindex >= 0,
      `starting: while the new read starts Since says ${JSON.stringify(starting.reads?.text)} (${JSON.stringify(starting.reads?.described)}) and Previous is ${String(starting.reads?.previous)} (${String(starting.reads?.previous)}), wanted "Last 15 minutes", both off with "The log is connecting" and both still Tab stops`,
    );
    ok(
      rowsToStart.length > 0 &&
        rowsToStart.every((row) => toStart.has(row.text)) &&
        rowsStarting.every((row) => row.text.startsWith('[read 2] ')),
      `starting: the list holds ${String(rowsStarting.length)} lines (${JSON.stringify([...toStart].filter((text) => !text.startsWith('[read 2] ')).slice(0, 2))} of another read) while the new read starts, wanted the ${String(rowsToStart.length)} lines of the read it had and none of another`,
    );
    await page.evaluate(() => window.__fixtureLogs.endHeld());
    ok(
      await until(page, () =>
        (
          document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [aria-label="Session status"] [role=status]',
          )?.textContent ?? ''
        ).startsWith('The log was not read again'),
      ),
      'starting: the strip never said that the log was not read again when the new read failed',
    );
    const noteSeenAt = Date.now();
    await idle();
    const startFailed = await page.evaluate(READ_READS);
    const rowsStartFailed = await page.evaluate(READ_LOG);
    ok(
      startFailed.note === 'The log was not read again: The unit is not ready.',
      `starting: the strip says ${JSON.stringify(startFailed.note)} when the new read failed, wanted "The log was not read again: The unit is not ready." (the cause the feed gave)`,
    );
    ok(
      startFailed.reads?.text === 'Last 5 minutes' &&
        startFailed.reads.disabled === null &&
        !startFailed.reads.previous &&
        JSON.stringify(startFailed.tabs) === JSON.stringify(before.tabs),
      `starting: after the new read failed Since says ${JSON.stringify(startFailed.reads?.text)} (off: ${String(startFailed.reads?.disabled)}) and Previous is pressed ${String(startFailed.reads?.previous)} (off: ${String(startFailed.reads?.previous)}), the tabs are ${JSON.stringify(startFailed.tabs)}, wanted "Last 5 minutes", both on and Previous not pressed, and the same tab`,
    );
    ok(
      rowsStartFailed.length > 0 &&
        rowsToStart.every((row) => rowsStartFailed.some((one) => one.text === row.text)) &&
        rowsStartFailed.every((row) => row.text.startsWith('[read 2] ')),
      `starting: after the new read failed the list holds ${String(rowsStartFailed.length)} lines, wanted the ${String(rowsToStart.length)} lines it had and none of another read`,
    );
    ok(
      (await opensOf(page)).length === 4,
      'starting: the plugin was asked to open the log more than once for the one choice',
    );

    // The note goes away on its own, after the 8 s the strip keeps what it says of a reading: waited for as a condition of the page, and not for a time.
    ok(
      await until(
        page,
        () =>
          (document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [aria-label="Session status"] [role=status]',
          )?.textContent ?? '') === '',
        undefined,
        15_000,
      ),
      'note: the strip still said that the log was not read again 15 s after it was said',
    );
    const lasted = Date.now() - noteSeenAt;
    ok(
      lasted >= 6500,
      `note: the strip took the word that the log was not read again away after ${String(lasted)} ms, wanted it kept for about 8 s (not less than 6.5 s)`,
    );

    // The range that is checked is pressed again: the log is read again, from a time worked out now (the 8 s that passed are in it), and the note says so.
    const pressedAgain = Date.now();
    await chooseSince(page, 'Last 5 minutes');
    ok(
      await until(page, () => window.__fixtureLogs.opens.length === 5),
      'again: the feed was not opened again when the range that is checked was pressed',
    );
    ok(
      await until(
        page,
        () =>
          (document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [aria-label="Session status"] [role=status]',
          )?.textContent ?? '') !== '',
      ),
      'again: the strip never said that the log was read again',
    );
    await idle();
    await sleep(1000);
    opens = await opensOf(page);
    const again = await page.evaluate(READ_READS);
    const rowsAgain = await page.evaluate(READ_LOG);
    ok(
      opens[4] !== undefined &&
        opens[4].since !== null &&
        Math.abs(opens[4].since - (pressedAgain - 5 * 60_000)) < 20_000 &&
        opens[1].since !== null &&
        opens[4].since - opens[1].since >= 6000,
      `again: the feed was opened with ${JSON.stringify(opens[4])}, wanted the time five minutes before this press (${String(pressedAgain - 5 * 60_000)}) and not the one the first choice made (${String(opens[1]?.since)})`,
    );
    ok(
      again.note === 'Read again: last 5 minutes' &&
        again.reads?.text === 'Last 5 minutes' &&
        rowsAgain.length > 0 &&
        rowsAgain.every((row) => row.text.startsWith('[read 5] ')),
      `again: the strip says ${JSON.stringify(again.note)}, Since says ${JSON.stringify(again.reads?.text)} and the list holds ${JSON.stringify([...new Set(rowsAgain.map((row) => row.text.slice(0, 8)))])}, wanted "Read again: last 5 minutes", "Last 5 minutes" and the lines of "[read 5]" only`,
    );

    // Previous: one source has no previous instance and says so.
    const previousAt = Date.now();
    await page.locator(READS).click();
    await page.getByRole('menuitemcheckbox', { name: 'Previous run', exact: true }).click();
    ok(
      await until(page, () => window.__fixtureLogs.opens.length === 6),
      'previous: the feed was not opened again after Previous was pressed',
    );
    ok(
      await until(page, () =>
        (
          document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [aria-label="Session status"] [role=status]',
          )?.textContent ?? ''
        ).startsWith('Read again'),
      ),
      'previous: the strip never said that the log was read again',
    );
    await idle();
    await sleep(1000);
    opens = await opensOf(page);
    const withPrevious = await page.evaluate(READ_READS);
    ok(
      withPrevious.note === 'Read again: last 5 minutes, Previous run' &&
        withPrevious.reads?.previous === true &&
        withPrevious.reads.text === 'Previous run · 5 min',
      `previous: the strip says ${JSON.stringify(withPrevious.note)} and Previous is pressed ${String(withPrevious.reads?.previous)}, wanted "Read again: last 5 minutes, Previous run" and pressed`,
    );
    ok(
      opens[5]?.previous === true &&
        opens[5].since !== null &&
        Math.abs(opens[5].since - (previousAt - 5 * 60_000)) < 20_000,
      `previous: the feed was opened with ${JSON.stringify(opens[5])}, wanted the previous reading and the time five minutes before this press`,
    );
    const states = (await page.evaluate(READ_CHIPS)).chips.map((one) => [
      one.id,
      one.state,
      one.described,
    ]);
    ok(
      JSON.stringify(states) ===
        JSON.stringify([
          ['u1/a', 'available', ''],
          ['u1/b', 'streaming', ''],
          ['u1/c', 'ended', `Ended: ${NO_PREVIOUS}`],
        ]),
      `previous: the chips say ${JSON.stringify(states)}, wanted u1/a off, u1/b streaming and u1/c ended with "Ended: ${NO_PREVIOUS}"`,
    );
    const rowsPrevious = await page.evaluate(READ_LOG);
    ok(
      rowsPrevious.length > 0 &&
        rowsPrevious.every((row) => row.text.startsWith('[read 6] ')) &&
        !rowsPrevious.some((row) => row.source === 'c'),
      `previous: the list holds ${JSON.stringify([...new Set(rowsPrevious.map((row) => `${row.source}: ${row.text.slice(0, 8)}`))])}, wanted the lines of "[read 6]" and none of c (u1/c), which has no previous instance`,
    );

    // Both controls are Tab stops (decision A14, AGENTS 19): neither is taken out of the Tab order (no tabindex of -1, nothing `disabled`), and the engine's own Tab key walks the filter row through them and back: from the level filter's stop to Since, to Previous and to the
    // strip's chip, and with Shift the same way back. The engine's own key, because WebKit on a Mac stops at no plain button while the system's "Press Tab to highlight each item" is off (the native window sets `tabFocusesLinks`, N22, so every plain button of the app is a stop
    // there, and the kit's Button and chip carry no `tabindex` of their own to make one) and reaches it with Option+Tab, which is the key the other probes press (`tabKeys`: found by trying it, once, in a page of its own). A first version of this check read WebKit's order from
    // the attributes only, taking that skip for a fault of these two controls: Since and Previous are plain buttons, as every control of the kit is, and the same walk reaches them in both engines.
    const stops = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [data-log-reads]',
        ),
      ].map((one) => [one.tabIndex, one.disabled === true, one.getAttribute('aria-disabled')]),
    );
    ok(
      stops.length === 1 &&
        stops.every(([tabindex, native, aria]) => tabindex >= 0 && !native && aria === null),
      `tab stops: Since and Previous read ${JSON.stringify(stops)} as [tabindex, disabled, aria-disabled], wanted two controls with a tabindex of 0 or more, not disabled and available`,
    );
    const keys = await tabKeys(browser);
    const stopAt = () =>
      page.evaluate(() => {
        const active = document.activeElement;
        if (active === null) return 'none';
        if (active.matches('[data-log-reads]')) return 'reads';
        if (active.matches('[data-ov-part="source-chips"] button')) return 'chip';
        if (active.matches('[role=radiogroup][aria-label="Minimum level"] [role=radio]'))
          return 'level';
        return active.tagName;
      });
    await page
      .locator(`${ROOT} [role=radiogroup][aria-label="Minimum level"] [role=radio][tabindex="0"]`)
      .focus();
    // The control `previous-skipped`: Previous is out of the Tab order by a means the attributes read above do not see.
    if (control === 'previous-skipped')
      await page.evaluate(() => {
        document.querySelector(
          '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [data-log-reads]',
        ).inert = true;
      });
    const forward = [await stopAt()];
    for (let step = 0; step < 2; step += 1) {
      await page.keyboard.press(keys.forward);
      forward.push(await stopAt());
    }

    const backward = [];
    for (let step = 0; step < 2; step += 1) {
      await page.keyboard.press(keys.backward);
      backward.push(await stopAt());
    }

    if (control === 'previous-skipped')
      await page.evaluate(() => {
        document.querySelector(
          '[data-shell-part="panelBody"]:not([hidden]) [data-log-session] [data-log-reads]',
        ).inert = false;
      });
    ok(
      JSON.stringify(forward) === JSON.stringify(['level', 'reads', 'chip']) &&
        JSON.stringify(backward) === JSON.stringify(['reads', 'level']),
      `tab walk: ${keys.forward} from the level filter reached ${JSON.stringify(forward.slice(1))} and ${keys.backward} from there went back through ${JSON.stringify(backward)}, wanted what is read and the strip's chip, and what is read and the level filter back`,
    );

    // No source has a previous instance: the list says so and nothing else.
    await page.evaluate(() => window.__fixtureLogs.noPrevious());
    await chooseSince(page, 'Last 15 minutes');
    ok(
      await until(page, () => window.__fixtureLogs.opens.length === 7),
      'ended: the feed was not opened again after "Last 15 minutes" was chosen',
    );
    ok(
      await until(
        page,
        () =>
          /Every source has ended/.test(
            document.querySelector('[data-shell-part="panelBody"]:not([hidden]) [data-log-session]')
              ?.textContent ?? '',
          ),
        undefined,
        8000,
      ),
      'ended: the list never said that every source has ended',
    );
    const over = await page.evaluate(READ_READS);
    ok(
      over.empty.length === 1 &&
        over.empty[0].startsWith(EVERY_ENDED) &&
        over.note === '' &&
        over.unread === 'Every source has ended',
      `ended: the list says ${JSON.stringify(over.empty)} and the strip ${JSON.stringify([over.note, over.unread])} when no source has a previous instance, wanted "${EVERY_ENDED}" in the list and the strip's own "Every source has ended" (the news of the reading is not said in place of it)`,
    );
    await page.evaluate(() => window.__fixtureLogs.noPrevious(false));
    report['since-previous'][`${engine} ${viewportName}`] = {
      absent,
      present: { reads: first.reads?.text, offered },
      notes: [afterSince.note, failed.note, startFailed.note, again.note, withPrevious.note],
      noteLasted: lasted,
      opens: (await opensOf(page)).length,
      states,
      over: over.empty,
    };
    await finish(where, session);
  }

  // ---------------------------------------------------------------------------------------------------------------------------
  // Export: the toolbar's last button writes the rows Copy would write as a file.
  const toolOf = (id) => `[data-shell-part="panelBody"]:not([hidden]) [data-log-tool="${id}"]`;

  async function exportFile(browser, engine, viewportName, viewport, origin) {
    const where = `export ${engine} ${viewportName}`;
    const session = await start(browser, CHIPS_WINDOW, origin, FEW_INDEX, EXPORT_SPY);
    const { page } = session;
    const ok = (condition, what) => {
      if (!condition) fail(where, what);
    };
    ok(
      await until(
        page,
        () =>
          Number(
            document
              .querySelector('[data-log-session] [role=grid]')
              ?.getAttribute('aria-rowcount') ?? 0,
          ) > 3,
        undefined,
        15000,
      ),
      'the first screen of the log never filled in time',
    );
    // Export is the seventh button, which a panel of 1280 x 800 (six slots) keeps behind More actions: the panel is raised, so that the button is in the column where a reader presses it.
    await page.evaluate(() => window.__panel.resize({ size: 320 }));
    await page.evaluate(() => window.__fixtureLogs.stopSources());
    await sleep(700);
    const ids = ((await page.evaluate(READ_CHIPS))?.chips ?? []).map((chip) => chip.id);
    ok(
      ids.length >= 3,
      `the strip has ${String(ids.length)} chips, wanted three or more to write the lines of the check from`,
    );
    const lines = EXPORT_LINES.map((line, index) => ({ ...line, source: ids[index] }));
    await page.evaluate((written) => window.__fixtureLogs.write(written), lines);
    ok(
      await until(
        page,
        () =>
          ['exp-1', 'exp-2', 'exp-3'].every((text) =>
            [
              ...document.querySelectorAll('[data-log-session] [role=grid] [role=row][data-n]'),
            ].some((row) => row.textContent?.includes(text)),
          ),
        undefined,
        8000,
      ),
      'the three lines of the check were not drawn in time',
    );
    // A source that is removed leaves a line of the engine's own in the log (`origin: "system"`).
    await page.evaluate((id) => window.__fixtureLogs.removeSource(id), ids[2]);
    ok(
      await until(
        page,
        () =>
          [...document.querySelectorAll('[data-log-session] [role=grid] [role=row][data-n]')].some(
            (row) => row.textContent?.includes('removed from the catalog'),
          ),
        undefined,
        8000,
      ),
      'the line that says a source was removed was not drawn in time',
    );
    await sleep(300);

    /** Copy and Export are in More actions. */
    const open = () => page.locator(toolOf('more')).click();
    const copyAll = async () => {
      await open();
      await page.getByRole('menuitem', { name: /^Copy/ }).click();
    };
    const choose = async (name) => {
      await open();
      await page.getByRole('menuitem', { name: 'Export', exact: true }).click();
      await page.getByRole('menuitem', { name, exact: true }).click();
    };
    await copyAll();
    ok(
      await until(page, () => window.__copied.length === 1, undefined, 8000),
      'Copy wrote nothing to the clipboard in time',
    );
    await choose('Text');
    ok(
      await until(page, () => window.__saved.length === 1, undefined, 8000),
      'text: no file was saved in time',
    );
    await choose('JSON lines');
    ok(
      await until(page, () => window.__saved.length === 2, undefined, 8000),
      'json: no file was saved in time',
    );
    const read = await page.evaluate(
      async ({ perturb }) => {
        const saved = await Promise.all(
          window.__saved.map(async (one) => ({
            name: one.name,
            type: one.blob?.type ?? '',
            text: one.blob === null ? null : await one.blob.text(),
          })),
        );
        // The control: the JSON file as a host that wrote no origin would have written it.
        if (perturb)
          for (const one of saved)
            if (one.name.endsWith('.jsonl') && one.text !== null)
              one.text = one.text.replaceAll(',"origin":"system"', '');
        const clock = (time) => {
          if (time === null) return null;
          const date = new Date(time);
          const pad = (value, width = 2) => String(value).padStart(width, '0');
          return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)}`;
        };
        const json = saved.find((one) => one.name.endsWith('.jsonl'));
        const times = (json?.text ?? '')
          .split('\n')
          .filter(Boolean)
          .map((line) => {
            try {
              return JSON.parse(line).time ?? null;
            } catch {
              return null;
            }
          });
        return {
          copied: window.__copied[0] ?? null,
          label: (
            document.querySelector('[data-log-session]')?.getAttribute('aria-label') ?? ''
          ).replace(/^Log, /, ''),
          saved,
          now: Date.now(),
          clocks: times.map(clock),
        };
      },
      { perturb: control === 'export-origin-lost' },
    );

    // The names: the session's title, a dash, the time in UTC with dashes where a time has colons, and the extension of the format.
    // The label of the session is its title and, when it has one, its scope after a middle dot ("orders-api/few · north yard"); the name of a file is the title's.
    const stem = read.label
      .split(' · ')[0]
      .replace(/[^\p{L}\p{M}\p{N}._-]+/gu, '-')
      .replace(/^[-.]+|[-.]+$/g, '');
    const escaped = stem.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const nameOf = (file, extension) =>
      new RegExp(
        `^${escaped}-(\\d{4})-(\\d{2})-(\\d{2})T(\\d{2})-(\\d{2})-(\\d{2})Z\\.${extension}$`,
      ).exec(file?.name ?? '');
    const [text, json] = read.saved;
    ok(stem !== '', 'name: the session says no label in the page');
    const named = [nameOf(text, 'log'), nameOf(json, 'jsonl')];
    ok(
      named.every((found) => found !== null),
      `name: the files are ${JSON.stringify(read.saved.map((one) => one.name))}, wanted "${stem}-<the time in UTC: 2026-12-02T03-01-02Z>.log" and ".jsonl"`,
    );
    for (const found of named) {
      if (found === null) continue;
      const at = Date.UTC(
        Number(found[1]),
        Number(found[2]) - 1,
        Number(found[3]),
        Number(found[4]),
        Number(found[5]),
        Number(found[6]),
      );
      ok(
        Math.abs(read.now - at) < 120000,
        `name: the time in "${found[0]}" is ${String(Math.round((read.now - at) / 1000))} s from the page's own UTC clock, wanted the time of the export`,
      );
    }

    ok(
      /^text\/plain/.test(text?.type ?? '') && json?.type === 'application/x-ndjson',
      `type: the files are ${JSON.stringify(read.saved.map((one) => one.type))}, wanted text/plain and application/x-ndjson`,
    );
    // The text: exactly what Copy wrote for the same list, with a line feed after the last line.
    ok(
      read.copied !== null && text?.text === `${read.copied}\n`,
      `text: the file is not what Copy wrote: it has ${String(text?.text?.length)} characters and ${String(text?.text?.split('\n').length)} lines, Copy wrote ${String(read.copied?.length)} characters and ${String(read.copied?.split('\n').length)} lines`,
    );
    const textLines = (text?.text ?? '').split('\n');
    ok(textLines.pop() === '', 'text: the file does not end with a line feed');
    // The JSON: an object a line, one for each line of the text.
    const jsonLines = (json?.text ?? '').split('\n');
    ok(jsonLines.pop() === '', 'json: the file does not end with a line feed');
    const parsed = jsonLines.map((line) => {
      try {
        return JSON.parse(line);
      } catch {
        return null;
      }
    });
    ok(
      parsed.every((row) => row !== null && typeof row === 'object'),
      `json: lines: ${String(parsed.filter((row) => row === null).length)} of ${String(parsed.length)} lines are not JSON`,
    );
    const rows = parsed.filter((row) => row !== null);
    ok(
      rows.length === textLines.length,
      `json: lines: ${String(rows.length)} objects for the ${String(textLines.length)} lines of the text file`,
    );
    ok(
      rows.every((row) => [EXPORT_KEYS, `${EXPORT_KEYS},origin`].includes(Object.keys(row).join())),
      `json: fields: the objects have the keys ${JSON.stringify([...new Set(rows.map((row) => Object.keys(row).join()))])}, wanted ${EXPORT_KEYS} (and origin, last, on the engine's own lines)`,
    );
    ok(
      rows.every(
        (row, index) =>
          row.time === null ||
          (/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/.test(row.time) &&
            textLines[index]?.startsWith(`${read.clocks[index]} `)),
      ),
      'json: time: the time of an object is not an RFC 3339 time in UTC, or is not the clock its line of the text file carries',
    );
    lines.forEach((line) => {
      const row = rows.find((one) => one.text === line.text);
      const [unit, part] = line.source.split('/');
      ok(
        row !== undefined &&
          row.source === line.source &&
          row.level === line.level &&
          row.labels?.unit === unit &&
          row.labels?.part === part &&
          typeof row.label === 'string' &&
          row.label !== '' &&
          row.origin === undefined,
        `json: lines of the check: "${line.text}" is ${JSON.stringify(row)}, wanted source ${line.source}, level ${line.level}, the labels unit ${unit} and part ${part}, a name and no origin`,
      );
    });
    const at = lines.map((line) => rows.findIndex((one) => one.text === line.text));
    ok(
      at[0] < at[1] && at[1] < at[2],
      `json: lines of the check: the lines are at ${JSON.stringify(at)} in the file, wanted the order of their times`,
    );
    const removed = rows.filter((row) => row.text === 'removed from the catalog');
    ok(
      removed.length >= 1 && removed.every((row) => row.origin === 'system'),
      `json: origin: the line the engine wrote for the removed source is ${JSON.stringify(removed)}, wanted origin "system" on it`,
    );

    // A long log is written in chunks: the strip says how far it is, the button is busy and says why it cannot be pressed, and a second press writes nothing.
    await page.evaluate(
      (written) => window.__fixtureLogs.write(written),
      Array.from({ length: EXPORT_BULK }, (_, index) => ({
        source: ids[0],
        at: -(EXPORT_BULK + 100 - index),
        text: `bulk-${index}`,
        level: 'info',
      })),
    );
    ok(
      await until(
        page,
        (count) =>
          Number(
            document
              .querySelector('[data-log-session] [role=grid]')
              ?.getAttribute('aria-rowcount') ?? 0,
          ) > count,
        EXPORT_BULK,
        15000,
      ),
      'the long log was not in the list in time',
    );
    await page.evaluate(() => {
      window.__turnMs = 400;
    });
    await choose('Text');
    const running = await page.evaluate((selector) => {
      const button = document.querySelector(selector);
      return {
        busy: button?.getAttribute('aria-busy'),
        strip:
          document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [aria-label="Session status"]',
          )?.textContent ?? '',
      };
    }, toolOf('more'));
    await open();
    await sleep(200);
    const refused = await page.evaluate(() => ({
      item:
        [...document.querySelectorAll('[role=menuitem]')]
          .filter((one) => one.textContent.startsWith('Export'))
          .map((one) => [one.textContent, one.getAttribute('aria-disabled')])[0] ?? null,
      saved: window.__saved.length,
    }));
    ok(
      running.busy === 'true' && /Exporting [\d,]+ lines as text… \d+%/.test(running.strip),
      `busy: while the long log is written More actions says ${JSON.stringify(running)}, wanted aria-busy on More actions and the strip's "Exporting N lines as text… N%"`,
    );
    ok(
      refused.item?.[0] === 'Export (An export is already running)' &&
        refused.item[1] === 'true' &&
        refused.saved === 2,
      `busy: while the first runs the menu's Export is ${JSON.stringify(refused.item)} and ${String(refused.saved)} files are saved, wanted it off with its reason and the two files of before`,
    );
    ok(
      await until(page, () => window.__saved.length === 3, undefined, 15000),
      'busy: the long log was not saved in time',
    );
    await page.keyboard.press('Escape');
    await page.evaluate(() => {
      window.__turnMs = 0;
    });
    await sleep(500);
    const done = await page.evaluate(async (selector) => {
      const button = document.querySelector(selector);
      const long = window.__saved[2];
      return {
        busy: button?.getAttribute('aria-busy'),
        saved: window.__saved.length,
        name: long?.name ?? '',
        lines: long?.blob == null ? -1 : (await long.blob.text()).split('\n').length - 1,
        strip:
          document.querySelector(
            '[data-shell-part="panelBody"]:not([hidden]) [aria-label="Session status"]',
          )?.textContent ?? '',
      };
    }, toolOf('more'));
    ok(
      done.saved === 3 && done.busy === null,
      `busy: when the long log is whole More actions is ${JSON.stringify({ busy: done.busy })} and ${String(done.saved)} files were saved, wanted it available again and three files`,
    );
    ok(
      done.lines > EXPORT_BULK &&
        done.strip.includes(`Exported ${n(done.lines)} lines as ${done.name}.`),
      `whole: the long file has ${String(done.lines)} lines (the window of the list holds a few dozen, the log more than ${n(EXPORT_BULK)}) and the strip says ${JSON.stringify(done.strip)}, wanted "Exported ${n(done.lines)} lines as ${done.name}."`,
    );
    report.export[`${engine} ${viewportName}`] = {
      names: read.saved.map((one) => one.name),
      types: read.saved.map((one) => one.type),
      lines: textLines.length,
      system: rows.filter((row) => row.origin === 'system').length,
      running: running.strip,
      long: { lines: done.lines, strip: done.strip },
    };
    await finish(where, session);
  }
  return {
    'sources-strip': sourcesStrip,
    'sources-picker': sourcesPicker,
    'source-states': sourceStates,
    'sources-filter': sourcesFilter,
    ordering,
    card,
    'since-previous': sincePrevious,
    export: exportFile,
  };
}
