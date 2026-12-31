// The accessible scrollback view of the terminal (#698 item 18), in real browsers, in both engines at both viewports, over the REAL emulator: a read only, focusable text of the buffer that a keyboard opens (Alt F2, VS Code's
// accessible buffer chord) and closes (Escape). The far end is the probe's own host (terminal-host.mjs: its synthetic shell, and the bytes the shell RECEIVED in `log.writes`). What is the unit tests' (the chord's rule, the
// command in the palette, the registry's request, a body hidden while the view is open) is not repeated; what only a real browser shows is the keyboard going into the text and out of it, the text the real emulator holds for
// rows it wrapped, the native read only field, and what axe finds in the view.
//   accessible-view   everything by the keyboard: Alt F2 on the terminal opens the view with the keyboard in it and sends nothing to the shell (accessible.open); the text holds the banner first, the prompt last, no blank end
//                     of any line, the cursor at the end, and every printed line once and in order (accessible.text); a line the emulator wrapped over several rows is ONE line of the text, 300 lines of 400 columns and 5,000
//                     of 80 (accessible.joined); the whole scrollback opens as one text and a handful of nodes whatever its size, counted and not timed (accessible.budget); axe finds nothing in the view (accessible.axe); the
//                     field is read only and typing in it changes nothing (accessible.readonly); Escape closes the view, puts the keyboard back in the emulator's input, and the shell is sent nothing (accessible.escape); what is
//                     printed after is in the text of the next opening (accessible.retaken)
// Every section waits for a state and never for a time. A control plants one fault in the page.
import { createHost } from './terminal-host.mjs';
import { AXE } from './harness.mjs';
import { serveContext } from './terminal-serve.mjs';

const LINUX = () => {
  Object.defineProperty(Navigator.prototype, 'platform', {
    get: () => 'Linux x86_64',
    configurable: true,
  });
};

/** What the sections read of the page, in the page, in one task. */
const HELPERS = () => {
  const reader = (window.__reader = {});
  reader.shown = () =>
    [...document.querySelectorAll('.xterm')].find((element) => element.getClientRects().length > 0);
  reader.rows = () =>
    [...(reader.shown()?.querySelectorAll('.xterm-rows > div') ?? [])].map((row) =>
      (row.textContent ?? '').replaceAll('\u00a0', ' ').trimEnd(),
    );
  reader.view = () => {
    const text = document.querySelector('[data-shell-part="terminalReader"] textarea');
    if (text === null) return null;
    return {
      value: text.value,
      readOnly: text.readOnly,
      start: text.selectionStart,
      end: text.selectionEnd,
      focused: document.activeElement === text,
      nodes: text.closest('[data-shell-part="terminalReader"]').querySelectorAll('*').length,
    };
  };
  reader.input = () => document.activeElement?.classList.contains('xterm-helper-textarea') === true;
  reader.total = () => document.querySelectorAll('*').length;
};

export const ACCESSIBLE_PARTS = { accessible: ['accessible-view'] };

/** The negative controls: a fault of the page (`after` at the `stage` the section names, `undo` after the check has seen it). Each is seen by the assertion it is named for, and by that one. */
export const ACCESSIBLE_CONTROLS = {
  // The view is editable: the read only attribute is gone.
  'accessible-editable': {
    assertion: 'accessible.readonly',
    section: 'accessible-view',
    stage: 'readonly',
    after: (page) =>
      page.evaluate(() =>
        document
          .querySelector('[data-shell-part="terminalReader"] textarea')
          .removeAttribute('readonly'),
      ),
  },
  // Escape does not return: the key is swallowed before the view hears it.
  'accessible-escape-swallowed': {
    assertion: 'accessible.escape',
    section: 'accessible-view',
    stage: 'escape',
    after: (page) =>
      page.evaluate(() => {
        window.__swallow = (event) => {
          if (event.key === 'Escape') {
            event.stopImmediatePropagation();
            event.preventDefault();
          }
        };

        window.addEventListener('keydown', window.__swallow, true);
      }),
    undo: (page) =>
      page.evaluate(() => window.removeEventListener('keydown', window.__swallow, true)),
  },
  // The rows are not joined: a line the emulator wrapped is several lines of the text (every 40 characters is a break).
  'accessible-rows-not-joined': {
    assertion: 'accessible.joined',
    section: 'accessible-view',
    stage: 'opened',
    after: (page) =>
      page.evaluate(() => {
        const text = document.querySelector('[data-shell-part="terminalReader"] textarea');
        text.value = text.value.replace(/(.{40})(?=.)/g, '$1\n');
        text.setSelectionRange(text.value.length, text.value.length);
      }),
  },
  // The view has no name: an axe violation (a form field with no label).
  'accessible-unlabelled': {
    assertion: 'accessible.axe',
    section: 'accessible-view',
    stage: 'opened',
    after: (page) =>
      page.evaluate(() => {
        const text = document.querySelector('[data-shell-part="terminalReader"] textarea');
        text.removeAttribute('aria-label');
      }),
  },
};

