import { describe, test } from 'vitest';
import {
  admitSubject,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { derivePageContext } from './derive';
import type { PageContextV1, PageInput } from './types';

// Deriving the record of a list page with 20 selected subjects, on a change and on none. The budget (plan 07, "In the window") is p95 at most 0.3 ms on a change; a call that changes nothing makes no record (a counting test, not a timed one).
// A bench file measures time and asserts nothing. Run by hand, `pnpm exec vitest bench --config vitest.bench.config.ts ui-next/shell/core/context`; it is on no CI job. Numbers are only taken from the 2-CPU container: from anywhere else, "Not recorded".

const route = { connection: 'c1' };
const resource = (id: number): SubjectV1 => {
  const subject = admitSubject({
    kind: 'resource',
    route,
    reference: {
      address: {
        provider: 'widgets',
        authority: 'acme',
        type: 'gadgets',
        scope: [{ dimension: 'zone', value: 'north' }],
        id: `gadget-${id}-${'a'.repeat(40)}`,
      },
      incarnation: `uid-${id}`,
    },
    label: `Gadget number ${id}`,
  });
  if (subject === undefined) {
    throw new Error('the fixture is not a subject');
  }

  return subject;
};

// What the host holds for the page: the subjects the per-tab store admitted, so the same objects come back on every call.
const selected = Array.from({ length: 20 }, (_, at) => resource(at));
const focus = resource(100);

const input = (visit: number): PageInput => ({
  visit,
  page: {
    plugin: 'acme-plugin',
    contribution: 'gadgets',
    kind: 'list',
    title: 'Gadgets',
    crumbs: ['Acme', 'Compute', 'Gadgets'],
  },
  connection: 'c1',
  subject: { kind: 'type', route, plugin: 'acme-plugin', provider: 'widgets', type: 'gadgets' },
  focus,
  selection: { count: 20, subjects: selected },
  scope: [{ dimension: 'zone', values: ['north'] }],
  unsaved: false,
});

describe('the record of a list page with 20 selected subjects', () => {
  test('a change of the page (a new visit)', async ({ bench }) => {
    let visit = 0;
    let before: PageContextV1 | undefined;
    await bench('a change of the page (a new visit)', () => {
      visit += 1;
      before = derivePageContext(input(visit), before);
    }).run();
  });

  test('a change of the focus', async ({ bench }) => {
    const focused = Array.from({ length: 64 }, (_, at) => resource(200 + at));
    let at = 0;
    let before: PageContextV1 | undefined;
    await bench('a change of the focus', () => {
      at += 1;
      before = derivePageContext({ ...input(1), focus: focused[at % focused.length] }, before);
    }).run();
  });

  test('no change', async ({ bench }) => {
    let before = derivePageContext(input(1), undefined);
    await bench('no change', () => {
      before = derivePageContext(input(1), before);
    }).run();
  });
});
