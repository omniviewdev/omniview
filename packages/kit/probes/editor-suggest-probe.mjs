// pnpm --filter @omniviewdev/kit run build && node packages/kit/probes/editor-suggest-probe.mjs
// What the keys do while the list of completions is open, in the built editor. EDITOR_KIT_DIST points to a separately built kit: ONLY=first
// compares an editor that says nothing of `suggestions` with that one. NEGATIVE_CONTROL=first-row-marked opens the cases of `chosen` without
// that prop, as if the editor passed over it, and passes only when Enter is seen to write what nobody chose.
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { launch } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/editor-suggest-fixture.html';
const list = '.suggest-widget.visible';
const row = `${list} .monaco-list-row`;
const open = { open: true };
const click = { click: true };
const noGroup = { noGroup: true };
// The keys are no longer in the editor.
const left = { left: true };
// A key that marks a row, and Enter, in the frame in which the engine has a list and does not show it yet.
const early = (key, code, held = {}) => ({ early: { key, code, held } });

// Typed text, a key by its name in angle brackets, or a step above. The answer is the text of the editor and whether the list is open.
const chosen = [
  ['yaml', 'a name comes while it is typed', ['pa', open], 'pa', true],
  ['yaml', 'Enter takes no name', ['pa', open, '<Enter>'], 'pa\n', undefined],
  ['yaml', 'arrow, then Enter', ['pa', open, '<ArrowDown>', '<Enter>'], 'password: ', undefined],
  ['yaml', 'arrow, then Tab', ['pa', open, '<ArrowDown>', '<Tab>'], 'password: ', undefined],
  [
    'yaml',
    'Undo gives the typed text back',
    ['pa', open, '<ArrowDown>', '<Enter>', '<Mod+z>'],
    'pa',
    undefined,
  ],
  ['yaml', 'the mouse', ['pa', open, click], 'password: ', undefined],
  ['yaml', 'Escape, then Enter', ['pa', open, '<Escape>', '<Enter>'], 'pa\n', false],
  ['yaml', 'typing on', ['pa', open, 'ssword: x', '<Enter>'], 'password: x\n', undefined],
  [
    'yaml',
    'typing on after an arrow',
    ['us', open, '<ArrowDown>', 'er: a', '<Enter>'],
    'user: a\n',
    undefined,
  ],
  ['yaml', 'an empty value', ['password: ', '<Enter>'], 'password: \n    ', undefined],
  ['yaml', 'a truth', ['enabled: ', open, '<Enter>'], 'enabled: \n    ', undefined],
  ['yaml', 'the start of a choice', ['user: an', open, '<Enter>'], 'user: an\n', undefined],
  [
    'yaml',
    'Down before the list is shown',
    ['user: ', early('ArrowDown', 40)],
    'user: ',
    undefined,
  ],
  [
    'yaml',
    'Command or Control and Down before it',
    ['user: ', early('ArrowDown', 40, { mod: true })],
    'user: ',
    undefined,
  ],
  [
    'yaml',
    'Control and N before it',
    ['user: ', early('n', 78, { ctrlKey: true })],
    'user: ',
    undefined,
  ],
  [
    'yaml',
    'a choice by arrow',
    ['user: ', open, '<ArrowDown>', '<ArrowDown>', '<Enter>'],
    'user: another',
    undefined,
  ],
  ['yaml', 'a new line opens no list', ['auth:', '<Escape>', '<Enter>'], 'auth:\n    ', false],
  [
    'yaml',
    'Down on a new line goes to the next one',
    [
      'user: b',
      '<Enter>',
      'enabled: true',
      '<Escape>',
      '<ArrowUp>',
      '<Enter>',
      '<ArrowDown>',
      '<End>',
      '<Enter>',
    ],
    'user: b\n\nenabled: true\n',
    undefined,
  ],
  [
    'yaml',
    'the names of a group come when they are asked for',
    ['auth:', '<Escape>', '<Enter>', '<Control+Space>', open],
    'auth:\n    ',
    true,
  ],
  [
    'yaml',
    'asked for while the list is open, and Enter',
    ['pa', open, '<Control+Space>', '<Enter>'],
    'pa\n',
    undefined,
  ],
  [
    'yaml',
    'the same with the other keys',
    ['pa', open, '<Mod+i>', '<Control+Space>', '<Enter>'],
    'pa\n',
    undefined,
  ],
  [
    'yaml',
    'and an arrow still moves to a row',
    ['pa', open, '<Control+Space>', '<ArrowDown>', '<Enter>'],
    'password: ',
    undefined,
  ],
  [
    'yaml',
    'a name brings no default',
    ['lev', open, '<ArrowDown>', '<Enter>'],
    'level: ',
    undefined,
  ],
  [
    'yaml',
    'a name brings no only choice',
    ['fix', open, '<ArrowDown>', '<Enter>'],
    'fixed: ',
    undefined,
  ],
  [
    'yaml',
    'no row writes a whole group',
    ['auth:', '<Escape>', '<Enter>', '<Control+Space>', open, noGroup],
    'auth:\n    ',
    true,
  ],
  [
    'yaml',
    'a group brings no names',
    ['aut', open, '<ArrowDown>', '<Enter>'],
    'auth:\n  ',
    undefined,
  ],
  [
    'yaml',
    'typed at speed',
    ['user: an', '<Enter>', 'enabled: true', '<Enter>'],
    'user: an\nenabled: true\n',
    undefined,
  ],
  ['yaml', 'asked for, and Enter', ['<Control+Space>', open, '<Enter>'], '\n', undefined],
  ['yaml', 'Tab with no row marked', ['pa', open, '<Tab>'], 'pa  ', undefined],
  [
    'yaml',
    'Escape, then Tab leaves',
    ['user: b', '<Escape>', '<Escape>', '<Tab>', left],
    'user: b',
    false,
  ],
  [
    'yaml',
    'Escape, then Shift and Tab leaves',
    ['user: b', '<Escape>', '<Escape>', '<Shift+Tab>', left],
    'user: b',
    false,
  ],
  [
    'yaml',
    'Escape closes the list, and Tab writes',
    ['pa', open, '<Escape>', '<Tab>'],
    'pa  ',
    false,
  ],
  ['words', 'Enter takes no word', ['ad', open, '<Enter>'], 'ad\n', undefined],
  [
    'words',
    'arrow, then Enter',
    ['a', open, '<ArrowDown>', '<ArrowDown>', '<Enter>'],
    'another',
    undefined,
  ],
];
const first = [
  [
    'yaml',
    'a name brings its default',
    ['lev', '<Control+Space>', open, '<Enter>'],
    'level: high',
    undefined,
  ],
  ['yaml', 'a name comes when it is asked for', ['pa'], 'pa', false],
  [
    'yaml',
    'Enter takes the first name',
    ['pa', '<Control+Space>', open, '<Enter>'],
    'password: ',
    undefined,
  ],
  [
    'yaml',
    'Tab takes the first name',
    ['pa', '<Control+Space>', open, '<Tab>'],
    'password: ',
    undefined,
  ],
  ['yaml', 'the start of a choice', ['user: an', open, '<Enter>'], 'user: another', undefined],
  ['words', 'Enter takes the first word', ['ad', open, '<Enter>'], 'admin', undefined],
  ['words', 'Enter after the whole word', ['admin', open, '<Enter>'], 'admin\n', undefined],
  ['words', 'Tab takes the first word', ['ad', open, '<Tab>'], 'admin', undefined],
];

