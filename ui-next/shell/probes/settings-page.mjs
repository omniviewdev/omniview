// Section `page` of the Settings probe: the settings PAGE as the sheet draws it (the Settings window draws the same body, which the section `window` reads), against the design mock's own Settings page (mock-settings.json, measured by
// mock-settings-measure.mjs from the mock's Settings tab on its Terminal page in WebKit and Chromium at 1440 x 900 and 1280 x 800, in Void and Light). What the 16 row cases of the kit's form probe hold (a row's own parts) is not repeated:
// this is the page around the rows.
//
//   nav        a page's row in the navigation against the mock's tree row: its height, the pitch of two rows, the inset from the navigation's edge, its type and its radius                                  page.nav
//   navstates  the paint of that row in the states rest, hover and focus (a keyboard focus), for another page's row and for the page on screen, exactly, in Void and Light                          page.navstates
//   group      the Core and Plugins branches: names, disclosure state, Core row geometry, and the empty installed inventory                                                                      page.group.*
//   heading    the page heading against the mock's: the title's and the description's type and colour, the title's lane and the description under it, a description that is one line                     page.heading.*
//   list       the lift between page heading, sections and rows; the host's row order; each row as high as its text or control requires                                                       page.list.*, page.rows.*
//              (6 + 16 + the description's one or two lines + the 16 px lane + 6: S126), the separators between rows, and the column the controls end in
//   scroll     the pane scrolls and nothing else does: the heading goes with the rows, the navigation and the header stay, the last row has the page's inset under it, and a new page starts at the top, as the mock's does   page.scroll.*
//   states     loading, could not load and nothing to show, against the mock's page states (`.settings-state`), and what each does                                                                  page.states.*
//   paint      the tokens the page's paint names, resolved in each of the nine themes                                                                                                            page.paint
//
// The mock's Terminal sections, header menu and loading skeleton are not part of this slice.
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  check,
  fail,
  goToPage,
  near,
  note,
  openFixture,
  openSheet,
  PAGES,
  plant,
  round,
  sleep,
  THEMES,
  wants,
} from './settings-lib.mjs';
import { NAV_STATES, PARTS, readNavStates, readParts, readStyles } from './settings-targets.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const MOCK = JSON.parse(readFileSync(path.join(here, 'mock-settings.json'), 'utf8')).data;
const mockOf = (env, theme) => MOCK[env.engine][env.viewportName][theme];
const REFERENCE_THEMES = ['void', 'light'];

/** The sheet open on a page of the fixture, the keyboard and the pointer away from it, as a reading of the page at rest wants. */
// Concise rows that still say a line of help, with no message lane reserved under it: the window material's (#1563, `helpLine`).
const HELP_LINE = new Set([
  'appearance.windowMaterial',
  'appearance.glassStyle',
  'appearance.chromeOpacity',
  'appearance.contentOpacity',
  'appearance.menuOpacity',
  'appearance.sheetOpacity',
]);

async function openOn(env, pageId, { theme, query = 'case=sheet' } = {}) {
  const opened = await openFixture(env, query, { theme });
  await openSheet(opened.page);
  if (pageId !== undefined) await goToPage(opened.page, pageId);
  await plant(env, opened.page);
  await opened.page.evaluate(
    () => document.activeElement instanceof HTMLElement && document.activeElement.blur(),
  );
  await opened.page.mouse.move(2, 2);
  await sleep(150);
  return opened;
}

const reading = async (page) => ({
  parts: await readParts(page, PARTS, 'shell'),
  styles: await readStyles(page, PARTS, 'shell'),
});
const box = (r, name, index = 0) => r.parts[name]?.[index] ?? null;
const style = (r, name, key) => r.styles[name]?.[key];
const sameStyle = (where, id, what, mock, shell, name, keys) => {
  for (const key of keys) {
    const was = style(mock, name, key);
    const now = style(shell, name, key);
    check(
      was === now,
      where,
      id,
      `${what}: ${key} is ${JSON.stringify(now)}, the mock's is ${JSON.stringify(was)}`,
    );
  }
};

// ---------------------------------------------------------------------------------------------------------------------------
async function navPart(env) {
  for (const theme of REFERENCE_THEMES) {
    const where = `${env.engine}@${env.viewportName} ${theme}`;
    const { page, context } = await openOn(env, 'terminal', { theme });
    try {
      const shell = await reading(page);
      const mock = mockOf(env, theme);
      const [first, second, third] = ['navFirst', 'navSecond', 'navThird'].map((name) =>
        box(shell, name),
      );
      const [mFirst, mSecond, mThird] = ['navFirst', 'navSecond', 'navThird'].map((name) =>
        box(mock, name),
      );
      if ([first, second, third].includes(null)) {
        fail(
          where,
          'page.nav',
          'the navigation does not draw the rows of Appearance, General and Editor',
        );
        continue;
      }
      if (theme === 'void') {
        check(
          near(first[3], mFirst[3]),
          where,
          'page.nav',
          `a page's row is ${first[3]} px high, the mock's tree row ${mFirst[3]}`,
        );
        check(
          near(second[3], mSecond[3]) && near(third[3], mThird[3]),
          where,
          'page.nav',
          `the rows are ${second[3]} and ${third[3]} px high, the mock's ${mSecond[3]} and ${mThird[3]}`,
        );
        check(
          near(second[1] - first[1], mSecond[1] - mFirst[1]) &&
            near(third[1] - second[1], mThird[1] - mSecond[1]),
          where,
          'page.nav',
          `two rows are ${round(second[1] - first[1])} px apart, the mock's ${mSecond[1] - mFirst[1]}`,
        );
        const navBox = box(shell, 'nav');
        const mNav = box(mock, 'nav');
        check(
          near(navBox[2], mNav[2]),
          where,
          'page.nav',
          `the sidebar is ${navBox[2]} px wide, the mock's ${mNav[2]}`,
        );
        // The selection fills the pane edge to edge: a row has no side track, so it starts on the navigation's edge and is as wide as it.
        check(
          near(first[0] - navBox[0], 0) && near(first[2], navBox[2]),
          where,
          'page.nav',
          `a row starts ${round(first[0] - navBox[0])} px inside the navigation and is ${first[2]} px wide, wanted the edge and the navigation's ${navBox[2]} (selection is full bleed)`,
        );
      }
      sameStyle(where, 'page.nav', "a page's row", mock, shell, 'navFirst', [
        'color',
        'fontSize',
        'lineHeight',
        'paddingTop',
        'paddingBottom',
        'backgroundColor',
      ]);
      // A top-level row is square (the selection is a bar to the pane's edges), bold and inset by `--ov-row-inset`.
      check(
        style(shell, 'navFirst', 'borderTopLeftRadius') === '0px' &&
          style(shell, 'navFirst', 'fontWeight') === '600' &&
          style(shell, 'navFirst', 'paddingLeft') === '8px',
        where,
        'page.nav',
        `a page's row has radius ${style(shell, 'navFirst', 'borderTopLeftRadius')}, weight ${style(shell, 'navFirst', 'fontWeight')} and inset ${style(shell, 'navFirst', 'paddingLeft')}, wanted 0px, 600 and 8px`,
      );
    } finally {
      await context.close();
    }
  }
}

