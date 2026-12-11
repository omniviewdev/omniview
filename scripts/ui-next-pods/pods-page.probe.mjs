// Probes the real Pods list in WebKit and Chromium. The app and the kubectl oracle read the same cluster.
//
//   node scripts/ui-next-pods/pods-page.probe.mjs             (run from the worktree root)
//
//   PAGE_URL=<url>            base URL of the real host; opens Pods through the plugin landing and the resource sidebar
//   KUBECONFIG_PATH=<file>    kubeconfig for the test cluster
//   AXE=<path to axe.min.js>  optional override for the kit's installed axe-core
//   ENGINES=webkit,chromium   VIEWPORTS=1440x900,1280x800   (defaults: both of each)
//   SECTIONS=keyboard,structured,names,axe,counts,shift   (default: these six)
//   SECTIONS=phase PHASE_NAMESPACE=<name>   isolated namespace with Pods and admitted Phase projection
//   REPORT=<file>             write every assertion, focus order, axe result and sample table as JSON
//
// One line per assertion: PASS|FAIL [engine viewport] name -- measured value. INFO lines are measurements with no bar. Exit code 1 on any FAIL.
//
//   keyboard  Filter-row tab order, picker navigation and multiselect, literal search, inline clear and focus, Refresh (Enter and Space, focus
//             kept, aria-disabled, description) -- WebKit on macOS skips buttons with Tab: Alt+Tab there, as the kit's probes do
//   names     aria snapshot, the names the plan fixes, a name on every control, no `title` attribute
//   axe       axe-core in six states: ready, filter, search with a result, search without, during Refresh, after it
//   counts    footer and State choices against kubectl, closed-picker work, all rows reached by scrolling
//   shift     requestAnimationFrame samples of six rectangles around the user's own Refresh: movement must be 0
import { writeFileSync } from 'node:fs';
import { clearFilters, stateCounts, stateList, stateTrigger, toggleState } from './filter-picker.mjs';
import { kubectl, openPods, readPage } from './parity.mjs';
import { ENGINES, VIEWPORTS, check, findAxe, info, installHelpers, readKube, results, sleep, tally } from './pods-page.probe-lib.mjs';

const PAGE_URL = process.env.PAGE_URL ?? 'http://127.0.0.1:34302/';
const engineNames = (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',');
const viewportNames = (process.env.VIEWPORTS ?? Object.keys(VIEWPORTS).join(',')).split(',');
const sections = new Set((process.env.SECTIONS ?? 'keyboard,structured,names,axe,counts,shift').split(','));
const axe = findAxe();
const report = { focusOrder: {}, axe: {}, counts: {}, shift: {}, snapshot: {}, dom: {} };

// ---------------------------------------------------------------------------------------------------------------------------
const active = (page) => page.evaluate(() => window.__p.describe(document.activeElement));
const footerText = (page) => page.evaluate(() => window.__p.pane()?.querySelector('[data-ov-part=footer] [role=status]')?.textContent?.trim() ?? null);
const slotText = (page) => page.evaluate(() => window.__p.pane()?.querySelector('[data-ov-slot]')?.textContent?.trim() ?? '');
const filterRow = (page) => page.getByRole('group', { name: 'Search and filter Pods', exact: true });
const rowCount = (page) => page.getByRole('region', { name: 'Pods', exact: true }).locator('tbody tr').count();
const stopKey = (d) => `${d.role}:${d.name}`;
const search = (page) => page.evaluate(() => {
  const i = window.__p.pane()?.querySelector('input[type=search]');
  return i ? { value: i.value, focused: document.activeElement === i } : null;
});

async function fresh(page) {
  const panel = page.getByRole('dialog', { name: 'Filter fields' });
  if (await panel.isVisible()) await panel.getByRole('button', { name: 'Close filter fields' }).click();
  if (await clearFilters(page).isVisible()) await clearFilters(page).click();
  const field = page.getByRole('searchbox', { name: 'Search Pods', exact: true });
  await field.fill('');
  await field.press('Enter');
  await page.waitForFunction(() => /^\d[\d,]* Pods$/.test(window.__p.pane()?.querySelector('[data-ov-part=footer] [role=status]')?.textContent?.trim() ?? ''));
  await page.waitForFunction(() => {
    const refresh = window.__p.pane()?.querySelector('button[aria-label="Refresh Pods"]');
    return refresh && refresh.getAttribute('aria-disabled') !== 'true' && !refresh.disabled;
  });
}

const keyFor = (engine, back) => `${engine === 'webkit' && process.platform === 'darwin' ? 'Alt+' : ''}${back ? 'Shift+' : ''}Tab`;
async function press(page, engine, back = false) {
  await page.keyboard.press(keyFor(engine, back));
  await sleep(40);
  return active(page);
}
async function tabTo(page, engine, pred, max = 8) {
  for (let i = 0; i < max; i += 1) {
    const d = await press(page, engine, false);
    if (pred(d)) return d;
    if (!d.inPage) return null;
  }
  return null;
}
const isRefresh = (d) => d.role === 'button' && d.name === 'Refresh Pods';
const isSearch = (d) => d.role === 'searchbox';
const expectedFooter = (total, k) => (k === total ? `${total} Pods` : `${k} of ${total} Pods`);
const nameMatches = (kube, q) => kube.filter((p) => `${p.name} ${p.namespace}`.toLowerCase().includes(q)).length;
const orderOf = (stops) => stops.map((d) => `${stopKey(d)}${d.pressed === null || d.pressed === undefined ? '' : `[pressed=${d.pressed}]`}`);

async function waitFooter(page, text, ms) {
  const t0 = Date.now();
  while (Date.now() - t0 < ms) {
    if ((await footerText(page)) === text) return Date.now() - t0;
    await sleep(15);
  }
  return null;
}