// What the control must be seen in: Enter takes a row that nobody moved to.
const MARKED = new Set(['a truth', 'the start of a choice']);
const control = process.env.NEGATIVE_CONTROL;
if (control && control !== 'first-row-marked')
  throw new Error(`Unknown negative control: ${control}`);

const failures = [];
const { output, cleanup } = buildEditorFixture(fixture);
let listener;
try {
  const { server, url } = await serve(output);
  listener = server;
  for (const engine of (process.env.ENGINES ?? 'webkit').split(',')) {
    const browser = await launch(engine);
    try {
      for (const [mode, cases] of Object.entries({ first, chosen })) {
        if ((control ? 'chosen' : (process.env.ONLY ?? mode)) !== mode) continue;
        for (const [language, name, steps, text, shown] of cases) {
          if (control && !MARKED.has(name)) continue;
          const page = await browser.newPage();
          await page.goto(
            `${url}${fixture}?${language}${mode === 'chosen' && !control ? '&suggestions=chosen' : ''}`,
          );
          await page.locator('[data-ov-editor-input] .monaco-editor[role="code"]').click();
          // The engine asks the browser what system it is on, and WebKit says Macintosh on Linux as well.
          const mod = (await page.evaluate(() => navigator.userAgent.includes('Macintosh')))
            ? 'Meta'
            : 'Control';
          let problem;
          try {
            for (const step of steps) {
              if (step === open) await page.locator(row).first().waitFor({ timeout: 5000 });
              else if (step.early) {
                const shown = await page.evaluate(
                  ({ key: marking, code, held: { mod: withMod, ...held } }) =>
                    new Promise((done) => {
                      const modifier = navigator.userAgent.includes('Macintosh')
                        ? 'metaKey'
                        : 'ctrlKey';
                      const press = (key, keyCode, more) =>
                        document.activeElement.dispatchEvent(
                          new KeyboardEvent('keydown', {
                            key,
                            code: key,
                            keyCode,
                            which: keyCode,
                            bubbles: true,
                            cancelable: true,
                            ...more,
                          }),
                        );
                      const look = () => {
                        const widget = document.querySelector('.suggest-widget');
                        if (!widget?.querySelector('.monaco-list-row')) return setTimeout(look, 0);
                        done(widget.classList.contains('visible'));
                        press(marking, code, withMod ? { [modifier]: true } : held);
                        press('Enter', 13);
                      };
                      look();
                    }),
                  step.early,
                );
                if (shown) throw new Error('The list was shown already');
              } else if (step === left) {
                await page.waitForFunction(
                  () => !document.activeElement?.closest('.monaco-editor'),
                  undefined,
                  { timeout: 2000 },
                );
              } else if (step === noGroup) {
                if (
                  await page
                    .locator(row)
                    .filter({ hasText: /^object/u })
                    .count()
                )
                  throw new Error('A row writes a whole group');
              } else if (step === click) await page.locator(row).first().click();
              else if (/^<.+>$/u.test(step))
                await page.keyboard.press(step.slice(1, -1).replace('Mod', mod));
              else await page.keyboard.type(step, { delay: 30 });
            }
          } catch (error) {
            problem = String(error).split('\n')[0];
          }
          await page.waitForTimeout(400);
          const got = await page.evaluate(() => window.editorText);
          const visible = (await page.locator(list).count()) > 0;
          const pass = !problem && got === text && (shown === undefined || shown === visible);
          console.log(
            `${engine}/${mode}/${language} ${pass ? 'ok' : control ? 'detected' : 'FAILED'}: ${name}${pass ? '' : ` ${JSON.stringify({ got, text, visible, problem })}`}`,
          );
          if (control ? pass : !pass)
            failures.push(control ? `${engine}: the control escaped "${name}"` : name);
          await page.close();
        }
      }
    } finally {
      await browser.close();
    }
  }
} finally {
  listener?.close();
  cleanup();
}
if (failures.length) {
  console.error(failures.join('\n'));
  process.exitCode = 1;
}
