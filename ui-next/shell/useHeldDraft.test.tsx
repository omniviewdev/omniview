import { cleanup, render } from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { draftHold, heldDrafts, reportDrafts, type UnsavedDraft } from './core/drafts';
import { useHeldDraft } from './useHeldDraft';

afterEach(cleanup);

const held = () => heldDrafts().map((draft) => draft.title);

function Form({ title }: { readonly title: string | undefined }) {
  useHeldDraft(title);
  return null;
}

it('keeps a draft held while its page or window is hidden, says its title anew, and lets it go only with the form', () => {
  const page = (mode: 'visible' | 'hidden', title: string | undefined) => (
    <Activity mode={mode}>
      <Form title={title} />
    </Activity>
  );
  const view = render(page('visible', 'Scale web'));
  expect(held()).toEqual(['Scale web']);
  view.rerender(page('hidden', 'Scale web'));
  expect(held()).toEqual(['Scale web']);
  view.rerender(page('hidden', 'Scale api'));
  expect(held()).toEqual(['Scale api']);
  view.rerender(<Activity mode="hidden">{null}</Activity>);
  expect(held()).toEqual([]);
});

it('tells the host of a window with no tabs what is typed in it, at the start and after each change, and no more once stopped', async () => {
  const send = vi.fn<(drafts: readonly UnsavedDraft[]) => Promise<void>>(async () => undefined);
  const report = reportDrafts(send);
  await report.told();
  const hold = draftHold();
  hold('Report a problem');
  await report.told();
  hold(undefined);
  await report.told();
  report.stop();
  hold('Report a problem');
  await report.told();
  hold(undefined);

  expect(send.mock.calls.map(([drafts]) => drafts.map((draft) => draft.title))).toEqual([
    [],
    ['Report a problem'],
    [],
  ]);
});
