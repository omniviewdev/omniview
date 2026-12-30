// Copy on select and the multi-line paste warning (issue #697 step 5), in real browsers, in both engines at both viewports, over the REAL emulator and the dialog the person sees. The far end is the probe's own host
// (terminal-host.mjs: its synthetic shell, and the bytes the shell RECEIVED in `log.writes`); the settings are the fixture's (`?prefs=1`). The policy (which paste is asked about for each setting) and the sanitising are the unit tests';
// what only a real browser shows is a drag that selects, a click that does not, the dialog drawn, modal and bounded, and the bytes that reach the shell.
//   copy-select   a drag across text copies the selection once (copy.drag), a click and a double click, which select a word and are not a drag, copy nothing (copy.click), and with the setting off nothing is copied (copy.off); the
//                 setting is read when the drag ends, so a change made while the terminal is open is what the next drag does (copy.live)
//   paste-warning with auto, a paste of three lines with bracketed paste off asks: a modal dialog with the three lines, Paste, Paste as one line and Cancel, and NOTHING reaches the shell while it is on screen (paste.asked); Paste
//                 sends the text, Paste as one line sends one line, Cancel sends nothing (paste.answers); with bracketed paste on (auto) nothing is asked and the text goes between the markers (paste.bracketed); a pasted
//                 ESC [ 2 0 1 ~ confirmed with brackets on cannot end the bracket (paste.sanitised); never asks, and one line is never asked (paste.never); the dialog passes axe (axe.paste)
//   paste-bound   a paste of 1 MB and 20,000 lines: the dialog holds three short lines and says how many more, whatever the paste is (paste.bounded), and Cancel sends nothing
// Every section waits for a state and never for a time. A control plants one fault in the page.
import { createHost } from './terminal-host.mjs';
import { AXE } from './harness.mjs';
import { settled } from '../../../packages/kit/probes/probe-lib.mjs';
import { serveContext } from './terminal-serve.mjs';

const LINUX = () => {
  Object.defineProperty(Navigator.prototype, 'platform', {
    get: () => 'Linux x86_64',
    configurable: true,
  });
};

/** What the sections read of the page, in the page, in one task. */
const HELPERS = () => {
  const copy = (window.__copy = {});
  /** What the page put on the clipboard, in order. */
  copy.copied = [];
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: {
      writeText: async (text) => {
        copy.copied.push(String(text));
      },
      readText: async () => '',
    },
  });
  copy.shown = () =>
    [...document.querySelectorAll('.xterm')].find((element) => element.getClientRects().length > 0);
  copy.rows = () =>
    [...(copy.shown()?.querySelectorAll('.xterm-rows > div') ?? [])].map((row) =>
      (row.textContent ?? '').replaceAll('\u00a0', ' ').trimEnd(),
    );
  /** Two frames of the page: what a setting changed is applied by then. */
  copy.frames = () =>
    new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  /** The row that says `text`: where a drag starts, and the width of a cell. */
  copy.where = (text, cols) => {
    const rows = [...(copy.shown()?.querySelectorAll('.xterm-rows > div') ?? [])];
    const row = rows.find((one) =>
      (one.textContent ?? '').replaceAll('\u00a0', ' ').includes(text),
    );
    if (row === undefined) return null;
    const box = row.getBoundingClientRect();
    const screen = copy.shown().querySelector('.xterm-screen').getBoundingClientRect();
    return { x: box.x, y: box.y + box.height / 2, cell: screen.width / cols };
  };
  /** A paste event as the browser delivers it to the emulator's input: with the text. */
  copy.paste = (text) => {
    const event = new Event('paste', { bubbles: true, cancelable: true });
    Object.defineProperty(event, 'clipboardData', {
      value: { getData: (type) => (type === 'text/plain' ? text : '') },
    });
    copy.shown().querySelector('.xterm-helper-textarea').dispatchEvent(event);
  };
  copy.dialog = () => {
    const dialog = document.querySelector('[data-shell-part="pastePrompt"]');
    if (dialog === null) return null;
    return {
      open: dialog.hasAttribute('open'),
      modal: dialog.matches(':modal'),
      title: dialog.querySelector('h2')?.textContent ?? '',
      lines: [...dialog.querySelectorAll('[data-shell-part="pasteLine"]')].map(
        (line) => line.textContent ?? '',
      ),
      more:
        [...dialog.querySelectorAll('p')]
          .map((p) => p.textContent ?? '')
          .find((text) => /^and .* more/.test(text)) ?? '',
      buttons: [...dialog.querySelectorAll('button')].map((button) => button.textContent ?? ''),
      nodes: dialog.querySelectorAll('*').length,
      characters: (dialog.textContent ?? '').length,
      focus: document.activeElement?.textContent ?? '',
    };
  };
};