const sleep = async (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * @param {{ check: Function, note: Function, report: { numbers: Record<string, unknown> }, runAxe: Function }} deps
 */
export function createAccessibleSections({ check, note, report, runAxe }) {
  const sections = {};
  const perturb = async (ctx, page, stage) =>
    ctx.control?.stage === stage ? ctx.control.after?.(page, ctx.origin) : undefined;
  const restore = async (ctx, page, stage) =>
    ctx.control?.stage === stage ? ctx.control.undo?.(page, ctx.origin) : undefined;

  /** A page of the fixture against the probe's host: the shell starts and has said hello, and the emulator has the keyboard. */
  async function open(ctx) {
    const { browser, origin, viewport, control } = ctx;
    const host = createHost({ ...control?.host?.options, faults: { ...control?.host?.faults } });
    const context = await browser.newContext({ viewport, locale: 'en-US', timezoneId: 'UTC' });
    const served = await serveContext(context, host);
    const close = async () => {
      host.stop();
      await served.close();
      await context.close();
    };

    try {
      await context.addInitScript(HELPERS);
      // The scrollback is 5,000 rows by default and a 400 column line wraps over several: the person's setting holds all of what the sections print.
      await context.addInitScript(() => {
        window.__prefsInitial = { scrollback: 20_000 };
      });
      if (ctx.engine === 'chromium') await context.addInitScript(LINUX);
      const page = await context.newPage();
      await page.goto(
        `${origin}/shell/probes/terminal-fixture.html?host=shared&renderer=dom&prefs=1`,
        { waitUntil: 'load' },
      );
      await page.waitForSelector('[data-shell-part="window"]');
      await page.click('[data-shell-part="panelToggle"]');
      await page.waitForSelector('[data-shell-part="panelEmpty"]');
      await page.click('[data-shell-part="panelEmpty"] button');
      await page.waitForSelector('.xterm-helper-textarea', { timeout: 30_000 });
      await page.waitForFunction(
        () => /user@synthetic/.test(document.querySelector('.xterm-rows')?.textContent ?? ''),
        null,
        { timeout: 30_000 },
      );
      await page.locator('.xterm-helper-textarea').focus();
      return { page, host, close };
    } catch (error) {
      await close().catch(() => undefined);
      throw error;
    }
  }

  /** A bounded wait for something the page or the host's log shows: the answer is whether it came. */
  const until = async (done, ms = 20_000) => {
    const deadline = Date.now() + ms;
    for (;;) {
      if (await done()) return true;
      if (Date.now() > deadline) return false;
      await sleep(50);
    }
  };

  const typed = async (page, line) => {
    await page.locator('.xterm-helper-textarea').focus();
    await page.keyboard.type(line);
    await page.keyboard.press('Enter');
  };

  /** What the shell received since `from`, as text. */
  const received = (host, from) =>
    host.log.writes
      .slice(from)
      .map((write) => write.data)
      .join('');

  const view = (page) => page.evaluate(() => window.__reader.view());

  sections['accessible-view'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx);
    const { page, host } = session;
    try {
      // Lines the emulator wraps (400 columns is more than any cell count of the two viewports) and a scrollback of 5,000 more: the whole of it is in the buffer when the keyboard opens the view.
      await typed(page, 'flood 300 400');
      await typed(page, 'flood 5000 80');
      const flooded = await until(
        async () =>
          host.log.floods.length >= 2 &&
          (await page.evaluate(() =>
            window.__reader.rows().some((row) => row.startsWith('0004999')),
          )),
      );
      if (!flooded) throw new Error('the two floods did not reach the screen');
      await page.waitForFunction(
        () =>
          /user@synthetic\S*\s*$/.test(
            window.__reader
              .rows()
              .filter((row) => row !== '')
              .at(-1) ?? '',
          ),
        null,
        { timeout: 30_000 },
      );
      await page.addScriptTag({ path: AXE });

      // ---- open, by the keyboard only: the chord is the terminal's own key, so the shell is sent nothing.
      const written = host.log.writes.length;
      // The page over the panel is loaded on its own and can come this late: it is no cost of the view.
      await page.waitForSelector('[data-ov-part="view-frame"]', { state: 'attached' });
      const nodesBefore = await page.evaluate(() => window.__reader.total());
      await page.keyboard.press('Alt+F2');
      const opened = await until(async () => (await view(page)) !== null);
      await perturb(ctx, page, 'opened');
      const shown = await view(page);
      const openProblems = [];
      if (!opened) openProblems.push('no view');
      else {
        if (!shown.focused) openProblems.push('the keyboard is not in the view');
        if (received(host, written) !== '')
          openProblems.push(`the shell was sent ${JSON.stringify(received(host, written))}`);
      }

      check(
        'accessible.open',
        openProblems.length === 0,
        `${tag}: Alt F2 on the terminal: ${openProblems.length === 0 ? 'the view is open, the keyboard is in it and the shell was sent nothing' : openProblems.join('; ')}`,
      );
      if (!opened) return;
      const nodesOpen = await page.evaluate(() => window.__reader.total());
      if (process.env.SHOTS !== undefined)
        await page.screenshot({ path: `${process.env.SHOTS}/accessible-${engine}-${vp}.png` });

      // ---- the text: what the buffer holds, in order, as plain text with the cursor at its end.
      const text = (await view(page)).value;
      const lines = text.split('\n');
      const flood = lines.filter((line) => /^\d{7} x+$/.test(line));
      const textProblems = [];
      if (!lines[0].startsWith('Synthetic shell:'))
        textProblems.push(`the first line is ${JSON.stringify(lines[0].slice(0, 40))}`);
      if (!/^user@synthetic\S*$/.test(lines.at(-1)))
        textProblems.push(`the last line is ${JSON.stringify(lines.at(-1).slice(0, 40))}`);
      if (lines.some((line) => line !== line.trimEnd()))
        textProblems.push('a line has a blank end');
      const now = await view(page);
      if (now.start !== text.length || now.end !== text.length)
        textProblems.push(
          `the cursor is at ${String(now.start)}-${String(now.end)} and the text ends at ${String(text.length)}`,
        );
      const numbers = flood.map((line) => Number(line.slice(0, 7)));
      const ordered = numbers.every(
        (number, at) => at === 0 || number === numbers[at - 1] + 1 || number === 0,
      );
      if (!ordered || numbers.length !== 5300)
        textProblems.push(
          `the flood lines are ${String(numbers.length)}, in order: ${String(ordered)}`,
        );
      check(
        'accessible.text',
        textProblems.length === 0,
        `${tag}: the text: ${textProblems.length === 0 ? 'the banner first, the prompt last, no blank end, the cursor at the end, 5,300 numbered lines in order' : textProblems.join('; ')}`,
      );

      // ---- a wrapped line is one line.
      const wide = flood.filter((line) => line.length === 400);
      const narrow = flood.filter((line) => line.length === 80);
      const joinedProblems = [];
      if (wide.length !== 300)
        joinedProblems.push(`${String(wide.length)} lines of 400 characters, not 300`);
      if (narrow.length !== 5000)
        joinedProblems.push(`${String(narrow.length)} lines of 80 characters, not 5000`);
      if (flood.length !== wide.length + narrow.length)
        joinedProblems.push(
          `${String(flood.length - wide.length - narrow.length)} flood lines of another length`,
        );
      check(
        'accessible.joined',
        joinedProblems.length === 0,
        `${tag}: the lines the emulator wrapped: ${joinedProblems.length === 0 ? '300 lines of 400 characters and 5,000 of 80, each one line' : joinedProblems.join('; ')}`,
      );

      // ---- the cost of opening is a count: one view, a few nodes, whatever the scrollback.
      const grown = nodesOpen - nodesBefore;
      const budgetProblems = [];
      if (grown > 3) budgetProblems.push(`the page grew by ${String(grown)} nodes`);
      if (now.nodes > 3) budgetProblems.push(`the view holds ${String(now.nodes)} nodes`);
      check(
        'accessible.budget',
        budgetProblems.length === 0,
        `${tag}: opening ${String(lines.length)} lines: ${budgetProblems.length === 0 ? `one text, the page grew by ${String(grown)} nodes` : budgetProblems.join('; ')}`,
      );
      report.numbers[`accessible-view ${tag}`] = {
        lines: lines.length,
        characters: text.length,
        nodesGrown: grown,
      };

      // ---- axe.
      const found = await runAxe(page, '[data-shell-part="terminalReader"]');
      check(
        'accessible.axe',
        found.length === 0,
        `${tag}: axe-core on the view: ${found.length === 0 ? 'no violation' : found.join('; ')}`,
      );

      // ---- read only: the browser's own attribute, and a key typed in it changes nothing.
      await perturb(ctx, page, 'readonly');
      await page.keyboard.type('x');
      const typedIn = await view(page);
      const readOnlyProblems = [];
      if (!typedIn.readOnly) readOnlyProblems.push('the field is not read only');
      if (typedIn.value !== text)
        readOnlyProblems.push(
          `typing changed the text by ${String(typedIn.value.length - text.length)} characters`,
        );
      check(
        'accessible.readonly',
        readOnlyProblems.length === 0,
        `${tag}: the field: ${readOnlyProblems.length === 0 ? 'read only, and a typed key changed nothing' : readOnlyProblems.join('; ')}`,
      );

      // ---- Escape returns the keyboard to the emulator, and the key is not sent to the shell.
      const beforeEscape = host.log.writes.length;
      await perturb(ctx, page, 'escape');
      await page.keyboard.press('Escape');
      const closed = await until(async () => (await view(page)) === null, 3_000);
      const back = await page.evaluate(() => window.__reader.input());
      const escapeProblems = [];
      if (!closed) escapeProblems.push('the view is still open');
      if (!back) escapeProblems.push("the keyboard is not in the emulator's input");
      if (received(host, beforeEscape) !== '')
        escapeProblems.push(`the shell was sent ${JSON.stringify(received(host, beforeEscape))}`);
      check(
        'accessible.escape',
        escapeProblems.length === 0,
        `${tag}: Escape: ${escapeProblems.length === 0 ? 'the view is gone, the keyboard is in the emulator and the shell was sent nothing' : escapeProblems.join('; ')}`,
      );
      await restore(ctx, page, 'escape');
      if ((await view(page)) !== null) await page.keyboard.press('Escape');

      // ---- the text is taken again at each opening.
      await typed(page, 'hello');
      await page.waitForFunction(
        () =>
          window.__reader.rows().some((row) => row.startsWith('hello from the synthetic shell')),
        null,
        { timeout: 15_000 },
      );
      await page.locator('.xterm-helper-textarea').focus();
      await page.keyboard.press('Alt+F2');
      const again = await until(async () => (await view(page)) !== null);
      const second = again ? (await view(page)).value : '';
      const retakenProblems = [];
      if (!again) retakenProblems.push('no view');
      else if (!second.split('\n').includes('hello from the synthetic shell'))
        retakenProblems.push('what was printed after the first opening is not in the text');
      check(
        'accessible.retaken',
        retakenProblems.length === 0,
        `${tag}: the second opening: ${retakenProblems.length === 0 ? 'holds what was printed in between' : retakenProblems.join('; ')}`,
      );
      if (again) await page.keyboard.press('Escape');
    } finally {
      await session.close();
    }
  };

  return sections;
}