// ---------------------------------------------------------------------------------------------------------------------------
async function keyboard(page, engine, s) {
  await fresh(page);
  const kube = readKube();
  const total = kube.length;
  const t = tally(kube);

  // Only the row's own stops count here. Column headings and identity links remain reachable in the table.
  const fieldControl = page.getByRole('searchbox', { name: 'Search Pods' });
  await fieldControl.focus();
  const stops = ['searchbox:Search Pods', 'button:Add filter', 'button:State'];
  if (await filterRow(page).locator('[data-ov-filter-field=phase]').isVisible()) stops.push('button:Phase');
  stops.push('button:Node', 'button:Labels', 'button:Annotations');
  const forward = [await active(page)];
  for (let i = 1; i < stops.length; i += 1) forward.push(await press(page, engine));
  const backward = [];
  for (let i = 1; i < stops.length; i += 1) backward.push(await press(page, engine, true));
  report.focusOrder[s] = { forward: orderOf(forward), backward: orderOf(backward) };
  check(s, 'Tab reaches Filter before the pinned fields', JSON.stringify(forward.map(stopKey)) === JSON.stringify(stops), orderOf(forward));
  check(s, 'Shift+Tab visits the same controls in reverse', JSON.stringify(backward.map(stopKey)) === JSON.stringify(stops.slice(0, -1).reverse()), orderOf(backward));
  check(s, 'table rows and cells are not tab stops', await page.locator('tbody tr[tabindex="0"], tbody td[tabindex="0"]').count() === 0);

  await stateTrigger(page).focus();
  await page.keyboard.press('Enter');
  const list = stateList(page);
  await list.waitFor();
  const completed = list.getByRole('checkbox', { name: 'Completed', exact: true });
  const running = list.getByRole('checkbox', { name: 'Running', exact: true });
  for (let i = 0; i < 20 && !(await completed.evaluate((el) => document.activeElement === el)); i += 1) await press(page, engine);
  check(s, 'keyboard reaches Completed without changing the result', await completed.evaluate((el) => document.activeElement === el) && (await footerText(page)) === `${total} Pods`);
  await page.keyboard.press('Space');
  check(s, 'Space applies the focused choice', await completed.isChecked() && await waitFooter(page, expectedFooter(total, t.completed), 1500) !== null);
  for (let i = 0; i < 8 && !(await running.evaluate((el) => document.activeElement === el)); i += 1) await press(page, engine, true);
  await page.keyboard.press('Space');
  check(s, 'adding Running ORs the two checked states', await running.isChecked() && await completed.isChecked() && await waitFooter(page, expectedFooter(total, t.running + t.completed), 1500) !== null);
  await page.keyboard.press('Escape');
  check(s, 'Escape returns to State without dropping applied choices', !(await list.isVisible())
    && await stateTrigger(page).evaluate((button) => document.activeElement === button)
    && await footerText(page) === expectedFooter(total, t.running + t.completed));
  check(s, 'speech input can target the visible selected State and its additional choice',
    await filterRow(page).getByRole('button', { name: /^State\s+(?:Running|Completed)\s+\+1$/ }).isVisible());

  // ---- 3. The search.
  await fresh(page);
  await page.getByRole('heading', { level: 1, name: 'Pods', exact: true }).click();
  const field = await tabTo(page, engine, isSearch);
  check(s, 'Tab reaches the search field', Boolean(field) && field.name === 'Search Pods', field && stopKey(field));
  const debounceQ = 'cart';
  const kDebounce = nameMatches(kube, debounceQ);
  await page.keyboard.type(debounceQ, { delay: 25 });
  const tEnd = Date.now();
  await sleep(120);
  check(s, 'typed text is NOT applied at once', (await footerText(page)) === `${total} Pods`, await footerText(page));
  const ms = await waitFooter(page, expectedFooter(total, kDebounce), 1500);
  const applied = ms === null ? null : Date.now() - tEnd;
  check(s, 'typed text is applied ~500 ms after the last key', applied !== null && applied >= 380 && applied <= 900, { appliedAfterMs: applied, footer: await footerText(page), expected: expectedFooter(total, kDebounce) });
  check(s, 'the clear control exists while there is text and is out of the tab order', await page.evaluate(() => { const b = document.querySelector('input[type=search]')?.parentElement?.querySelector('button'); return Boolean(b) && b.tabIndex === -1; }), await page.evaluate(() => { const b = document.querySelector('input[type=search]')?.parentElement?.querySelector('button'); return b ? { name: b.getAttribute('aria-label'), tabindex: b.getAttribute('tabindex') } : null; }));
  check(s, 'text alone has no duplicate Clear command', await clearFilters(page).count() === 0);
  const afterText = await press(page, engine);
  check(s, 'Tab skips the text clear affordance and reaches Add filter', afterText.name === 'Add filter', stopKey(afterText));
  // Escape
  await page.locator('input[type=search]').click();
  await page.evaluate(() => { window.__esc = null; document.addEventListener('keydown', (e) => { if (e.key === 'Escape') window.__esc = { prevented: e.defaultPrevented }; }); });
  await page.keyboard.press('Escape');
  const t0 = Date.now();
  const cleared = await waitFooter(page, `${total} Pods`, 600);
  const afterEsc = await search(page);
  check(s, 'Escape clears the text and keeps focus in the field', afterEsc?.value === '' && afterEsc.focused, afterEsc);
  check(s, 'Escape applies the cleared search at once', cleared !== null && cleared < 300, { ms: cleared, footer: await footerText(page) });
  const esc = await page.evaluate(() => window.__esc);
  check(s, 'Escape does not bubble to the shell (document listener not reached)', esc === null, esc === null ? 'not reached' : `reached, defaultPrevented=${esc.prevented}`);
  check(s, 'structured clear is absent with nothing applied', await clearFilters(page).count() === 0);
  void t0;
  // Enter
  await page.keyboard.type('nightly', { delay: 20 });
  await page.keyboard.press('Enter');
  const kNightly = nameMatches(kube, 'nightly');
  const enterMs = await waitFooter(page, expectedFooter(total, kNightly), 300);
  check(s, 'Enter applies the search at once (< 300 ms, debounce is 500)', enterMs !== null && enterMs < 300, { ms: enterMs, footer: await footerText(page), expected: expectedFooter(total, kNightly) });
  // Clear a structured condition and any pending text through the row, by pointer and by keyboard.
  for (const method of ['pointer', 'Enter', 'Space']) {
    await toggleState(page, 'Completed');
    await fieldControl.fill('nightly');
    const clear = clearFilters(page);
    if (method === 'pointer') await clear.click();
    else await clear.press(method);
    const afterClear = await search(page);
    check(s, `Clear (${method}) cancels search and State and returns focus`, afterClear?.focused && afterClear.value === '' && !(await clear.isVisible()) && await waitFooter(page, `${total} Pods`, 1500) !== null, afterClear);
  }

  // ---- 4. Refresh: reachable, operable, keeps focus, says why it is unavailable.
  await fresh(page);
  await page.getByRole('heading', { level: 1, name: 'Pods', exact: true }).click();
  const refresh = await tabTo(page, engine, isRefresh);
  check(s, 'Tab reaches Refresh', Boolean(refresh), refresh && stopKey(refresh));
  const idle = await active(page);
  check(s, 'Refresh is available at rest (no aria-disabled)', idle.ariaDisabled !== 'true' && !idle.disabled, { ariaDisabled: idle.ariaDisabled, disabled: idle.disabled });
  for (const key of ['Enter', 'Space']) {
    await page.keyboard.press(key);
    const samples = [];
    const t1 = Date.now();
    let updatedAt = null;
    let phases = [];
    while (Date.now() - t1 < 4000) {
      const d = await active(page);
      const slot = await slotText(page);
      const phase = slot.includes('Refreshing') ? 'refreshing' : slot.includes('Updated') ? 'updated' : 'idle';
      if (phases.at(-1) !== phase) phases.push(phase);
      samples.push({ phase, d });
      if (phase === 'refreshing' && samples.length === 2) await page.keyboard.press('Enter'); // a second ask while felt is ignored
      if (phase === 'updated') { updatedAt = Date.now() - t1; break; }
      await sleep(25);
    }
    const felt = samples.filter((x) => x.phase === 'refreshing');
    check(s, `${key} operates Refresh: Refreshing… then Updated`, felt.length > 0 && updatedAt !== null && JSON.stringify(phases.filter((p) => p !== 'idle')) === JSON.stringify(['refreshing', 'updated']), { phases, updatedAfterMs: updatedAt });
    check(s, `${key}: Refresh keeps focus while felt`, felt.length > 0 && felt.every((x) => isRefresh(x.d)), felt.length ? [...new Set(felt.map((x) => stopKey(x.d)))] : 'never refreshing');
    check(s, `${key}: Refresh exposes its reason while felt (aria-disabled=true, description "Refreshing")`, felt.length > 0 && felt.every((x) => x.d.ariaDisabled === 'true' && x.d.description === 'Refreshing' && !x.d.disabled), felt.length ? { ariaDisabled: [...new Set(felt.map((x) => x.d.ariaDisabled))], description: [...new Set(felt.map((x) => x.d.description))], disabled: felt.some((x) => x.d.disabled) } : 'never refreshing');
    const settled = await active(page);
    check(s, `${key}: after Updated the focus is still on Refresh and it is available again`, isRefresh(settled) && settled.ariaDisabled !== 'true', { focus: stopKey(settled), ariaDisabled: settled.ariaDisabled, description: settled.description });
    const stopsUpdated = await page.evaluate(() => window.__p.tabStops().map((d) => `${d.role}:${d.name}`));
    info(s, `tab stops of the page while "Updated" shows (after ${key})`, stopsUpdated);
    // wait until Refresh is operable and the toast has not shifted focus: next round
    await sleep(100);
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
async function names(page, engine, s) {
  await fresh(page);
  const kube = readKube();
  const t = tally(kube);
  const pane = page.getByRole('tabpanel', { name: /^Pods(?:,|$)/ });
  const snapshot = await pane.ariaSnapshot();
  report.snapshot[s] = snapshot;
  const h1s = await pane.getByRole('heading', { level: 1 }).allTextContents();
  check(s, 'one h1 "Pods"', JSON.stringify(h1s) === '["Pods"]', h1s);
  check(s, 'button "Refresh Pods"', (await page.getByRole('button', { name: 'Refresh Pods', exact: true }).count()) === 1);
  check(s, 'State choices are absent while closed', !(await stateList(page).isVisible()));
  const options = await stateCounts(page);
  const expected = [['Any state', t.all], ['Running', t.running], ['Pending', t.pending], ['Failed', t.failed], ['Completed', t.completed]];
  check(s, 'open State lists named choices with kubectl counts', JSON.stringify(options.map(({ label, count }) => [label, Number(count)])) === JSON.stringify(expected), options);
  await page.keyboard.press('Escape');
  const toolbar = page.getByRole('group', { name: 'Search and filter Pods', exact: true });
  check(s, 'group "Search and filter Pods" with searchbox "Search Pods"', (await toolbar.count()) === 1 && (await toolbar.getByRole('searchbox', { name: 'Search Pods', exact: true }).count()) === 1);
  const region = page.getByRole('region', { name: 'Pods', exact: true });
  check(s, 'region "Pods" holding the table', (await region.count()) === 1 && (await region.locator('table').count()) === 1);
  const unnamed = await page.evaluate(() => {
    const root = window.__p.pane();
    const sel = 'button,input,select,textarea,a[href],[role=button],[role=tab],[role=checkbox],[role=switch],[role=progressbar],[role=group],[role=region],[role=searchbox],[role=status]:not(:empty),svg:not([aria-hidden=true])';
    return [...root.querySelectorAll(sel)].filter((el) => !window.__p.nameOf(el) && el.getAttribute('role') !== 'status').map((el) => `${el.tagName.toLowerCase()}${el.getAttribute('role') ? `[role=${el.getAttribute('role')}]` : ''}`);
  });
  check(s, 'every control has a name (buttons, inputs, groups, region, non-hidden svg)', unnamed.length === 0, unnamed);
  info(s, 'the table itself has no accessible name (the region "Pods" names it)', await region.locator('table').evaluate((t) => ({ name: window.__p.nameOf(t), ariaLabel: t.getAttribute('aria-label'), caption: Boolean(t.querySelector('caption')) })));
  const titles = await page.evaluate(() => ({
    page: [...window.__p.pane().querySelectorAll('[title]')].map((e) => e.tagName),
    shell: [...document.querySelectorAll('[title]')].filter((e) => !window.__p.pane().contains(e)).map((e) => e.tagName),
    svgTitle: document.querySelectorAll('svg title').length,
  }));
  check(s, 'no title attribute in the page', titles.page.length === 0 && titles.svgTitle === 0, titles);
  check(s, 'no title attribute in the shell either', titles.shell.length === 0, titles.shell);
  const fulls = await region.locator('[data-testid=pod-name]').evaluateAll((names) => names.map((n) => n.getAttribute('data-ov-full') ?? n.textContent));
  const split = (await Promise.all(fulls.map(async (name) => await region.getByRole('cell', { name, exact: true }).count() > 0 ? undefined : name))).filter(Boolean);
  check(s, 'each mounted Pod name has a cell with its full accessible name', fulls.length > 0 && split.length === 0, split.length ? split : { rows: fulls.length });
  if (engine === 'chromium') {
    const cdp = await page.context().newCDPSession(page);
    const { nodes } = await cdp.send('Accessibility.getFullAXTree');
    const cells = nodes.filter((n) => n.role?.value === 'cell' && !n.ignored).map((n) => n.name?.value).filter((v) => /-/.test(v ?? ''));
    info(s, "Chromium's own accessibility tree: first Pod name cells (CDP Accessibility.getFullAXTree)", cells.slice(0, 3));
    await cdp.detach();
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
async function runAxe(page) {
  const slotBefore = await slotText(page);
  const found = await page.evaluate(() => axe.run(document, { resultTypes: ['violations'] }).then((r) => r.violations.map((v) => ({
    id: v.id, impact: v.impact, help: v.help,
    nodes: v.nodes.map((n) => ({ target: n.target.join(' '), inPage: (() => { try { const el = document.querySelector(n.target[0]); return Boolean(el && window.__p.pane().contains(el)); } catch { return null; } })(), html: n.html.slice(0, 110) })),
  }))));
  return { found, slotBefore, slotAfter: await slotText(page) };
}

async function axeSection(page, engine, s) {
  if (!axe) { check(s, 'axe-core found (set AXE=<axe.min.js>)', false, 'not found'); return; }
  await fresh(page);
  await page.addScriptTag({ content: axe.source });
  const kube = readKube();
  const t = tally(kube);
  const total = kube.length;
  const states = [];
  const record = async (name, holds) => {
    const res = await runAxe(page);
    const [ok, measured] = await holds(res);
    check(s, `axe state "${name}" really held`, ok, measured);
    const bad = res.found.filter((v) => v.impact === 'serious' || v.impact === 'critical');
    const rest = res.found.filter((v) => v.impact !== 'serious' && v.impact !== 'critical');
    check(s, `axe "${name}": zero serious or critical violations`, bad.length === 0, bad.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.slice(0, 3).map((n) => `${n.inPage ? 'page' : 'shell'} ${n.target}`) })));
    for (const v of rest) info(s, `axe "${name}": ${v.impact} ${v.id}`, { help: v.help, nodes: v.nodes.length, first: v.nodes.slice(0, 3).map((n) => `${n.inPage ? 'page' : 'shell'} ${n.target} ${n.html}`) });
    states.push({ name, violations: res.found.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })) });
  };
  await record('ready', async () => [(await footerText(page)) === `${total} Pods`, await footerText(page)]);
  await stateTrigger(page).click();
  await stateList(page).getByRole('checkbox', { name: 'Running', exact: true }).waitFor();
  await record('State picker open', async () => [await stateList(page).isVisible(), 'State']);
  await page.keyboard.press('Escape');
  await toggleState(page, 'Running');
  await waitFooter(page, expectedFooter(total, t.running), 1500);
  await record('filter chosen', async () => [(await footerText(page)) === expectedFooter(total, t.running), await footerText(page)]);
  await clearFilters(page).click();
  await page.locator('input[type=search]').click();
  await page.keyboard.type('cart');
  await sleep(700);
  await record('search with a result', async () => [(await footerText(page)) === expectedFooter(total, nameMatches(kube, 'cart')), await footerText(page)]);
  await page.locator('input[type=search]').fill('');
  await page.locator('input[type=search]').click();
  await page.keyboard.type('zzqxnonsense');
  await sleep(700);
  await record('search with NO result', async () => [(await rowCount(page)) === 0, { rows: await rowCount(page), footer: await footerText(page), view: await page.evaluate(() => document.querySelector('[data-ov-state]')?.getAttribute('data-ov-state')) }]);
  await page.getByRole('searchbox', { name: 'Search Pods' }).press('Escape');
  await page.getByRole('button', { name: 'Refresh Pods', exact: true }).click();
  await record('during Refresh ("Refreshing…")', async (res) => [res.slotBefore.includes('Refreshing') && res.slotAfter.includes('Refreshing'), { slotBefore: res.slotBefore, slotAfter: res.slotAfter }]);
  await page.waitForFunction(() => window.__p.pane()?.querySelector('[data-ov-slot]')?.textContent?.includes('Updated'), null, { timeout: 5000 });
  await record('after Refresh ("Updated")', async (res) => [res.slotBefore.includes('Updated') && res.slotAfter.includes('Updated'), { slotBefore: res.slotBefore, slotAfter: res.slotAfter }]);
  report.axe[s] = states;
}

