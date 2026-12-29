import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import test from 'node:test';

const lint = (dir, config) => {
  const result = spawnSync('node_modules/.bin/oxlint', ['--format=json', '-c', config, dir], {
    encoding: 'utf8',
  });
  return JSON.parse(result.stdout).diagnostics.filter((d) => d.code?.includes('layout'));
};
const lines = (hits, rule) =>
  hits
    .filter((d) => d.code.includes(rule))
    .map((d) => d.labels[0].span.line)
    .sort((a, b) => a - b);

// Each line that must be reported is a control for its rule: removing the rule leaves it unreported. The others are what the rules must accept.
const CASES = `
  const a = <div tabIndex={0} />;
  const b = <section tabIndex={open ? 0 : undefined} />;
  const c = <div role="region" aria-label="x" tabIndex={0} />;
  const d = <div role="tabpanel" tabIndex={0} />;
  const e = <div role={hosted ? 'tabpanel' : undefined} tabIndex={0} />;
  const f = <div data-ov-scroll-region="" role="region" aria-label="x" tabIndex={0} />;
  const g = <div tabIndex={-1} />;
  const h = <div role="button" tabIndex={0} />;
  const i = <button tabIndex={0} />;
  const j = <div tabIndex={index} />;
  const k = <Part tabIndex={0} />;
  const l = <div role={role} tabIndex={0} />;
  const m = <li role="option" tabIndex={0} />;
  const n = <span data-ov-tip-target="" data-ov-tip="x" tabIndex={0} />;
  const o = <span data-ov-tip-target="" {...tip('x')} tabIndex={0} />;
  const p = <span data-ov-tip-target="" tabIndex={0} />;
  const q = <div role="group" aria-roledescription="graph" onKeyDown={keys} tabIndex={0} />;
  const r = <div role="group" aria-roledescription="graph" tabIndex={0} />;
`;

test('layout rules report Tab stops on non-controls and on regions outside the scroll-region contract', (t) => {
  const dir = mkdtempSync('ui-next/layout-lint-');
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, 'View.tsx'), CASES);
  const hits = lint(dir, '.oxlintrc.json');
  assert.deepEqual(lines(hits, 'focusable-host'), [2, 3, 17, 19]);
  assert.deepEqual(lines(hits, 'region-tab-stop'), [4, 5, 6]);
  assert.deepEqual([...new Set(hits.map((d) => d.severity))], ['error']);
});

test('each case is caught by the rule named for it and by no other', (t) => {
  const dir = mkdtempSync('ui-next/layout-lint-');
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, 'View.tsx'), CASES);
  for (const [off, kept, expected] of [
    ['focusable-host', 'region-tab-stop', [4, 5, 6]],
    ['region-tab-stop', 'focusable-host', [2, 3, 17, 19]],
  ]) {
    const config = {
      plugins: [],
      categories: { correctness: 'off' },
      jsPlugins: [join(process.cwd(), 'scripts/ui-audit/layout.mjs')],
      rules: { [`layout/${kept}`]: 'error', [`layout/${off}`]: 'off' },
    };
    const file = join(dir, 'config.json');
    writeFileSync(file, JSON.stringify(config));
    const hits = lint(join(dir, 'View.tsx'), file);
    assert.deepEqual(lines(hits, off), []);
    assert.deepEqual(lines(hits, kept), expected);
  }
});

// The first six are the copies the rule is for; the rest do more than add and remove, or call the helper.
const LISTENERS = `
  export function a(f) { set.add(f); return () => { set.delete(f); }; }
  export class B { #set; b(f) { this.#set.add(f); return () => void this.#set.delete(f); } }
  export function c(f) { if (closed) return none; set.add(f); return () => set.delete(f); }
  export const d = { subscribe(f) { const held = () => { f(); }; set.add(held); return () => { set.delete(held); }; } };
  export function j(f) { set.add(f); return function () { set.delete(f); }; }
  export function k(f) { set.add(f); return () => { set?.delete(f); }; }
  export function e(f) { return addListener(set, f); }
  export function f(g) { set.add(g); return () => { set.delete(g); if (set.size === 0) stop(); }; }
  export function h(g) { set.add(g); g(); return () => { set.delete(g); }; }
  export function i(g) { set.add(g); return () => { other.delete(g); }; }
`;

test('a subscription written by hand is reported, one that does more is not', (t) => {
  const dir = mkdtempSync('ui-next/layout-lint-');
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(join(dir, 'store.ts'), LISTENERS);
  const hits = lint(dir, '.oxlintrc.json');
  assert.deepEqual(lines(hits, 'hand-written-listener'), [2, 3, 4, 5, 6, 7]);
});