async function navStatesPart(env) {
  for (const theme of REFERENCE_THEMES) {
    const where = `${env.engine}@${env.viewportName} ${theme}`;
    const { page, context } = await openOn(env, 'terminal', { theme });
    try {
      const states = await readNavStates(page, 'shell');
      const mock = mockOf(env, theme).navStates;
      for (const target of NAV_STATES) {
        for (const state of ['rest', 'hover', 'focus']) {
          const was = mock[target.name]?.[state];
          const now = states[target.name]?.[state];
          if (was === undefined || now === undefined) {
            fail(where, 'page.navstates', `${target.name} ${state}: not read`);
            continue;
          }
          if (state === 'hover')
            check(
              now.matches.hover,
              where,
              'page.navstates',
              `${target.name} hover: the row is not hovered`,
            );
          if (state === 'focus')
            check(
              now.matches.focus && now.matches.focusVisible,
              where,
              'page.navstates',
              `${target.name} focus: the row does not have a keyboard focus`,
            );
          for (const key of ['fill', 'color'])
            check(
              was[key] === now[key],
              where,
              'page.navstates',
              `${target.name} ${state} ${key}: the mock's is ${was[key]}, the shell's ${now[key]}`,
            );
          // The row is square, and a page follows focus: the row that is focused is the selected one, drawn as the filled bar, with no ring over it.
          check(
            now.radius === '0px',
            where,
            'page.navstates',
            `${target.name} ${state} radius: the shell's is ${now.radius}, wanted 0px`,
          );
          check(
            now.outline === 'none',
            where,
            'page.navstates',
            `${target.name} ${state} outline: the shell's is ${now.outline}, wanted none (the filled bar is the focus mark)`,
          );
        }
      }
    } finally {
      await context.close();
    }
  }
}

async function groupPart(env) {
  const where = `${env.engine}@${env.viewportName} void`;
  const { page, context } = await openOn(env, 'terminal');
  try {
    const shell = await reading(page);
    const first = box(shell, 'navFirst');
    const navBox = box(shell, 'nav');
    if (first === null || navBox === null)
      return fail(where, 'page.group.label', 'the tree has no first page');
    // The pages are the tree's own top level: there is no Core node over them, so the first page's label starts after the row inset, the disclosure slot and the gap (8 + 16 + 4), on the nav's own edge.
    const firstLabel = await page
      .locator('[data-ov-id="appearance"] [data-ov-part="label"]')
      .boundingBox();
    check(
      firstLabel !== null && near(firstLabel.x - first[0], 28),
      where,
      'page.group.size',
      `the first page's label starts ${firstLabel === null ? '?' : round(firstLabel.x - first[0])} px inside its row, wanted 28 (row inset, disclosure slot, gap)`,
    );
    const tree = page.locator('[data-settings-part="tree"]');
    check(
      (await page.locator('[data-settings-part="nav"]').getByRole('tree').count()) === 1,
      where,
      'page.group.label',
      'the sidebar must expose one accessible tree',
    );
    check(
      (await page.locator('[data-settings-branch]').count()) === 0,
      where,
      'page.group.label',
      'the tree draws a branch node over the pages: the pages are its top level',
    );
    for (const name of ['Core', 'Plugins'])
      check(
        (await tree.getByRole('treeitem', { name, exact: true }).count()) === 0,
        where,
        'page.group.label',
        `the tree has a ${name} treeitem`,
      );
    check(
      near(first[1] - (navBox[1] + 44), 0, 1.5),
      where,
      'page.group.size',
      `the first page's row starts ${round(first[1] - navBox[1])} px under the navigation's top: the search field's lane is 44`,
    );
    // The plugins are a caption (not a node) over their own tree, which is absent while no plugin has settings.
    const caption = page.locator('[data-settings-part="plugins-heading"]');
    const tail = await caption.evaluate((element) => {
      const b = element.getBoundingClientRect();
      const css = getComputedStyle(element);
      return {
        text: element.textContent,
        level: element.tagName,
        left: b.x,
        padding: css.paddingLeft,
        size: css.fontSize,
        weight: css.fontWeight,
        color: css.color,
        tabIndex: element.tabIndex,
      };
    });
    check(
      tail.text === 'Plugins' && tail.level === 'H2',
      where,
      'page.group.label',
      `the plugins caption is ${tail.level} "${tail.text}", wanted an h2 "Plugins"`,
    );
    check(
      tail.size === '12px' && tail.weight === '400' && tail.tabIndex === -1,
      where,
      'page.group.size',
      `the plugins caption is ${tail.size} ${tail.weight}, wanted 12px 400, out of the Tab sequence`,
    );
    check(
      tail.padding === '28px',
      where,
      'page.group.size',
      `the plugins caption's text starts ${tail.padding} in, wanted 28px: the column of the pages' labels`,
    );
    check(
      (await page.locator('[data-settings-part="plugin-tree"]').count()) === 0,
      where,
      'page.group.label',
      'an empty plugin inventory draws a tree',
    );
    const empty = page.getByText('No plugin settings available.', { exact: true });
    check(
      await empty.isVisible(),
      where,
      'page.group.label',
      'the Plugins caption does not explain its empty inventory',
    );
    const emptyBox = await empty.boundingBox();
    const captionBox = await caption.boundingBox();
    const emptyPad = await empty.evaluate((element) => getComputedStyle(element).paddingLeft);
    check(
      emptyBox !== null && emptyPad === '28px' && emptyBox.y > captionBox.y,
      where,
      'page.group.size',
      `the empty note's text starts ${emptyPad} in, wanted 28px, under the caption`,
    );
  } finally {
    await context.close();
  }
}