// ---------------------------------------------------------------------------------------------------------------------------
async function counts(page, engine, s) {
  await fresh(page);
  let kube = readKube();
  let got = { footer: await footerText(page), options: await stateCounts(page) };
  let t = tally(kube);
  const mismatch = () => got.footer !== `${kube.length} Pods` || JSON.stringify(got.options.map((c) => Number(c.count))) !== JSON.stringify([t.all, t.running, t.pending, t.failed, t.completed]);
  if (mismatch()) { // a Pod may have been created or deleted between the two reads: once more, page first then kubectl
    await sleep(1500);
    await fresh(page);
    got = { footer: await footerText(page), options: await stateCounts(page) };
    kube = readKube();
    t = tally(kube);
  }
  const statuses = {};
  for (const p of kube) statuses[p.status] = (statuses[p.status] ?? 0) + 1;
  info(s, 'kubectl STATUS words', statuses);
  check(s, '(a) footer reads "N Pods" with N = lines of kubectl get pods -A', got.footer === `${kube.length} Pods`, { footer: got.footer, kubectl: kube.length });
  check(s, '(b) open State counts match kubectl', !mismatch(), { page: got.options, kubectl: t });
  report.counts[s] = { footer: got.footer, options: got.options, kubectl: t };
  for (const [id, label] of [['running', 'Running'], ['pending', 'Pending'], ['failed', 'Failed'], ['completed', 'Completed']]) {
    await toggleState(page, label);
    const expected = expectedFooter(kube.length, t[id]);
    check(s, `choosing ${label} narrows the Pods`, await waitFooter(page, expected, 1500) !== null, { footer: await footerText(page), expected });
    await clearFilters(page).click();
  }
  // (c) DOM element counts
  const dom = await page.evaluate(() => {
    const page_ = window.__p.pane();
    const q = (sel) => page_.querySelector(sel);
    const d = (el) => (el ? el.querySelectorAll('*').length : null);
    const group = q('[role=group][aria-label^="Search and filter"]');
    const block = q('[data-ov-block=toolbar]');
    const row = q('tbody tr');
    const tags = (el) => { const m = {}; el.querySelectorAll('*').forEach((e) => { m[e.tagName.toLowerCase()] = (m[e.tagName.toLowerCase()] ?? 0) + 1; }); return m; };
    return {
      pageHeaderDescendants: d(q('header')),
      toolbarChromeElements: block && group ? 1 + d(block) - d(group) : null,
      toolbarBlockDescendants: d(block),
      searchFieldDescendants: d(group),
      footerDescendants: d(q('[data-ov-part=footer]')),
      closedOptions: document.querySelectorAll('[data-ov-part=filter-option]').length,
      tableRowDescendants: d(row), tableRowElementsWithSelf: row ? d(row) + 1 : null, tableRowTags: row ? tags(row) : null,
      rowsMounted: page_.querySelectorAll('tbody tr').length,
      pageElementsWithin: d(page_) + 1, documentElements: document.querySelectorAll('*').length,
      dataViewDescendants: d(q('[data-ov-state]')),
    };
  });
  await page.locator('input[type=search]').click();
  await page.keyboard.type('x');
  const withText = await page.evaluate(() => document.querySelector('[role=group][aria-label^="Search and filter"]').querySelectorAll('*').length);
  report.dom[s] = { ...dom, searchFieldWithText: withText };
  info(s, '(c) DOM element counts as rendered', report.dom[s]);
  check(s, '(c) filter controls belong to one row outside the page header', await filterRow(page).evaluate((row) => row.closest('header') === null && row.querySelectorAll('input[type=search]').length === 1));
  check(s, '(c) footer descendants = 2 (unit test)', dom.footerDescendants === 2, dom.footerDescendants);
  check(s, '(c) draft text mounts no option rows', dom.closedOptions === 0 && await page.locator('[data-ov-part=filter-option]').count() === 0);
  const oneLine = await filterRow(page).evaluate((row) => {
    const rail = row.getBoundingClientRect();
    const controls = [...row.querySelectorAll('input, button')].map((el) => el.getBoundingClientRect()).filter((box) => box.width > 0);
    return controls.every((box) => box.top >= rail.top - 1 && box.bottom <= rail.bottom + 1 && box.right <= rail.right + 1) && rail.height <= 29;
  });
  check(s, '(c) visible controls fit in one compact row', oneLine);
  // (d) every row is reachable through the virtualised region
  await fresh(page);
  const region = page.locator('[role=region][aria-label=Pods]');
  const box = await region.boundingBox();
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  const seen = new Map();
  const collect = async () => {
    const rows = await page.evaluate(() => [...document.querySelectorAll('tbody tr')].filter((tr) => tr.querySelector('[data-testid=pod-name]')).map((tr) => { const n = tr.querySelector('[data-testid=pod-name]'); return `${tr.querySelector('[data-testid=pod-namespace]')?.textContent}/${n.getAttribute('data-ov-full') ?? n.textContent}`; }));
    for (const r of rows) seen.set(r, true);
    return rows.length;
  };
  let mounted = await collect();
  const mountedMax = { v: mounted };
  let atEnd = false;
  for (let i = 0; i < 80 && !atEnd; i += 1) {
    await page.mouse.wheel(0, 120);
    await sleep(60);
    mounted = await collect();
    mountedMax.v = Math.max(mountedMax.v, mounted);
    atEnd = await region.evaluate((el) => el.scrollTop + el.clientHeight >= el.scrollHeight - 1);
  }
  await sleep(150);
  await collect();
  const want = new Set(kube.map((p) => p.key));
  const gotKeys = new Set(seen.keys());
  const missing = [...want].filter((k) => !gotKeys.has(k));
  const extra = [...gotKeys].filter((k) => !want.has(k));
  check(s, '(d) all rows reached by scrolling; set equals kubectl', missing.length === 0 && extra.length === 0 && gotKeys.size === kube.length, { collected: gotKeys.size, kubectl: kube.length, missing, extra, maxMountedAtOnce: mountedMax.v, reachedEnd: atEnd });
  const rowcount = await region.locator('table').getAttribute('aria-rowcount');
  check(s, '(d) table aria-rowcount = N + 1 (header)', Number(rowcount) === kube.length + 1, rowcount);
  // keyboard scroll on the focused region
  await region.evaluate((el) => { el.scrollTop = 0; });
  await page.mouse.click(box.x + box.width - 6, box.y + box.height - 6);
  await page.keyboard.press('End');
  await sleep(1200);
  const end = await region.evaluate((el) => ({ top: el.scrollTop, max: el.scrollHeight - el.clientHeight }));
  check(s, '(d) End on the focused region scrolls to the bottom (1.2 s allowed for smooth scroll)', end.top >= end.max - 1 && end.max > 0, end);
}