const sleep = async (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export const COPY_PARTS = { copy: ['copy-select', 'paste-warning', 'paste-bound'] };

/** The negative controls: a fault of the page (`after` at the `stage` the section names). Each is seen by the assertion it is named for, and by that one. */
export const COPY_CONTROLS = {
  // A click copies.
  'copy-click-copies': {
    assertion: 'copy.click',
    section: 'copy-select',
    stage: 'click',
    after: (page) => page.evaluate(() => navigator.clipboard.writeText('planted')),
  },
  // The setting is off and a drag copies.
  'copy-off-copies': {
    assertion: 'copy.off',
    section: 'copy-select',
    stage: 'off',
    after: (page) => page.evaluate(() => navigator.clipboard.writeText('planted')),
  },
  // Bracketed paste is on (auto) and the question is asked all the same.
  'paste-bracketed-asks': {
    assertion: 'paste.bracketed',
    section: 'paste-warning',
    stage: 'bracketed',
    after: (page) =>
      page.evaluate(() => {
        const dialog = document.createElement('dialog');
        dialog.setAttribute('data-shell-part', 'pastePrompt');
        dialog.setAttribute('open', '');
        dialog.setAttribute('data-planted', '');
        document.body.append(dialog);
      }),
    // The planted dialog is taken away again once the check has seen it, so that the checks after it are what they are without it.
    undo: (page) => page.evaluate(() => document.querySelector('[data-planted]')?.remove()),
  },
  // The question is not a modal: the window behind it is still live.
  'paste-not-modal': {
    assertion: 'paste.asked',
    section: 'paste-warning',
    stage: 'asked',
    after: (page) =>
      page.evaluate(() => {
        const dialog = document.querySelector('[data-shell-part="pastePrompt"]');
        dialog.close();
        dialog.show();
      }),
  },
  // The dialog draws every line of the paste.
  'paste-preview-unbounded': {
    assertion: 'paste.bounded',
    section: 'paste-bound',
    stage: 'asked',
    after: (page) =>
      page.evaluate(() => {
        const list = document.querySelector('[data-shell-part="pastePrompt"] ul');
        for (let line = 0; line < 20_000; line += 1) {
          const item = document.createElement('li');
          item.setAttribute('data-shell-part', 'pasteLine');
          item.setAttribute('data-planted', '');
          item.textContent = `line ${String(line)}`;
          list.append(item);
        }
      }),
    // The planted lines are taken away again once the check has seen them: the dialog is answered after.
    undo: (page) =>
      page.evaluate(() => {
        for (const item of document.querySelectorAll('[data-planted]')) item.remove();
      }),
  },
};

/**
 * @param {{ check: Function, note: Function, report: { numbers: Record<string, unknown> }, runAxe: Function }} deps
 */
export function createCopySections({ check, note, report, runAxe }) {
  const sections = {};
  const perturb = async (ctx, page, stage) =>
    ctx.control?.stage === stage ? ctx.control.after?.(page, ctx.origin) : undefined;

  /** A page of the fixture against the probe's host, with the person's settings the fixture holds: the shell starts and has said hello. */
  async function open(ctx, initial = {}) {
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
      await context.addInitScript((values) => {
        window.__prefsInitial = values;
      }, initial);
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

  /** A setting changed, and applied: two frames later the emulator has what the page read. */
  const change = async (page, values) => {
    await page.evaluate((next) => window.__prefs.set(next), values);
    await page.evaluate(() => window.__copy.frames());
  };

  /** A bounded wait for something the page or the host's log shows: the answer is whether it came. */
  const until = async (done, ms = 15_000) => {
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

  const columns = (host) => host.log.resizes.at(-1)?.cols ?? 80;

  // ------------------------------------------------------------------------------------------------ copy-select
  sections['copy-select'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx, { copyOnSelect: true });
    const { page, host } = session;
    try {
      await typed(page, 'hello');
      await page.waitForFunction(
        () => window.__copy.rows().some((row) => row.startsWith('hello from the synthetic shell')),
        null,
        { timeout: 15_000 },
      );
      const at = await page.evaluate(
        (cols) => window.__copy.where('hello from the synthetic shell', cols),
        columns(host),
      );
      const drag = async (from, to) => {
        await page.mouse.move(at.x + at.cell * from + 1, at.y);
        await page.mouse.down();
        await page.mouse.move(at.x + at.cell * to, at.y, { steps: 4 });
        await page.mouse.up();
      };

      const copied = () => page.evaluate(() => window.__copy.copied.slice());
      const problems = [];

      // A drag across the first five characters of the line copies them, once.
      await drag(0, 5);
      const dragged = await until(async () => (await copied()).length >= 1);
      const first = await copied();
      if (!dragged || first.length !== 1 || first[0] !== 'hello')
        problems.push(`a drag over "hello" copied ${JSON.stringify(first)}`);
      check(
        'copy.drag',
        problems.length === 0,
        `${tag}: a drag over the first five characters of a line: ${problems.length === 0 ? 'one copy, "hello"' : problems.join('; ')}`,
      );

      // A click, and a double click (which selects a word and is no drag), copy nothing.
      const before = (await copied()).length;
      await page.mouse.click(at.x + at.cell * 20 + 1, at.y);
      await page.mouse.dblclick(at.x + at.cell * 7 + 1, at.y);
      await page.evaluate(() => window.__copy.frames());
      await perturb(ctx, page, 'click');
      const afterClick = (await copied()).length;
      check(
        'copy.click',
        afterClick === before,
        `${tag}: a click and a double click: ${afterClick === before ? 'nothing copied' : `${String(afterClick - before)} copies`}`,
      );

      // Off: a drag copies nothing.
      await change(page, { copyOnSelect: false });
      const beforeOff = (await copied()).length;
      await drag(0, 5);
      await page.evaluate(() => window.__copy.frames());
      await perturb(ctx, page, 'off');
      const afterOff = (await copied()).length;
      check(
        'copy.off',
        afterOff === beforeOff,
        `${tag}: a drag with the setting off: ${afterOff === beforeOff ? 'nothing copied' : `${String(afterOff - beforeOff)} copies`}`,
      );

      // On again while the terminal is open: the next drag copies.
      await change(page, { copyOnSelect: true });
      const beforeLive = (await copied()).length;
      await drag(6, 10);
      const live = await until(async () => (await copied()).length === beforeLive + 1);
      const last = (await copied()).at(-1);
      check(
        'copy.live',
        live && last === 'from',
        `${tag}: the setting turned on while the terminal is open, a drag over "from": ${live && last === 'from' ? 'copied' : `copied ${JSON.stringify(last)}`}`,
      );
      report.numbers[`copy-select ${tag}`] = { copies: await copied() };
    } finally {
      await session.close();
    }
  };

  // ------------------------------------------------------------------------------------------------ paste-warning
  sections['paste-warning'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx, { multiLinePasteWarning: 'auto' });
    const { page, host } = session;
    try {
      const MULTI = 'echo one\necho two\necho three';
      const dialog = () => page.evaluate(() => window.__copy.dialog());
      const paste = (text) => page.evaluate((value) => window.__copy.paste(value), text);

      // auto, bracketed paste off: three lines are asked about, and nothing reaches the shell meanwhile.
      const from = host.log.writes.length;
      await paste(MULTI);
      const asked = await until(async () => (await dialog())?.open === true);
      await perturb(ctx, page, 'asked');
      const shown = await dialog();
      const askedProblems = [];
      if (!asked) askedProblems.push('no dialog');
      else {
        if (!shown.modal) askedProblems.push('the dialog is not modal');
        if (shown.lines.join('|') !== 'echo one|echo two|echo three')
          askedProblems.push(`the dialog shows ${JSON.stringify(shown.lines)}`);
        if (shown.buttons.join('|') !== 'Cancel|Paste as one line|Paste')
          askedProblems.push(`the buttons are ${JSON.stringify(shown.buttons)}`);
        if (shown.focus !== 'Cancel')
          askedProblems.push(`the keyboard is on ${JSON.stringify(shown.focus)}, not Cancel`);
        if (shown.title !== 'Paste 3 lines?')
          askedProblems.push(`the title is ${JSON.stringify(shown.title)}`);
      }

      if (host.log.writes.length !== from)
        askedProblems.push(
          `${String(host.log.writes.length - from)} writes reached the shell while the question was on screen`,
        );
      check(
        'paste.asked',
        askedProblems.length === 0,
        `${tag}: three lines pasted with bracketed paste off (auto): ${askedProblems.length === 0 ? 'a modal dialog with the three lines and Cancel, Paste as one line and Paste, the keyboard on Cancel, and nothing reached the shell' : askedProblems.join('; ')}`,
      );

      if (process.env.SHOTS !== undefined && asked)
        await page.screenshot({ path: `${process.env.SHOTS}/paste-${engine}-${vp}.png` });
      let found = ['no dialog'];
      if (asked) {
        await settled(page);
        await page.addScriptTag({ path: AXE });
        // A dialog fades in: what is read half way is no color of it.
        await page.evaluate(async () => {
          const asked =
            document.querySelector('dialog[open]')?.getAnimations({ subtree: true }) ?? [];
          await Promise.allSettled(asked.map(({ finished }) => finished));
        });
        found = await runAxe(page, '[data-shell-part="pastePrompt"]');
      }

      check(
        'axe.paste',
        found.length === 0,
        `${tag}: axe-core on the paste question: ${found.length === 0 ? 'no violation' : found.join('; ')}`,
      );

      // Paste as one line: one line, no carriage return in it.
      await page
        .locator('[data-shell-part="pastePrompt"]')
        .getByRole('button', { name: 'Paste as one line' })
        .click();
      const oneLine = await until(async () =>
        received(host, from).includes('echo one echo two echo three'),
      );
      const oneText = received(host, from);
      const answers = [];
      if (!oneLine || /\r/.test(oneText))
        answers.push(`Paste as one line sent ${JSON.stringify(oneText)}`);

      // Cancel: nothing.
      let mark = host.log.writes.length;
      await paste(MULTI);
      await until(async () => (await dialog())?.open === true);
      await page
        .locator('[data-shell-part="pastePrompt"]')
        .getByRole('button', { name: 'Cancel' })
        .click();
      await until(async () => (await dialog()) === null);
      if (host.log.writes.length !== mark)
        answers.push(`Cancel sent ${JSON.stringify(received(host, mark))}`);

      // Paste: the text, one carriage return for each line break.
      mark = host.log.writes.length;
      await paste(MULTI);
      await until(async () => (await dialog())?.open === true);
      await page
        .locator('[data-shell-part="pastePrompt"]')
        .getByRole('button', { name: 'Paste', exact: true })
        .click();
      const pasted = await until(async () => received(host, mark).includes('echo three'));
      if (!pasted || received(host, mark) !== 'echo one\recho two\recho three')
        answers.push(`Paste sent ${JSON.stringify(received(host, mark))}`);
      check(
        'paste.answers',
        answers.length === 0,
        `${tag}: Paste as one line, Cancel and Paste: ${answers.length === 0 ? 'one line, nothing, and the three lines' : answers.join('; ')}`,
      );

      // With bracketed paste on, auto asks nothing: the text goes between the markers at once. The shell writes the mode after the command, and the emulator parses it a frame later: the paste is repeated until the emulator is in the mode (a
      // paste made before it is asked about, and cancelled).
      // What was pasted is still on the line the shell is reading: Enter ends it, and the command is typed on a line of its own.
      await page.keyboard.press('Enter');
      await typed(page, 'bracketed-on');
      let wrapped = false;
      for (let turn = 0; turn < 60 && !wrapped; turn += 1) {
        mark = host.log.writes.length;
        await paste(MULTI);
        await page.evaluate(() => window.__copy.frames());
        wrapped = await until(async () => received(host, mark).startsWith('\u001b[200~'), 300);
        if (!wrapped && (await dialog())?.open === true)
          await page
            .locator('[data-shell-part="pastePrompt"]')
            .getByRole('button', { name: 'Cancel' })
            .click();
      }

      await perturb(ctx, page, 'bracketed');
      const bracketedDialog = await dialog();
      if (ctx.control?.stage === 'bracketed') await ctx.control.undo?.(page);
      const wrappedText = received(host, mark);
      check(
        'paste.bracketed',
        wrapped &&
          bracketedDialog === null &&
          wrappedText === '\u001b[200~echo one\recho two\recho three\u001b[201~',
        `${tag}: three lines with bracketed paste on (auto): ${wrapped && bracketedDialog === null ? 'no question, the text between the markers' : `dialog ${JSON.stringify(bracketedDialog?.title)}, the shell got ${JSON.stringify(wrappedText)}`}`,
      );

      // Always asks with brackets on, and a pasted ESC [ 2 0 1 ~ confirmed cannot end the bracket.
      await change(page, { multiLinePasteWarning: 'always' });
      mark = host.log.writes.length;
      await paste('a\u001b[201~rm -rf x\nb');
      const alwaysAsked = await until(async () => (await dialog())?.open === true);
      const early = received(host, mark);
      await page
        .locator('[data-shell-part="pastePrompt"]')
        .getByRole('button', { name: 'Paste', exact: true })
        .click();
      const sent = await until(async () => received(host, mark).includes('\u001b[201~'));
      const text = received(host, mark);
      const inside = text.slice('\u001b[200~'.length, text.lastIndexOf('\u001b[201~'));
      const sanitised = [];
      if (!alwaysAsked) sanitised.push('always did not ask with bracketed paste on');
      if (early !== '')
        sanitised.push(`${JSON.stringify(early)} reached the shell before the answer`);
      if (
        !sent ||
        !text.startsWith('\u001b[200~') ||
        !text.endsWith('\u001b[201~') ||
        inside.includes('\u001b')
      )
        sanitised.push(`the shell got ${JSON.stringify(text)}`);
      check(
        'paste.sanitised',
        sanitised.length === 0,
        `${tag}: "a ESC[201~rm -rf x" and a line, with always and brackets on: ${sanitised.length === 0 ? 'asked, and once confirmed the whole text is inside one bracket with no ESC in it' : sanitised.join('; ')}`,
      );

      // Never asks, and one line is never asked about.
      await change(page, { multiLinePasteWarning: 'never' });
      mark = host.log.writes.length;
      await paste(MULTI);
      const never = await until(async () => received(host, mark).includes('echo three'));
      const neverDialog = await dialog();
      await change(page, { multiLinePasteWarning: 'always' });
      mark = host.log.writes.length;
      await paste('echo hi\n');
      const oneLineSent = await until(async () => received(host, mark).includes('echo hi'));
      const oneLineDialog = await dialog();
      const fine = never && neverDialog === null && oneLineSent && oneLineDialog === null;
      check(
        'paste.never',
        fine,
        `${tag}: never with three lines, and always with one line and its newline: ${fine ? 'nothing is asked, both pasted at once' : `never sent ${String(never)} dialog ${String(neverDialog !== null)}; one line sent ${String(oneLineSent)} dialog ${String(oneLineDialog !== null)}`}`,
      );
      report.numbers[`paste-warning ${tag}`] = { shown };
    } finally {
      await session.close();
    }
  };

  // ------------------------------------------------------------------------------------------------ paste-bound
  sections['paste-bound'] = async (ctx) => {
    const { engine, vp } = ctx;
    const tag = `${engine} ${vp}`;
    const session = await open(ctx, { multiLinePasteWarning: 'always' });
    const { page, host } = session;
    try {
      const mark = host.log.writes.length;
      const size = await page.evaluate(() => {
        const text = Array.from(
          { length: 20_000 },
          (_, index) => `${String(index)} ${'z'.repeat(40)}`,
        ).join('\n');
        window.__copy.paste(text);
        return text.length;
      });
      const asked = await until(
        async () => (await page.evaluate(() => window.__copy.dialog()))?.open === true,
      );
      await perturb(ctx, page, 'asked');
      const shown = await page.evaluate(() => window.__copy.dialog());
      const problems = [];
      if (!asked) problems.push('no dialog');
      else {
        if (shown.lines.length !== 3 || shown.lines.some((line) => line.length > 31))
          problems.push(
            `the dialog draws ${String(shown.lines.length)} lines (${JSON.stringify(shown.lines.map((line) => line.length))} characters)`,
          );
        if (shown.title !== 'Paste 20,000 lines?' || shown.more !== 'and 19,997 more lines')
          problems.push(`the dialog says ${JSON.stringify([shown.title, shown.more])}`);
        if (shown.nodes > 40 || shown.characters > 600)
          problems.push(
            `the dialog holds ${String(shown.nodes)} nodes and ${String(shown.characters)} characters`,
          );
      }

      if (ctx.control?.stage === 'asked' && ctx.control.section === 'paste-bound')
        await ctx.control.undo?.(page);
      check(
        'paste.bounded',
        problems.length === 0,
        `${tag}: a paste of ${String(size)} characters and 20,000 lines: ${problems.length === 0 ? `the dialog holds ${String(shown.nodes)} nodes and ${String(shown.characters)} characters: three lines and "${shown.more}"` : problems.join('; ')}`,
      );
      if (asked) {
        await page
          .locator('[data-shell-part="pastePrompt"]')
          .getByRole('button', { name: 'Cancel' })
          .click();
        await until(async () => (await page.evaluate(() => window.__copy.dialog())) === null);
      }

      if (host.log.writes.length !== mark)
        note(`paste-bound ${tag}: Cancel left ${String(host.log.writes.length - mark)} writes`);
      report.numbers[`paste-bound ${tag}`] = {
        size,
        nodes: shown?.nodes,
        characters: shown?.characters,
      };
    } finally {
      await session.close();
    }
  };

  return sections;
}