async function headingPart(env) {
  for (const theme of REFERENCE_THEMES) {
    const where = `${env.engine}@${env.viewportName} ${theme}`;
    const { page, context } = await openOn(env, 'terminal', { theme });
    try {
      const shell = await reading(page);
      const mock = mockOf(env, theme);
      sameStyle(where, 'page.heading.type', 'the page title', mock, shell, 'title', [
        'color',
        'fontSize',
        'fontWeight',
        'lineHeight',
      ]);
      sameStyle(where, 'page.heading.type', 'the description', mock, shell, 'subtitle', [
        'color',
        'fontSize',
        'fontWeight',
        'lineHeight',
      ]);
      if (theme !== 'void') continue;
      const [heading, line, subtitle, divider, content] = [
        'heading',
        'titleLine',
        'subtitle',
        'headerDivider',
        'content',
      ].map((name) => box(shell, name));
      if ([heading, line, subtitle, divider, content].includes(null)) {
        fail(
          where,
          'page.heading.lane',
          'the page draws no heading, title line, description, divider or content pane',
        );
        continue;
      }
      // A scrollbar that takes room (WebKit's) is not part of the pane the divider crosses.
      const paneWidth = await page.evaluate(
        () => document.querySelector('[data-settings-part="content"]').clientWidth,
      );
      // The title line is a 28 px lane (S124), the description starts 4 px under it, and the heading pads 12 px over and under: 12 + 28 + 4 + 16 + 12.
      check(
        near(line[3], 28),
        where,
        'page.heading.lane',
        `the title's lane is ${line[3]} px high, wanted 28 (S124)`,
      );
      check(
        near(subtitle[1] - (line[1] + line[3]), 4),
        where,
        'page.heading.lane',
        `the description starts ${round(subtitle[1] - (line[1] + line[3]))} px under the title's lane, wanted 4`,
      );
      check(
        near(subtitle[3], 16),
        where,
        'page.heading.lane',
        `the description is ${subtitle[3]} px high, wanted 16: one line`,
      );
      check(
        near(heading[3], 72),
        where,
        'page.heading.lane',
        `the heading is ${heading[3]} px high, wanted 72 (12 + 28 + 4 + 16 + 12)`,
      );
      check(
        near(line[1] - heading[1], 12),
        where,
        'page.heading.lane',
        `the title's lane starts ${round(line[1] - heading[1])} px under the heading's top, wanted 12`,
      );
      // The divider closes the heading and runs from edge to edge of the pane, past the page's own padding.
      check(
        near(divider[3], 1) &&
          near(divider[1], heading[1] + heading[3]) &&
          near(divider[0], content[0]) &&
          near(divider[2], paneWidth),
        where,
        'page.heading.lane',
        `the heading's divider is ${JSON.stringify(divider)}, wanted 1 px under the heading across the pane ${JSON.stringify([content[0], paneWidth])}`,
      );
      check(
        near(heading[0] - content[0], 24),
        where,
        'page.heading.lane',
        `the heading starts ${round(heading[0] - content[0])} px inside the pane, wanted the page's 24`,
      );
      sameStyle(where, 'page.heading.oneline', 'the description', mock, shell, 'subtitle', [
        'whiteSpace',
        'overflowX',
        'textOverflow',
      ]);
    } finally {
      await context.close();
    }
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
/** The geometry of the page's groups and rows, from the page: the title's x and the pane's right edge every line must reach, each group's bar, heading and line, and each row with its parts. Runs in the page. */
const READ_ROWS = () => {
  const r2 = (value) => Math.round(value * 100) / 100;
  const rect = (element) => {
    if (element === null || element === undefined) return null;
    const b = element.getBoundingClientRect();
    return [r2(b.x), r2(b.y), r2(b.width), r2(b.height)];
  };
  const content = document.querySelector('[data-settings-part="content"]');
  const left = content.getBoundingClientRect().left;
  const levelsOf = (element) => {
    let levels = 0;
    for (
      let node = element.parentElement?.closest('[data-settings-group]');
      node;
      node = node.parentElement?.closest('[data-settings-group]')
    )
      levels += 1;
    return levels;
  };
  const groups = [...document.querySelectorAll('[data-settings-group]')].map((group) => ({
    name: group.getAttribute('data-settings-group'),
    levels: levelsOf(group),
    section: rect(group),
    bar: rect(group.querySelector(':scope > [data-ov-part="bar"]')),
    heading: rect(group.querySelector(':scope > [data-ov-part="bar"] > [data-ov-part="heading"]')),
    folds: group.querySelector(':scope > [data-ov-part="bar"] button[aria-expanded]') !== null,
    line: rect(group.querySelector(':scope > [data-ov-part="bar"] > [data-ov-part="line"]')),
    lineFill: getComputedStyle(
      group.querySelector(':scope > [data-ov-part="bar"] > [data-ov-part="line"]'),
    ).backgroundColor,
    rows: rect(group.querySelector(':scope > [data-ov-part="body"] > [data-settings-part="rows"]')),
  }));
  const rows = [...document.querySelectorAll('[data-settings-row]')].map((row) => {
    const part = (name) => row.querySelector(`[data-ov-part="${name}"]`);
    const field = row.querySelector('[data-ov-layout]:not([data-ov-part])');
    const first = field?.children[1] ?? null;
    const divider = part('divider');
    return {
      id: row.getAttribute('data-settings-row'),
      group: row.closest('[data-settings-group]')?.getAttribute('data-settings-group') ?? null,
      levels: levelsOf(row),
      layout: part('settings-row')?.getAttribute('data-ov-layout') ?? null,
      row: rect(row),
      help: rect(part('help')),
      lane: rect(part('lane')),
      slot: rect(part('reset-slot')),
      control: first !== null && first.getAttribute('data-ov-part') !== 'help' ? rect(first) : null,
      // What a person sees of a switch is its pill, not the target around it.
      start: rect(first?.getAttribute('role') === 'switch' ? first.firstElementChild : first)?.[0],
      divider: rect(divider),
      dividerFill: divider === null ? null : getComputedStyle(divider).backgroundColor,
      shadow: getComputedStyle(row).boxShadow,
      border: getComputedStyle(row).borderTopWidth,
    };
  });
  const slots = [
    ...document.querySelectorAll('[data-settings-part="page"] > [data-settings-slot]'),
  ].map(rect);
  return {
    slots,
    titleX: rect(document.querySelector('[data-settings-part="page"] > header'))[0],
    paneRight: r2(left + content.clientWidth),
    paneLeft: r2(left),
    headerBottom:
      rect(document.querySelector('[data-settings-part="page"] > header'))[1] +
      rect(document.querySelector('[data-settings-part="page"] > header'))[3],
    groups,
    rows,
  };
};

/** One indentation step: the rows of a group start this far in from the group's title, and a nested group's title this far in from its parent's (`--ov-indent-step`). */
const STEP = 20;
/** The height a row's content makes it: 2 px over and under the tallest of the control, the help, the message lane and the 24 px slot with its 2 px margins, and the divider's one pixel unless it is the last of its group. */
const rowWants = (row, divider) => {
  const top = row.row[1];
  const bottoms = [
    row.control,
    row.help,
    row.lane,
    row.slot === null ? null : [row.slot[0], row.slot[1] + 2, row.slot[2], row.slot[3]],
  ]
    .filter((box) => box !== null && box[3] > 1)
    .map((box) => box[1] + box[3] - top);
  return Math.max(...bottoms) + 2 + (divider ? 1 : 0);
};

/** The rows and groups read from the page against the design's measures: the one indentation scale, the full-bleed line and divider, 32 px at the least, the reset slots in one column. */
function checkGeometry(page_, read, where, id) {
  const { groups, rows, titleX, paneRight, headerBottom } = read;
  check(rows.length > 0, where, 'page.rows.order', 'the page draws no rows');
  // What the page draws first (a group, a slot of the page, or the rows it has before its first group) starts under the heading's divider, with nothing between.
  const tops = [
    ...groups.filter((group) => group.levels === 0).map((group) => group.section[1]),
    ...rows.filter((row) => row.group === null).map((row) => row.row[1]),
    ...read.slots.map((slot) => slot[1]),
  ];
  check(
    tops.length > 0 && near(Math.min(...tops), headerBottom + 1),
    where,
    'page.list.start',
    `the page's first content starts ${tops.length === 0 ? '?' : round(Math.min(...tops) - headerBottom)} px under the heading, wanted the 1 px of the header's divider`,
  );
  for (const [index, group] of groups.entries()) {
    const barX = titleX + group.levels * STEP;
    check(
      group.bar !== null && near(group.bar[0], barX) && near(group.bar[3], 28),
      where,
      'page.list.start',
      `group ${group.name}: its bar is at ${group.bar?.slice(0, 1)}, ${group.bar?.[3]} px high, wanted x ${barX} and 28 px`,
    );
    check(
      group.heading !== null &&
        near(group.heading[0], group.bar?.[0] ?? -1) &&
        near(group.heading[3], group.folds ? 28 : 16),
      where,
      'page.list.start',
      `group ${group.name}: its title is at ${group.heading?.slice(0, 1)}, ${group.heading?.[3]} px high, wanted the bar's start and ${group.folds ? '28 (the trigger)' : 16} px`,
    );
    check(
      group.line !== null &&
        near(group.line[3], 1) &&
        near(group.line[0], group.heading[0] + group.heading[2] + 8),
      where,
      'page.list.start',
      `group ${group.name}: its line is ${group.line?.[3]} px thick and starts at ${group.line?.[0]}, wanted 1 px, 8 px after the title`,
    );
    check(
      group.line !== null && near(group.line[0] + group.line[2], paneRight, 1.01),
      where,
      'page.list.start',
      `group ${group.name}: its line ends at ${group.line === null ? '?' : round(group.line[0] + group.line[2])}, wanted the pane's edge ${paneRight} (full bleed)`,
    );
    check(
      group.rows === null || near(group.rows[0], barX + STEP),
      where,
      'page.list.start',
      `group ${group.name}: its rows start at ${group.rows?.[0]}, wanted ${barX + STEP}, one step in from its title`,
    );
    const next = groups[index + 1];
    if (next !== undefined && next.levels === group.levels)
      check(
        near(next.section[1], group.section[1] + group.section[3]),
        where,
        'page.list.start',
        `group ${next.name} starts ${round(next.section[1] - group.section[1] - group.section[3])} px under ${group.name}, wanted none`,
      );
  }
  const slotsAt = new Map();
  rows.forEach((row, index) => {
    const here_ = `${where} ${id}`;
    const wantX = titleX + row.levels * STEP;
    const siblings = rows.filter((other) => other.group === row.group);
    const last = siblings[siblings.length - 1] === row;
    check(
      near(row.row[0], wantX),
      here_,
      'page.rows.column',
      `${row.id} starts at ${row.row[0]}, wanted ${wantX}: ${row.group === null ? 'the title' : 'the title'} plus one step in per group it is in`,
    );
    const concise =
      (row.lane === null || row.lane[3] <= 1) && (row.help === null || HELP_LINE.has(row.id));
    if (!concise)
      check(
        row.lane !== null && near(row.lane[3], 16),
        here_,
        'page.rows.height',
        `${row.id} has no 16 px lane reserved (${JSON.stringify(row.lane)})`,
      );
    const want = Math.max(32 + (last ? 0 : 1), rowWants(row, !last));
    check(
      near(row.row[3], want),
      here_,
      'page.rows.height',
      `${row.id} is ${row.row[3]} px high, its content makes it ${want} (32 px at the least)`,
    );
    check(
      last
        ? row.divider === null
        : row.divider !== null &&
            near(row.divider[3], 1) &&
            near(row.divider[0], row.row[0]) &&
            near(row.divider[1], row.row[1] + row.row[3] - 1),
      here_,
      'page.rows.separator',
      `${row.id}: ${last ? 'the last row of a group draws a divider' : `its divider is ${JSON.stringify(row.divider)}, wanted 1 px at the row's foot from the row's start`}`,
    );
    if (row.divider !== null)
      check(
        near(row.divider[0] + row.divider[2], paneRight, 1.01),
        here_,
        'page.rows.separator',
        `${row.id}'s divider ends at ${round(row.divider[0] + row.divider[2])}, wanted the pane's edge ${paneRight}`,
      );
    if (row.divider !== null)
      check(
        row.dividerFill === read.dividerToken,
        here_,
        'page.rows.separator',
        `${row.id}'s divider is ${row.dividerFill}, the token --ov-border-subtle is ${read.dividerToken}`,
      );
    check(
      row.shadow === 'none' && row.border === '0px',
      here_,
      'page.rows.separator',
      `${row.id} has a shadow ${row.shadow} or border ${row.border}: the separator is its divider part`,
    );
    check(
      row.slot !== null && near(row.slot[2], 24) && near(row.slot[3], 24),
      here_,
      'page.rows.column',
      `${row.id} has a slot of ${JSON.stringify(row.slot?.slice(2))} for its Reset, wanted 24 x 24 in every row`,
    );
    if (row.slot !== null) {
      const key = `${row.levels}:${row.layout}`;
      slotsAt.set(key, new Set([...(slotsAt.get(key) ?? []), round(row.slot[0] - row.row[0])]));
    }
    if (index > 0 && rows[index - 1].group === row.group)
      check(
        near(row.row[1], rows[index - 1].row[1] + rows[index - 1].row[3]),
        here_,
        'page.rows.pitch',
        `${row.id} starts ${round(row.row[1] - rows[index - 1].row[1] - rows[index - 1].row[3])} px under the row above it, wanted none`,
      );
    if (row.layout === 'aligned') {
      check(
        row.control !== null && near(row.start - row.row[0], 208),
        here_,
        'page.rows.column',
        `${row.id}'s control starts ${row.control === null ? '?' : round(row.start - row.row[0])} px in, wanted 208 (the 200 px label column and 8)`,
      );
      check(
        row.control !== null && row.control[2] <= 420.01,
        here_,
        'page.rows.column',
        `${row.id}'s control is ${row.control?.[2]} px wide, wanted 420 at the most`,
      );
    }
  });
  for (const [key, set] of slotsAt)
    check(
      set.size === 1,
      `${where} ${id}`,
      'page.rows.column',
      `the reset slots of the rows at ${key} stand in ${set.size} columns (${[...set].join(', ')}): one column was wanted`,
    );
}

/** Reads the page's rows and what they are measured against: the divider token resolved in the page. */
async function readGeometry(page) {
  const read = await page.evaluate(READ_ROWS);
  read.dividerToken = await page.evaluate(() => {
    const probe = document.createElement('div');
    probe.style.cssText = 'background-color: var(--ov-border-subtle)';
    (document.querySelector('dialog[open]') ?? document.body).append(probe);
    const fill = getComputedStyle(probe).backgroundColor;
    probe.remove();
    return fill;
  });
  return read;
}

/** The rows each host page draws, in the order its sections declare them (the fixture's six host categories). */
const ROW_ORDER = {
  appearance:
    'themeMode,theme,density,textSize,tabLabels,windowMaterial,chromeOpacity,contentOpacity,menuOpacity,sheetOpacity,motion,reduceTransparency'
      .split(',')
      .map((key) => `appearance.${key}`),
  general: 'language,restoreSession,update_mode,check_interval_hours,whats_new,live_metrics'
    .split(',')
    .map((key) => `general.${key}`),
  editor:
    'theme,fontSize,fontWeight,lineHeight,formatOnPaste,formatOnType,lineNumbers,lineNumbersMinChars,folding,foldingHighlight,minimapEnabled,minimapSide,minimapSize,minimapScale,minimapShowSlider'
      .split(',')
      .map((key) => `editor.${key}`),
  terminal:
    'defaultShell,remoteShells,shellIntegration,theme,fontFamily,fontSize,lineHeight,cursorStyle,blinkingCursor,scrollback,copyOnSelect,multiLinePasteWarning,macOptionIsMeta,bell,confirmOnExit,wordSeparators,gpuAcceleration'
      .split(',')
      .map((key) => `terminal.${key}`),
  telemetry: 'level,crash_auto_send,profiling'.split(',').map((key) => `telemetry.${key}`),
  developer:
    'show_feature_channels,ui_inspection_enabled,pprof_enabled,plugin_pprof_enabled,pprof_port,registry_url,registry_public_key,gopath,pnpmpath,nodepath'
      .split(',')
      .map((key) => `developer.${key}`),
};

async function listPart(env) {
  const where = `${env.engine}@${env.viewportName} void`;
  const { page, context } = await openOn(env, 'terminal');
  try {
    // Every page: the host's order, the height each row's content makes it (32 px at the least), no gap between two rows, the divider of each row but a group's last, the column the reset slots end in, the one indentation scale.
    for (const entry of PAGES) {
      await goToPage(page, entry.id);
      await plant(env, page, 'rows');
      await sleep(80);
      const read = await readGeometry(page);
      const here_ = `${where} ${entry.id}`;
      checkGeometry(page, read, where, entry.id);
      const { rows } = read;
      const ids = rows.map((row) => row.id);
      const grouped = entry.id === 'appearance';
      check(
        read.groups.length > 0 &&
          read.groups.every((group) => group.name !== '' && !/^\s/.test(group.name)),
        here_,
        'page.list.start',
        `the page draws groups ${JSON.stringify(read.groups.map((group) => group.name))}: every host page is grouped under titled separators`,
      );
      const order = ROW_ORDER[entry.id];
      check(
        JSON.stringify(ids) === JSON.stringify(order),
        here_,
        'page.rows.order',
        `the rows are ${ids.join(', ')}, wanted ${order.join(', ')}`,
      );
      if (grouped) {
        const names = read.groups.map((group) => `${group.levels}:${group.name}`);
        const expected = [
          '0:Theme',
          '0:Layout & Text',
          '0:Window Material',
          '1:Opacity',
          '0:Accessibility',
        ];
        check(
          JSON.stringify(names) === JSON.stringify(expected),
          here_,
          'page.rows.order',
          `the groups are ${JSON.stringify(names)}, wanted ${JSON.stringify(expected)}`,
        );
        const picker = await page
          .locator('[data-settings-row="appearance.theme"] [role="radiogroup"]')
          .evaluate((grid) => {
            const previews = [...grid.querySelectorAll('[data-ov-theme]')];
            const cards = [...grid.querySelectorAll('label')].map((label) =>
              label.getBoundingClientRect(),
            );
            return {
              themes: previews.map((preview) => preview.dataset.ovTheme).sort(),
              swatches: previews.every(
                (preview) =>
                  preview.children.length === 5 &&
                  preview.getBoundingClientRect().width > 0 &&
                  preview.getBoundingClientRect().height > 0,
              ),
              width: grid.getBoundingClientRect().width,
              columns: new Set(cards.map((box) => box.x)).size,
              rows: new Set(cards.map((box) => box.y)).size,
            };
          });
        check(
          JSON.stringify(picker.themes) === JSON.stringify([...THEMES].sort()) &&
            picker.swatches &&
            near(picker.width, 420) &&
            picker.columns === 2 &&
            picker.rows === 5,
          here_,
          'page.list.start',
          `the desktop picker is not the 2 × 5 grid of theme swatches in the 420 px control column: ${JSON.stringify(picker)}`,
        );
      }
      // A folded group holds its rows back: opened, its rows must stand where the geometry says, and its title stays on the bar's start.
      const triggers = page.locator(
        `[data-settings-part="page"][data-settings-page-id="${entry.id}"] [data-settings-group] > [data-ov-part="bar"] button[aria-expanded]`,
      );
      for (let block = 0; block < (await triggers.count()); block += 1) {
        const trigger = triggers.nth(block);
        const folded = (await trigger.getAttribute('aria-expanded')) === 'false';
        if (folded) {
          await trigger.click();
          await sleep(80);
        }
        checkGeometry(page, await readGeometry(page), `${where} ${entry.id} opened`, entry.id);
        if (folded) {
          await trigger.click();
          await sleep(80);
        }
      }
    }
  } finally {
    await context.close();
  }
}

async function listLightPart(env) {
  // The divider's and the line's colour in Light, the other theme: the token of the theme, not the Void's.
  const where = `${env.engine}@${env.viewportName} light`;
  const { page, context } = await openOn(env, 'terminal', { theme: 'light' });
  try {
    const read = await readGeometry(page);
    const divider = read.rows.find((row) => row.divider !== null);
    check(
      divider !== undefined && divider.dividerFill === read.dividerToken,
      where,
      'page.rows.separator',
      `the divider is ${divider?.dividerFill}, the token --ov-border-subtle is ${read.dividerToken}`,
    );
    check(
      read.groups.length > 0 && read.groups.every((group) => group.lineFill === read.dividerToken),
      where,
      'page.rows.separator',
      `a group's line is ${read.groups.map((group) => group.lineFill).join(' ')}, the token --ov-border-subtle is ${read.dividerToken}`,
    );
  } finally {
    await context.close();
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
async function scrollPart(env) {
  const where = `${env.engine}@${env.viewportName}`;
  const { page, context } = await openOn(env, 'editor');
  try {
    const read = () =>
      page.evaluate(() => {
        const r2 = (value) => Math.round(value * 100) / 100;
        const rect = (element) => {
          const b = element.getBoundingClientRect();
          return [r2(b.x), r2(b.y), r2(b.width), r2(b.height)];
        };
        const content = document.querySelector('[data-settings-part="content"]');
        const rows = [...document.querySelectorAll('[data-settings-row]')];
        const style = getComputedStyle(content);
        return {
          content: rect(content),
          top: content.scrollTop,
          scrollHeight: content.scrollHeight,
          clientHeight: content.clientHeight,
          overflowY: style.overflowY,
          overflowX: style.overflowX,
          overscroll: style.overscrollBehaviorY,
          nav: rect(document.querySelector('[data-settings-part="nav"]')),
          navTop: document.querySelector('[data-settings-part="tree-scroll"]').scrollTop,
          header: rect(
            document.querySelector('dialog [data-ov-part="header"]') ??
              document.querySelector('[data-settings-part="caption"]'),
          ),
          heading: rect(document.querySelector('[data-settings-part="page"] > header')),
          lastRow: rect(rows[rows.length - 1]),
          rows: rows.length,
        };
      });
    const at = await read();
    check(
      at.overflowY === 'auto' && at.overflowX === 'hidden',
      where,
      'page.scroll.pane',
      `the page's pane has overflow ${at.overflowX} / ${at.overflowY}, wanted hidden / auto`,
    );
    check(
      at.overscroll === 'contain',
      where,
      'page.scroll.pane',
      `the page's pane has overscroll-behavior ${at.overscroll}, wanted contain (a scroll that reaches its end does not scroll the page behind)`,
    );
    check(
      at.scrollHeight > at.clientHeight + 100,
      where,
      'page.scroll.pane',
      `Editor's ${at.rows} rows do not overflow the pane (${at.scrollHeight} in ${at.clientHeight}): the check needs a long page`,
    );
    // A wheel over the page scrolls the page's pane, and the heading goes with the rows; the header and the navigation stay. An engine can animate the wheel
    // (WebKit on Linux, about 200 ms), so the pane is read once it has gone as far as the check asks and stands still, not at its first movement.
    const centre = [at.content[0] + at.content[2] / 2, at.content[1] + at.content[3] / 2];
    await page.mouse.move(centre[0], centre[1]);
    await page.mouse.wheel(0, 300);
    await page
      .waitForFunction(
        () => {
          const { scrollTop } = document.querySelector('[data-settings-part="content"]');
          const rests = scrollTop > 100 && window.probeScrollTop === scrollTop;
          window.probeScrollTop = scrollTop;
          return rests;
        },
        null,
        { polling: 100, timeout: 2000 },
      )
      .catch(() => undefined);
    const moved = await read();
    check(
      moved.top > 100,
      where,
      'page.scroll.wheel',
      `a wheel of 300 px moved the page's pane ${moved.top} px`,
    );
    check(
      near(moved.heading[1], at.heading[1] - moved.top, 1.01),
      where,
      'page.scroll.wheel',
      `the heading is at ${moved.heading[1]} after a scroll of ${moved.top}, wanted ${round(at.heading[1] - moved.top)}: it goes with the rows`,
    );
    check(
      JSON.stringify(moved.nav) === JSON.stringify(at.nav) && moved.navTop === at.navTop,
      where,
      'page.scroll.wheel',
      'the tree moved or scrolled with the page',
    );
    check(
      JSON.stringify(moved.header) === JSON.stringify(at.header),
      where,
      'page.scroll.wheel',
      'the header moved with the page',
    );
    // To the end: the last row stands the page's 16 px inset above the pane's edge.
    await page.evaluate(() => {
      const content = document.querySelector('[data-settings-part="content"]');
      content.scrollTop = content.scrollHeight;
    });
    await sleep(120);
    const end = await read();
    check(
      near(end.content[1] + end.content[3] - (end.lastRow[1] + end.lastRow[3]), 16, 1.01),
      where,
      'page.scroll.end',
      `the last row ends ${round(end.content[1] + end.content[3] - (end.lastRow[1] + end.lastRow[3]))} px above the pane's edge, wanted the page's 16 px inset`,
    );
    // A new page starts at the top, as the mock's does (a page opened from a scrolled one is not left where the last one was). Editor is the page on
    // screen, and the body does nothing for the page that is already open, so the check leaves it for General and comes back.
    await goToPage(page, 'general');
    await sleep(120);
    await goToPage(page, 'editor');
    await sleep(150);
    const next = await read();
    check(
      next.top === 0,
      where,
      'page.scroll.reset',
      `Editor opened scrolled ${next.top} px down (it was left scrolled ${end.top} px down): a page starts at the top`,
    );
    check(
      near(next.heading[1], next.content[1], 1.01),
      where,
      'page.scroll.reset',
      `Editor heading starts at ${next.heading[1]}, wanted the pane's top ${round(next.content[1])}`,
    );
    // A page that fits has nothing to scroll.
    await goToPage(page, 'general');
    await sleep(120);
    const short = await read();
    check(
      short.scrollHeight <= short.clientHeight,
      where,
      'page.scroll.fits',
      `General scrolls at the default viewport (${short.scrollHeight} in ${short.clientHeight})`,
    );
  } finally {
    await context.close();
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
/** What a state of the body is: the box, the stack's children and their type, the Tab stops of the open sheet. Runs in the page. */
const READ_STATE = () => {
  const r2 = (value) => Math.round(value * 100) / 100;
  const rect = (element) => {
    if (element === null || element === undefined) return null;
    const b = element.getBoundingClientRect();
    return [r2(b.x), r2(b.y), r2(b.width), r2(b.height)];
  };
  const type = (element) => {
    if (element === null || element === undefined) return null;
    const s = getComputedStyle(element);
    return `${s.fontSize}/${s.lineHeight} ${s.fontWeight} ${s.color}`;
  };
  const state = document.querySelector('[data-settings-state]');
  const pane = state?.closest('[data-settings-part="content"]');
  const container =
    pane ??
    document.querySelector('dialog [data-ov-part="body"]') ??
    document.querySelector('[data-settings-part="window"]');
  const kids = state === null ? [] : [...state.children];
  const stops = [
    ...document.querySelectorAll('dialog button, dialog input, dialog select, dialog [tabindex]'),
  ]
    .filter((element) => element.getAttribute('tabindex') !== '-1')
    .map((element) => element.getAttribute('aria-label') ?? element.textContent);
  return {
    kind: state?.getAttribute('data-settings-state') ?? null,
    role: state?.getAttribute('role') ?? null,
    text: state?.textContent ?? null,
    state: rect(state),
    container: rect(container),
    inPane: Boolean(pane),
    kids: kids.map((kid) => ({
      tag: kid.tagName.toLowerCase(),
      rect: rect(kid),
      type: type(kid),
      text: kid.textContent,
    })),
    stack:
      state === null
        ? null
        : (({ rowGap, alignItems, justifyContent, flexDirection, textAlign }) => ({
            rowGap,
            alignItems,
            justifyContent,
            flexDirection,
            textAlign,
          }))(getComputedStyle(state)),
    navs: document.querySelectorAll('[data-settings-part="nav"]').length,
    pages: document.querySelectorAll('[data-settings-part="nav"] [data-ov-id]').length,
    rows: document.querySelectorAll('[data-settings-row]').length,
    retry: rect(document.querySelector('[data-settings-part="retry"]')),
    focus:
      document.activeElement?.getAttribute('data-settings-part') ??
      document.activeElement?.getAttribute('aria-label') ??
      document.activeElement?.tagName.toLowerCase() ??
      null,
    stops,
  };
};

async function statesPart(env) {
  const where = `${env.engine}@${env.viewportName}`;
  const centred = (r, id, what) => {
    const cx = r.state[0] + r.state[2] / 2 - (r.container[0] + r.container[2] / 2);
    const cy = r.state[1] + r.state[3] / 2 - (r.container[1] + r.container[3] / 2);
    check(
      Math.abs(cx) <= 1.5 && Math.abs(cy) <= 1.5,
      where,
      id,
      `${what} is ${round(cx)} px and ${round(cy)} px off the centre of ${r.inPane ? 'the content pane' : 'the sheet body'}`,
    );
  };
  // Loading: the host has not answered. One line, a status, nothing to change but Close.
  {
    const { page, context } = await openFixture(env, 'case=sheet&host=held');
    try {
      await page.keyboard.press(
        (await page.evaluate(() => /mac/i.test(navigator.platform)))
          ? 'Meta+Comma'
          : 'Control+Comma',
      );
      await page.waitForSelector('dialog[open] [data-settings-state="loading"]', {
        timeout: 10_000,
      });
      await plant(env, page);
      await sleep(150);
      const r = await page.evaluate(READ_STATE);
      check(
        r.role === 'status' && /^Loading settings/.test(r.text ?? ''),
        where,
        'page.states.loading',
        `loading is a ${r.role} saying ${JSON.stringify(r.text)}, wanted a status that says Loading settings…`,
      );
      check(
        r.navs === 0 && r.rows === 0,
        where,
        'page.states.loading',
        `${r.navs} navigations and ${r.rows} rows while loading: nothing is to be changed yet`,
      );
      check(
        JSON.stringify(r.stops) === JSON.stringify(['Close']),
        where,
        'page.states.loading',
        `the Tab stops while loading are ${JSON.stringify(r.stops)}, wanted Close alone`,
      );
      centred(r, 'page.states.loading', 'the loading line');
      await page.evaluate(() => window.__release());
      await page.waitForSelector('dialog[open] [data-settings-row]', { timeout: 5000 });
      const after = await page.evaluate(READ_STATE);
      check(
        after.kind === null && after.navs === 1,
        where,
        'page.states.loading',
        "the host's answer did not replace the loading line with the pages",
      );
    } finally {
      await context.close();
    }
  }
  // Could not load: an alert with the one thing to do, the keyboard on it, and Retry asks again.
  {
    const { page, context } = await openFixture(env, 'case=sheet&host=failed');
    try {
      await page.keyboard.press(
        (await page.evaluate(() => /mac/i.test(navigator.platform)))
          ? 'Meta+Comma'
          : 'Control+Comma',
      );
      await page.waitForSelector('dialog[open] [data-settings-state="failed"]', {
        timeout: 10_000,
      });
      await plant(env, page);
      await sleep(150);
      const r = await page.evaluate(READ_STATE);
      check(
        r.role === 'alert',
        where,
        'page.states.failed',
        `could not load is a ${r.role}, wanted an alert`,
      );
      check(
        r.kids.length === 3 &&
          /Couldn.t load settings/.test(r.kids[0]?.text ?? '') &&
          r.kids[2]?.tag === 'button' &&
          r.kids[2]?.text === 'Retry',
        where,
        'page.states.failed',
        `could not load draws ${JSON.stringify(r.kids.map((kid) => `${kid.tag}:${kid.text}`))}, wanted a title, a sentence and Retry`,
      );
      check(
        r.focus === 'retry',
        where,
        'page.states.failed',
        `the keyboard is on ${r.focus}, wanted Retry: the one thing to do`,
      );
      check(
        JSON.stringify(r.stops) === JSON.stringify(['Close', 'Retry']),
        where,
        'page.states.failed',
        `the Tab stops are ${JSON.stringify(r.stops)}, wanted Close and Retry`,
      );
      centred(r, 'page.states.failed', 'the alert');
      // Against the mock's `H.empty` of a page that could not load: the title and the sentence's type, the 8 px between them and Retry, the button's height, everything centred.
      const mock = mockOf(env, 'void').failed;
      const shell = await reading(page);
      const [title, sentence, button] = r.kids.map((kid) => kid.rect);
      const mTitle = box(mock, 'stateTitle');
      const mText = box(mock, 'stateText');
      const mButton = box(mock, 'stateButton');
      sameStyle(where, 'page.states.type', 'the title', mock, shell, 'stateTitle', [
        'color',
        'fontSize',
        'fontWeight',
        'lineHeight',
      ]);
      sameStyle(where, 'page.states.type', 'the sentence', mock, shell, 'stateText', [
        'color',
        'fontSize',
        'fontWeight',
        'lineHeight',
      ]);
      check(
        near(sentence[1] - (title[1] + title[3]), mText[1] - (mTitle[1] + mTitle[3])),
        where,
        'page.states.anatomy',
        `the sentence is ${round(sentence[1] - (title[1] + title[3]))} px under the title, the mock's ${mText[1] - (mTitle[1] + mTitle[3])}`,
      );
      check(
        near(button[1] - (sentence[1] + sentence[3]), mButton[1] - (mText[1] + mText[3])),
        where,
        'page.states.anatomy',
        `Retry is ${round(button[1] - (sentence[1] + sentence[3]))} px under the sentence, the mock's ${mButton[1] - (mText[1] + mText[3])}`,
      );
      check(
        near(button[3], mButton[3]),
        where,
        'page.states.anatomy',
        `Retry is ${button[3]} px high, the mock's ${mButton[3]}`,
      );
      const centre = (rect) => rect[0] + rect[2] / 2;
      check(
        Math.abs(centre(title) - centre(sentence)) <= 1 &&
          Math.abs(centre(title) - centre(button)) <= 1,
        where,
        'page.states.anatomy',
        'the title, the sentence and Retry do not share one centre',
      );
      sameStyle(where, 'page.states.type', 'the stack', mock, shell, 'stateStack', [
        'textAlign',
        'alignItems',
        'flexDirection',
      ]);
      // Retry asks the host again: it answers this time, and the pages are there.
      const before = await page.evaluate(() => window.__host.calls.snapshot);
      await page.locator('[data-settings-part="retry"]').click();
      await page.waitForSelector('dialog[open] [data-settings-row]', { timeout: 5000 });
      const asked = (await page.evaluate(() => window.__host.calls.snapshot)) - before;
      check(
        asked === 1,
        where,
        'page.states.failed',
        `Retry asked the host ${asked} times, wanted once`,
      );
    } finally {
      await context.close();
    }
  }
  // Nothing to show: a host with no settings.
  {
    const { page, context } = await openFixture(env, 'case=sheet&host=empty');
    try {
      await page.keyboard.press(
        (await page.evaluate(() => /mac/i.test(navigator.platform)))
          ? 'Meta+Comma'
          : 'Control+Comma',
      );
      await page.waitForSelector('dialog[open] [data-settings-state="empty"]', { timeout: 10_000 });
      await plant(env, page);
      await sleep(150);
      const r = await page.evaluate(READ_STATE);
      check(
        r.role === 'status' && /no settings/i.test(r.text ?? ''),
        where,
        'page.states.empty',
        `nothing to show is a ${r.role} saying ${JSON.stringify(r.text)}, wanted a status that says the host has no settings`,
      );
      check(
        r.inPane && r.navs === 1 && r.pages === 0 && r.rows === 0,
        where,
        'page.states.empty',
        `an empty inventory must keep the sidebar without inventing pages or fields; found ${r.navs} navigations, ${r.pages} pages and ${r.rows} fields`,
      );
      check(
        JSON.stringify(r.stops) === JSON.stringify(['Close', 'Search settings']),
        where,
        'page.states.empty',
        `empty Settings has Tab stops ${JSON.stringify(r.stops)}, wanted Close and search (there is no tree)`,
      );
      centred(r, 'page.states.empty', 'the empty line');
    } finally {
      await context.close();
    }
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
/**
 * The paint the page's tokens name, in every theme: the selected row, a hovered row, a focused one, the title, the description, the group's label, a separator and the sheet's fill are read as the engine computes them and
 * compared with the token each is made of (a probe element resolves the token in the same place). Runs in the page; `theme` is flipped on <html> first.
 */
const READ_TOKENS = () => {
  const dialog = document.querySelector('dialog[open]') ?? document.body;
  const probe = document.createElement('div');
  dialog.append(probe);
  const resolve = (property, value) => {
    probe.style.cssText = `${property}: ${value}`;
    return getComputedStyle(probe)[property];
  };
  const q = (selector) => document.querySelector(selector);
  const selected = getComputedStyle(
    q('[data-settings-part="nav"] [data-ov-id][aria-selected="true"]'),
  );
  const group = getComputedStyle(q('[data-settings-group] [data-ov-part="heading"]'));
  const line = getComputedStyle(q('[data-settings-group] [data-ov-part="line"]'));
  const divider = q('[data-settings-row] [data-ov-part="divider"]');
  const title = getComputedStyle(q('[data-settings-part="page"] > header > :first-child'));
  const subtitle = getComputedStyle(q('[data-settings-part="page"] > header > p'));
  const rows = [...document.querySelectorAll('[data-settings-row]')];
  const frame = getComputedStyle(
    q('dialog [data-ov-part="frame"]') ?? q('[data-settings-part="window"]'),
  );
  const caption = getComputedStyle(
    q('dialog [data-ov-part="header"]') ?? q('[data-settings-part="caption"]'),
  );
  const nav = getComputedStyle(q('[data-settings-part="nav"]'));
  const content = getComputedStyle(q('[data-settings-part="content"]'));
  const chrome = resolve('background-color', 'var(--ov-surface-chrome)');
  const clear = resolve('background-color', 'transparent');
  const result = {
    selectedFill: [
      selected.backgroundColor,
      resolve('background-color', 'var(--ov-selection-inactive)'),
    ],
    title: [title.color, resolve('color', 'var(--ov-fg)')],
    subtitle: [subtitle.color, resolve('color', 'var(--ov-fg-muted)')],
    group: [group.color, resolve('color', 'var(--ov-fg)')],
    separator: [
      divider === null ? 'none' : getComputedStyle(divider).backgroundColor,
      resolve('background-color', 'var(--ov-border-subtle)'),
    ],
    groupLine: [line.backgroundColor, resolve('background-color', 'var(--ov-border-subtle)')],
    frame: [frame.backgroundColor, resolve('background-color', 'var(--ov-surface-sheet)')],
    caption: [caption.backgroundColor, chrome],
    navGutter: [nav.boxShadow.includes(chrome), true],
    contentGutter: [content.boxShadow.includes(chrome), true],
    // Each pane sees the one sheet fill; a second translucent layer makes the opacity control inaccurate.
    navSurface: [nav.backgroundColor, clear],
    contentSurface: [content.backgroundColor, clear],
  };
  probe.remove();
  return result;
};

async function paintPart(env) {
  const where = `${env.engine}@${env.viewportName}`;
  const { page, context } = await openOn(env, 'terminal');
  try {
    for (const theme of THEMES) {
      await page.evaluate(
        (id) => document.documentElement.setAttribute('data-ov-theme', id),
        theme,
      );
      await sleep(80);
      const read = await page.evaluate(READ_TOKENS);
      for (const [name, [got, token]] of Object.entries(read))
        check(
          got === token,
          `${where} ${theme}`,
          'page.paint',
          `${name} is ${got}, the token it names is ${token}`,
        );
    }
  } finally {
    await context.close();
  }
}

/** Runs the parts of the section `page` for one engine and viewport. */
export async function pageSection(env) {
  const timed = async (part, run) => {
    const from = Date.now();
    await run(env);
    note(
      'page',
      `seconds ${env.engine}@${env.viewportName} ${part}`,
      round((Date.now() - from) / 1000),
    );
  };
  if (wants(env, 'nav')) await timed('nav', navPart);
  if (wants(env, 'navstates')) await timed('navstates', navStatesPart);
  if (wants(env, 'group')) await timed('group', groupPart);
  if (wants(env, 'heading')) await timed('heading', headingPart);
  if (wants(env, 'list')) {
    await timed('list', listPart);
    await timed('list light', listLightPart);
  }
  if (wants(env, 'scroll')) await timed('scroll', scrollPart);
  if (wants(env, 'states')) await timed('states', statesPart);
  if (wants(env, 'paint')) await timed('paint', paintPart);
}