// ---------------------------------------------------------------------------------------------------------------------------
async function shift(page, engine, s) {
  await fresh(page);
  await page.waitForFunction(() => !window.__p.pane()?.querySelector('[data-ov-slot]')?.textContent?.trim());
  await page.evaluate(() => {
    const q = (sel) => window.__p.pane()?.querySelector(sel);
    const targets = {
      pageHeader: () => q('header'), filterRow: () => q('[role=group][aria-label="Search and filter Pods"]'), toolbar: () => q('[data-ov-block=toolbar]'),
      tableHeader: () => q('thead'), firstRow: () => q('tbody tr'), footer: () => q('[data-ov-part=footer]'),
      slot: () => q('[data-ov-slot]'), title: () => { const h = q('h1'); const r = document.createRange(); r.selectNodeContents(h); return r; }, titleBox: () => q('h1'), refresh: () => q('button[aria-label="Refresh Pods"]'),
    };
    const state = { stop: false, frames: [] };
    window.__shift = state;
    const tick = (t) => {
      const rects = {};
      for (const [k, f] of Object.entries(targets)) {
        const el = f();
        if (!el) { rects[k] = null; continue; }
        const r = el.getBoundingClientRect();
        rects[k] = [r.x, r.y, r.width, r.height].map((v) => Math.round(v * 1000) / 1000);
      }
      const slot = q('[data-ov-slot]')?.textContent ?? '';
      state.frames.push({ t, phase: slot.includes('Refreshing') ? 'refreshing' : slot.includes('Updated') ? 'updated' : 'idle', rects });
      if (!state.stop) requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
  await sleep(500);
  await page.getByRole('button', { name: 'Refresh Pods', exact: true }).click();
  await page.waitForFunction(() => window.__p.pane()?.querySelector('[data-ov-slot]')?.textContent?.includes('Updated'), null, { timeout: 8000 });
  await sleep(1000);
  const frames = await page.evaluate(() => { window.__shift.stop = true; return window.__shift.frames; });
  const required = ['pageHeader', 'filterRow', 'toolbar', 'tableHeader', 'firstRow', 'footer'];
  const extras = ['title', 'refresh', 'slot', 'titleBox'];
  const first = frames[0].rects;
  const move = (key) => frames.reduce((m, f) => (f.rects[key] && first[key] ? Math.max(m, ...f.rects[key].map((v, i) => Math.abs(v - first[key][i]))) : m), 0);
  const phases = {};
  for (const f of frames) {
    const p = (phases[f.phase] ??= { frames: 0, slot: f.rects.slot, slotConstant: true });
    p.frames += 1;
    if (JSON.stringify(f.rects.slot) !== JSON.stringify(p.slot)) p.slotConstant = false;
  }
  const table = Object.fromEntries([...required, ...extras].map((k) => [k, { rect0: first[k], maxMove: move(k) }]));
  report.shift[s] = { frames: frames.length, phases, movement: table };
  info(s, 'shift: frames per phase and the header slot rectangle [x,y,w,h]', phases);
  for (const k of required) check(s, `shift: ${k} exists and does not move around Refresh`, first[k] !== null && move(k) === 0, { maxMove: move(k), rect: first[k] });
  for (const k of extras) {
    // the slot box opens from 0 width by design and the title's box gives it room: both are reported, the title's TEXT and Refresh are asserted
    if (k === 'slot' || k === 'titleBox') info(s, `shift: ${k} box (reported, not asserted)`, { maxMove: move(k), rect: first[k] });
    else check(s, `shift: ${k} (extra) does not move around Refresh`, move(k) === 0, { maxMove: move(k), rect: first[k] });
  }
  check(s, 'shift: every phase was sampled (idle, Refreshing…, Updated)', ['idle', 'refreshing', 'updated'].every((p) => phases[p]?.frames > 0), Object.fromEntries(Object.entries(phases).map(([k, v]) => [k, v.frames])));
  check(s, 'shift: the slot rectangle is the same in every frame of idle (stays, empty)', phases.idle?.slotConstant === true, phases.idle?.slot);
}

// Keep the same popup open for every edit. Compare the screen with Kubernetes objects,
// not the UI's projected fields. Never log annotation values.
async function metadata(page, scope, items) {
  const row = filterRow(page);
  const panel = page.getByRole('dialog', { name: 'Filter fields' });
  const geometry = async () => {
    const controls = row.locator('[data-ov-part=add-filter], [data-ov-filter-field]');
    const edges = await controls.evaluateAll((elements) => elements.map((el) => {
      const { x, y, width, height } = el.getBoundingClientRect();
      return [el.getAttribute('data-ov-filter-field') ?? 'add', x, y, width, height];
    }));
    const { x, y } = await panel.boundingBox();
    return { edges, panel: [x, y] };
  };
  const expected = (predicate) => items.filter(predicate).map((p) => `${p.metadata.namespace}/${p.metadata.name}`).sort();
  const sameRows = async (name, matches) => {
    if (matches.length === 0) throw new Error(`No oracle rows for ${name}`);
    await waitFooter(page, expectedFooter(items.length, matches.length), 2500);
    const actual = (await readPage(page)).names;
    check(scope, name, JSON.stringify(actual) === JSON.stringify(matches), { expected: matches, actual });
  };
  await row.locator('[data-ov-filter-field=state]').click();
  const running = panel.getByRole('checkbox', { name: 'Running', exact: true });
  for (const [word, glyph] of [['Running', 'play'], ['Pending', 'clock'], ['Failed', 'status-error'], ['Completed', 'status-success']]) {
    const choice = panel.getByRole('checkbox', { name: word, exact: true });
    const actual = await choice.evaluate((input) => input.labels[0].querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph'));
    check(scope, `${word} has its table status glyph without changing the checkbox name`, actual === glyph, { expected: glyph, actual });
  }
  const controlInsets = await row.evaluate((bar) => {
    const inset = (el) => parseFloat(getComputedStyle(el).paddingInlineStart) + parseFloat(getComputedStyle(el).borderInlineStartWidth);
    const input = bar.querySelector('input[type=search]');
    const glyph = input.parentElement.querySelector('svg');
    return [inset(bar.querySelector('[data-ov-part=add-filter]')), inset(bar.querySelector('[data-ov-filter-field]')),
      glyph.getBoundingClientRect().left - input.getBoundingClientRect().left];
  });
  check(scope, 'Filter, pinned facets and the leading search glyph share an inset', Math.max(...controlInsets) - Math.min(...controlInsets) <= 1, controlInsets);
  const count = panel.locator('[data-ov-part=filter-option]').filter({ has: page.getByRole('checkbox', { name: 'Running', exact: true }) }).locator('[data-ov-part=option-count]');
  await count.waitFor();
  const countBox = await count.boundingBox();
  const pressCount = () => page.mouse.click(countBox.x + countBox.width / 2, countBox.y + countBox.height / 2);
  await pressCount();
  check(scope, 'clicking the visible count selects its option', await running.isChecked());
  await pressCount();
  check(scope, 'clicking the count again removes the same option', !await running.isChecked());
  await panel.getByRole('button', { name: 'Close filter fields' }).click();
  await row.locator('[data-ov-filter-field=labels]').click();
  const before = await geometry();
  const group = (name) => panel.getByRole('group', { name, exact: true });
  const [paneBox, soloBox] = await Promise.all([row.boundingBox(), group('Labels keys').boundingBox()]);
  check(scope, 'a single field uses the available editing width', soloBox.width >= Math.min(1000, paneBox.width * 0.8), { pane: paneBox.width, editor: soloBox.width });
  await group('Labels keys').getByRole('button', { name: 'app', exact: true }).click();
  const app = group('Labels: app');
  const anyOf = app.getByRole('button', { name: 'Any of', exact: true });
  await anyOf.click();
  const appNames = new Set(items.map((pod) => pod.metadata.labels?.app).filter((name) => name !== undefined));
  await app.getByRole('checkbox', { name: 'cart-api', exact: true }).waitFor();
  const visibleValues = await app.getByRole('checkbox').evaluateAll((inputs) => inputs.filter((input) => {
    const option = input.closest('[data-ov-part="filter-option"]');
    const rect = option.getBoundingClientRect();
    const list = option.parentElement.getBoundingClientRect();
    return rect.top >= list.top - 1 && rect.bottom <= list.bottom + 1
      && option.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2));
  }).length);
  check(scope, 'exact values stay readable without scrolling after a key is selected', visibleValues >= Math.min(8, appNames.size), { visible: visibleValues, available: appNames.size });
  await app.getByRole('checkbox', { name: 'cart-api', exact: true }).check();
  await app.getByRole('checkbox', { name: 'payment-gateway', exact: true }).check();
  const wantedApp = (p) => ['cart-api', 'payment-gateway'].includes(p.metadata.labels?.app);
  await sameRows('two exact values of the same label are ORed', expected(wantedApp));
  const component = 'app.kubernetes.io/component';
  await group('Labels keys').getByRole('button', { name: component, exact: true }).click();
  const componentEditor = group(`Labels: ${component}`);
  const hasComponent = (p) => Object.hasOwn(p.metadata.labels ?? {}, component);
  await panel.getByRole('button', { name: 'Annotations', exact: true }).click();
  const annotation = 'metrics.example.com/scrape';
  await group('Annotations keys').getByRole('button', { name: annotation, exact: true }).click();
  const annotationEditor = group(`Annotations: ${annotation}`);
  const [leftEditor, rightEditor] = await Promise.all([app.boundingBox(), annotationEditor.boundingBox()]);
  check(scope, 'two open metadata fields have room for long names', leftEditor.width >= 400 && rightEditor.width >= 400 && leftEditor.x + leftEditor.width <= rightEditor.x, { left: leftEditor.width, right: rightEditor.width });
  const hasAnnotation = (p) => Object.hasOwn(p.metadata.annotations ?? {}, annotation);
  await sameRows('annotation presence AND both label keys match kubectl', expected((p) => wantedApp(p) && hasComponent(p) && hasAnnotation(p)));
  await annotationEditor.getByRole('button', { name: 'Missing', exact: true }).click();
  await sameRows('changing only annotation presence to absence updates the intersection', expected((p) => wantedApp(p) && hasComponent(p) && !hasAnnotation(p)));
  check(scope, 'both fields and three key editors stay open', await app.isVisible() && await componentEditor.isVisible() && await annotationEditor.isVisible());
  for (const name of ['Labels', 'Annotations']) {
    const clear = panel.getByRole('button', { name: `Remove ${name} filter`, exact: true });
    const insets = await clear.evaluate((button) => {
      const action = button.getBoundingClientRect();
      const header = button.closest('[data-ov-expanded]').querySelector('[data-ov-filter-section]').parentElement.getBoundingClientRect();
      return [header.right - action.right, action.top - header.top, header.bottom - action.bottom];
    });
    check(scope, `${name} clear action has matching end, top and bottom insets`, Math.min(...insets) >= 1 && Math.max(...insets) - Math.min(...insets) <= 1, insets);
  }
  const canHit = (control) => control.evaluate((el) => {
    const rect = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
  });
  check(scope, 'both metadata operators can be hit without scrolling between fields', await canHit(anyOf) && await canHit(annotationEditor.getByRole('button', { name: 'Missing', exact: true })));
  check(scope, 'annotations expose neither a value search nor selectable values', await annotationEditor.getByRole('searchbox').count() === 0 && await annotationEditor.getByRole('checkbox').count() === 0 && await annotationEditor.getByRole('button', { name: 'Any of' }).count() === 0);
  const chips = app.getByRole('list', { name: 'Applied values for app', exact: true });
  const picker = app.getByRole('group', { name: 'Values for app', exact: true });
  for (const [editor, keyName, state, detail] of [
    [annotationEditor, annotation, 'presence-only rule'],
    [componentEditor, component, 'long label rule'],
    [app, 'app', 'rule with applied exact values', chips],
    [app, 'app', 'rule with open exact-value picker', picker],
  ]) {
    if (detail) await anyOf.click();
    const key = editor.getByText(keyName, { exact: true }).locator('xpath=ancestor-or-self::*[@data-ov-clip][1]');
    const names = ['Present', 'Missing', ...(editor === annotationEditor ? [] : ['Any of']), `Remove key ${keyName}`];
    const [keyBox, inner, ...controls] = await Promise.all([
      key.boundingBox(),
      editor.evaluate((el) => {
        const { left, right } = el.getBoundingClientRect();
        const css = getComputedStyle(el);
        return {
          left: left + parseFloat(css.borderLeftWidth) + parseFloat(css.paddingLeft),
          right: right - parseFloat(css.borderRightWidth) - parseFloat(css.paddingRight),
        };
      }),
      ...names.map((name) => editor.getByRole('button', { name, exact: true }).boundingBox()),
    ]);
    const header = keyBox !== null && controls.every((box, index) => {
      const previous = index === 0 ? keyBox : controls[index - 1];
      return box !== null && box.x >= previous.x + previous.width - 1 && box.x + box.width <= inner.right + 1
        && Math.abs(box.y + box.height / 2 - (keyBox.y + keyBox.height / 2)) <= Math.min(keyBox.height, box.height) / 2;
    });
    check(scope, `${state}: key and controls share one line`, header, {
      key: keyBox, controls: Object.fromEntries(names.map((name, index) => [name, controls[index]])), right: inner.right,
    });
    if (editor === componentEditor) {
      const text = await key.evaluate((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        const { height } = range.getBoundingClientRect();
        const { lineHeight, overflowX, textOverflow } = getComputedStyle(el);
        return { height, lineHeight: parseFloat(lineHeight), overflowX, textOverflow, width: el.clientWidth, scrollWidth: el.scrollWidth };
      });
      check(scope, 'the long label key in the two-field layout stays on one line and ellipsizes if too wide',
        text.height <= text.lineHeight + 1 && (text.scrollWidth <= text.width
          || (['clip', 'hidden'].includes(text.overflowX) && text.textOverflow === 'ellipsis')), text);
    }
    if (detail) {
      const box = await detail.boundingBox();
      const bottom = Math.max(...[keyBox, ...controls].filter(Boolean).map(({ y, height }) => y + height));
      check(scope, `${state}: details use the full width below the header`,
        box !== null && box.y >= bottom - 1 && Math.abs(box.x - inner.left) <= 1
          && Math.abs(box.x + box.width - inner.right) <= 1, { box, bottom, inner });
      if (detail === chips) {
        const accepted = await chips.getByRole('listitem').evaluateAll((items) => items.map((el) => {
          const { left, right, top, width, height } = el.getBoundingClientRect();
          return { value: el.textContent.trim(), left, right, top, width, height };
        }));
        check(scope, 'both accepted values appear as chips below the header',
          JSON.stringify(accepted.map(({ value }) => value).sort()) === JSON.stringify(['cart-api', 'payment-gateway'])
            && accepted.every((chip) => chip.top >= bottom - 1 && chip.left >= inner.left - 1
              && chip.right <= inner.right + 1 && chip.width > 0 && chip.height > 0), accepted);
      }
    }
  }
  const after = await geometry();
  check(scope, 'metadata edits leave the opening button, neighboring fields, and panel origin stationary', JSON.stringify(before) === JSON.stringify(after), { before, after });
  await panel.getByRole('button', { name: 'Unpin Node from toolbar' }).click();
  check(scope, 'unpinning an unused field leaves the editors open', await row.locator('[data-ov-filter-field=node]').count() === 0 && await annotationEditor.isVisible());
  await panel.getByRole('button', { name: 'Pin Node to toolbar' }).click();
  const pinned = await geometry();
  check(scope, 'pinning appends to the right without moving Filter', pinned.edges.at(-1)?.[0] === 'node' && JSON.stringify(pinned.edges[0]) === JSON.stringify(before.edges[0]));
  await panel.locator('[data-ov-filter-section=labels]').click();
  await panel.locator('[data-ov-filter-section=node]').click();
  const nodeQuery = panel.getByRole('searchbox', { name: 'Search Node', exact: true });
  const annotationMode = annotationEditor.getByRole('button', { name: 'Missing', exact: true });
  const nodeBox = await panel.locator('[data-ov-filter-section=node]').boundingBox();
  const annotationBox = await panel.locator('[data-ov-filter-section=annotations]').boundingBox();
  check(scope, 'nonadjacent catalog fields open side by side and remain reachable', Math.abs(nodeBox.x - annotationBox.x) > 100 && await canHit(nodeQuery) && await canHit(annotationMode));
  await nodeQuery.fill('unfinished-node');
  await nodeQuery.press('Escape');
  check(scope, 'Escape from a nonempty option draft dismisses the panel', !await panel.isVisible());
  await row.locator('[data-ov-filter-field=labels]').hover();
  const preview = page.locator('[data-ov-part=hover-card]:popover-open');
  await preview.getByText('payment-gateway', { exact: true }).waitFor();
  check(scope, 'the shared preview separates both label keys, both exact values and the presence condition',
    (await Promise.all(['app', component, 'cart-api', 'payment-gateway', 'Present'].map((word) => preview.getByText(word, { exact: true }).isVisible()))).every(Boolean));
  check(scope, 'the facet preview does not compete with a plain tooltip', await page.getByRole('tooltip').count() === 0);
  await page.keyboard.press('Escape');
}

// Compare cross-field results against Kubernetes, not the host's own projection. Watch for acquisition
// calls throughout the interaction: even a quick reopen with identical rows is a regression.
async function structured(page, _engine, scope) {
  await fresh(page);
  const config = process.env.KUBECONFIG_PATH ?? '/tmp/ov-1a6-env/kubeconfig';
  const { items } = JSON.parse(await kubectl(config, ['get', 'pods', '--all-namespaces', '-o', 'json']));
  const anchor = items.find((pod) => pod.metadata.namespace === 'checkout' && pod.metadata.name.startsWith('cart-api-') && pod.spec.nodeName);
  if (!anchor) throw new Error('Fixture is missing a scheduled checkout/cart-api Pod');
  const node = anchor.spec.nodeName;
  const running = new Set(readKube().filter((pod) => pod.status === 'Running').map((pod) => `${pod.namespace}/${pod.name}`));
  const expected = items.filter((pod) => pod.spec.nodeName === node && pod.metadata.name.includes('cart-api'))
    .map((pod) => `${pod.metadata.namespace}/${pod.metadata.name}`).filter((id) => running.has(id)).sort();
  if (expected.length === 0) throw new Error('Fixture has no matching Running cart-api Pod');
  const acquisitions = [];
  const acquisition = (request) => {
    if (request.method() !== 'POST' || !new URL(request.url()).pathname.endsWith('/wails/runtime')) return;
    const call = request.postDataJSON()?.args;
    const name = call?.methodName;
    if (typeof name !== 'string') return;
    // Sidebar count refreshes enumerate one row of other kinds independently of the open Pods list.
    const read = call.args?.[1]?.request;
    if (name.endsWith('.Enumerate') && read?.pageSize === 1 && read.target?.type !== 'k8s:/pods') return;
    return /\.(OpenSourceView|Enumerate|NativeQuery|RefreshSourceView|Get|CompletePredicate)$/.test(name) ? name : undefined;
  };
  const observe = (request) => {
    const name = acquisition(request);
    if (name) acquisitions.push(name);
  };
  page.on('request', observe);
  try {
    const row = filterRow(page);
    const field = row.getByRole('searchbox', { name: 'Search Pods' });
    await field.fill('cart-api');
    await field.press('Enter');
    await toggleState(page, 'Running');
    const mac = await page.evaluate(() => navigator.platform.includes('Mac'));
    await page.keyboard.press(`${mac ? 'Meta' : 'Control'}+KeyK`);
    const palette = page.getByRole('dialog', { name: 'Search' });
    await palette.getByRole('combobox').fill('Add filter');
    await palette.getByRole('option', { name: /Add filter/i }).click();
    const panel = page.getByRole('dialog', { name: 'Filter fields' });
    await panel.getByRole('button', { name: 'Node', exact: true }).click();
    const nodes = panel.getByRole('group', { name: 'Node values', exact: true });
    const observed = nodes.getByRole('checkbox', { name: node, exact: true });
    await observed.check();
    await page.keyboard.press('Escape');
    await page.waitForFunction((want) => [...document.querySelectorAll('tbody [data-testid=pod-name]')].length === want, expected.length);
    check(scope, 'literal AND State AND exact observed Node match kubectl', JSON.stringify((await readPage(page)).names) === JSON.stringify(expected), expected);
    // Parsing this as the already-selected State would keep the matching rows; literal search must not.
    await field.fill('state:Running');
    await field.press('Enter');
    await page.waitForSelector('[data-ov-state=no-match]');
    check(scope, 'ordinary search does not parse a State expression', (await readPage(page)).names.length === 0);
    await field.press('Escape');
    await row.locator('[data-ov-filter-field=node]').click();
    await nodes.getByRole('searchbox', { name: 'Search Node' }).fill('absent.local');
    await nodes.getByRole('button', { name: 'Use “absent.local”', exact: true }).click();
    await nodes.getByRole('searchbox', { name: 'Search Node' }).fill(node);
    await observed.uncheck();
    await panel.getByRole('button', { name: 'Close filter fields' }).click();
    await page.waitForSelector('[data-ov-state=no-match]');
    check(scope, 'unobserved exact Node stays active and matches no Pods', (await readPage(page)).names.length === 0);
    await clearFilters(page).click();
    await fresh(page);
    await metadata(page, scope, items);
    await clearFilters(page).click();
    await page.waitForFunction(() => /^\d[\d,]* Pods$/.test(window.__p.pane()?.querySelector('[data-ov-part=footer] [role=status]')?.textContent?.trim() ?? ''));
    check(scope, 'editing filters never opens, refreshes, or queries a collection', acquisitions.length === 0, acquisitions);
    const explicitRead = page.waitForRequest((request) => Boolean(acquisition(request)), { timeout: 10_000 });
    await page.getByRole('button', { name: 'Refresh Pods', exact: true }).click();
    check(scope, 'the request observer sees an explicit Refresh', Boolean(acquisition(await explicitRead)));
  } finally {
    page.off('request', observe);
  }
}

async function phase(page, _engine, scope) {
  const namespace = process.env.PHASE_NAMESPACE;
  if (!namespace) throw new Error('Set PHASE_NAMESPACE to the isolated namespace used by this probe.');
  const kubeconfig = process.env.KUBECONFIG_PATH ?? '/tmp/ov-1a6-env/kubeconfig';
  const oracle = await kubectl(kubeconfig, ['get', 'pods', '-n', namespace, '-o',
    'jsonpath={range .items[*]}{.metadata.name}{"\\t"}{.status.phase}{"\\n"}{end}']);
  const items = oracle.trimEnd().split('\n').filter(Boolean).map((line) => {
    const [name, phase] = line.split('\t');
    return { name, phase };
  }).sort((a, b) => a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
  if (!items.length) throw new Error(`No Pods in namespace ${namespace}.`);
  const phases = ['Pending', 'Running', 'Succeeded', 'Failed', 'Unknown'];
  const rowsFor = (choices) => items.filter((pod) => choices.includes(pod.phase));
  const initial = phases.find((value) => rowsFor([value]).length > 0);
  if (!initial) throw new Error('Fixture has no Pods in the declared phase domain.');
  const other = phases.find((value) => value !== initial);

  const calls = [];
  const readRequests = [];
  const observe = (request) => {
    if (request.method() !== 'POST' || !new URL(request.url()).pathname.endsWith('/wails/runtime')) return;
    const call = request.postDataJSON()?.args;
    if (typeof call?.methodName !== 'string') return;
    const method = call.methodName.split('.').at(-1);
    if (method === 'OpenSourceView' && call.args?.[1]?.retainOnly === true) {
      calls.push({ method });
    } else if (method === 'QueryOnce') {
      const spec = JSON.parse(call.args[1]);
      if (spec.facet?.id === 'phase') {
        readRequests.push(request);
        calls.push({ method, holder: spec.sourceViewId, selected: spec.facet.selected, size: spec.delivery.pageSize });
      }
    } else if (method === 'RefreshSourceView' || method === 'CloseSourceView') {
      calls.push({ method, holder: call.args?.[1] });
    }
  };
  page.on('request', observe);
  try {
    await fresh(page);
    const face = page.getByRole('button', { name: /^Namespaces:/ });
    const chosen = page.getByRole('button', { name: `Namespaces: ${namespace}`, exact: true });
    if (!await chosen.isVisible()) {
      await face.click();
      const scopeSearch = page.getByRole('combobox', { name: 'Namespaces' });
      const list = page.getByRole('listbox', { name: 'Namespaces' });
      const all = list.getByRole('option', { name: 'All namespaces', exact: true });
      if (await all.getAttribute('aria-selected') !== 'true') await all.click();
      if (!await scopeSearch.isVisible()) await face.click();
      await scopeSearch.fill(namespace);
      await list.getByRole('option').filter({ has: page.getByText(namespace, { exact: true }) }).click({ timeout: 5000 });
      if (await scopeSearch.isVisible()) await scopeSearch.press('Escape');
      await chosen.waitFor({ timeout: 5000 });
    }
    await fresh(page);

    const field = filterRow(page).locator('[data-ov-filter-field=phase]');
    const picker = page.getByRole('dialog', { name: 'Filter fields' });
    const values = picker.getByRole('group', { name: 'Phase values' });
    const choice = (value) => values.getByRole('checkbox', { name: value, exact: true });
    check(scope, 'no provider facet read while the picker is closed', calls.every(({ method }) => method !== 'OpenSourceView' && method !== 'QueryOnce'), calls.slice());
    const cold = performance.now();
    if (await field.isVisible()) {
      await field.click();
    } else {
      await filterRow(page).getByRole('button', { name: 'Add filter' }).click();
      await picker.getByRole('button', { name: 'Phase', exact: true }).click();
    }

    await values.getByText(/^Snapshot counts/).waitFor({ timeout: 15_000 });
    const countsMs = performance.now() - cold;
    for (const value of phases) {
      const got = await choice(value).locator('xpath=../..').locator('[data-ov-part=option-count]').textContent();
      check(scope, `${value} count matches raw status.phase in scope`, got === String(rowsFor([value]).length), got);
    }
    check(scope, 'preview keeps the ordinary live table', await page.locator('tbody [data-testid=pod-name]').count() > 0);

    const region = page.locator('[data-ov-snapshot]');
    const sample = async (label, choices, click) => {
      const matching = rowsFor(choices);
      const total = matching.length;
      const expected = matching.slice(0, 64);
      const count = expected.length === total ? `${total.toLocaleString('en-US')} ${total === 1 ? 'Pod' : 'Pods'}`
        : `${expected.length} of ${total.toLocaleString('en-US')} Pods`;
      const start = performance.now();
      await click();
      await region.waitFor({ timeout: 7000 });
      const at = await waitFooter(page, count, 2500);
      const elapsed = performance.now() - start;
      check(scope, `${label}: bounded snapshot count`, at !== null, { expected: count, actual: await footerText(page) });
      const actual = await region.locator('tbody tr[aria-rowindex]').evaluateAll(trs => trs.map(tr => ({
        index: Number(tr.getAttribute('aria-rowindex')) - 2, cells: [...tr.cells].map(td => td.textContent?.trim()),
      })));
      const mismatch = actual.find(({ index, cells }, i) => {
        const wanted = expected[index];
        return (i > 0 && actual[i - 1].index + 1 !== index) || wanted === undefined ||
          JSON.stringify(cells) !== JSON.stringify([wanted.name, namespace, wanted.phase]);
      });
      check(scope, `${label}: mounted rows are the canonical page in order`, actual.length > 0 && mismatch === undefined,
        { mounted: actual.length, expected: expected.length, mismatch });
      check(scope, `${label}: logical rows bounded at 64`, Number(await region.locator('table').getAttribute('aria-rowcount')) === expected.length + 1);
      return elapsed;
    };
    const firstMs = await sample('First choice', [initial], () => choice(initial).check());
    const toggleMs = await sample('Two choices', [initial, other], () => choice(other).check());
    const controls = {
      tableButtons: await region.getByRole('button').count(),
      tableCheckboxes: await region.getByRole('checkbox').count(),
      // The open picker still searches field names. That is not the live collection's search.
      liveSearches: await filterRow(page).getByRole('searchbox').evaluateAll(inputs =>
        inputs.filter(input => input.closest('[role="dialog"]') === null).length),
    };
    check(scope, 'snapshot has no live sort, selection or search controls',
      controls.tableButtons === 0 && controls.tableCheckboxes === 0 && controls.liveSearches === 0, controls);
    const provenance = await page.locator('[data-ov-part=snapshot-provenance]').innerText();
    check(scope, 'snapshot identifies scope, observation and nonlive mode', provenance.includes(namespace) &&
      provenance.includes('observed') && provenance.includes('Not live. Live filters and sort do not apply.'), provenance);
    const queries = calls.filter(({ method }) => method === 'QueryOnce');
    const holder = queries[0]?.holder;
    const selections = [[], [initial], [initial, other]];
    check(scope, 'picker and toggles reuse one held source and only bounded replies', typeof holder === 'string' &&
      calls.filter(({ method }) => method === 'OpenSourceView').length === 1 &&
      queries.length === 3 && queries.every((query, index) => query.holder === holder && query.size <= 64 &&
        JSON.stringify(query.selected.map(({ value }) => value)) === JSON.stringify(selections[index])), calls.slice());
    await picker.getByRole('button', { name: 'Close filter fields' }).click();
    const refresh = page.getByRole('button', { name: 'Refresh Pods', exact: true });
    const refreshed = await sample('Explicit refresh', [initial, other], () => refresh.click());
    await page.waitForFunction(() => window.__p.pane()?.querySelector('[data-ov-slot]')?.textContent?.includes('Updated'));
    check(scope, 'Refresh targets the held snapshot', calls.some((call) => call.method === 'RefreshSourceView' && call.holder === holder), calls.slice());
    const closed = page.waitForRequest((request) => {
      if (request.method() !== 'POST' || !new URL(request.url()).pathname.endsWith('/wails/runtime')) return false;
      const call = request.postDataJSON()?.args;
      return call?.methodName?.endsWith('.CloseSourceView') && call.args?.[1] === holder;
    }, { timeout: 5000 });
    await page.getByRole('button', { name: 'Return to live list' }).click();
    await closed;
    await page.locator('tbody [data-testid=pod-name]').first().waitFor();
    check(scope, 'return restores the live list and retires the holder', await region.count() === 0);
    info(scope, 'Phase interaction wall times (ms)', { countsMs, firstMs, toggleMs, refreshed });
    info(scope, 'Phase QueryOnce HTTP body bytes', await Promise.all(readRequests.map(async (request) => {
      const sizes = await request.sizes();
      return { request: sizes.requestBodySize, response: sizes.responseBodySize };
    })));
  } finally {
    page.off('request', observe);
  }
}

// ---------------------------------------------------------------------------------------------------------------------------
const runners = { keyboard, structured, names, axe: axeSection, counts, shift, phase };
const errors = [];
for (const engineName of engineNames) {
  const browser = await ENGINES[engineName].launch();
  for (const viewportName of viewportNames) {
    const page = await openPods(browser, PAGE_URL, process.env.KUBECONFIG_PATH ?? '/tmp/ov-1a6-env/kubeconfig', { viewport: VIEWPORTS[viewportName] });
    await page.evaluate(installHelpers);
    page.on('pageerror', (e) => errors.push(`[${engineName} ${viewportName}] pageerror: ${String(e).slice(0, 200)}`));
    const scope = `${engineName} ${viewportName}`;
    for (const [name, run] of Object.entries(runners)) {
      if (!sections.has(name)) continue;
      try {
        await run(page, engineName, scope);
      } catch (error) {
        check(scope, `section ${name} ran to the end`, false, String(error?.stack ?? error).split('\n').slice(0, 4).join(' | '));
      }
    }
    await page.close();
  }
  await browser.close();
}
for (const e of errors) info('page', 'uncaught page error', e);
const failed = results.filter((r) => r.ok === false);
console.log(`\n${results.filter((r) => r.ok === true).length} PASS, ${failed.length} FAIL`);
if (process.env.REPORT) writeFileSync(process.env.REPORT, JSON.stringify({ report, results }, null, 2));
process.exit(failed.length ? 1 : 0);
