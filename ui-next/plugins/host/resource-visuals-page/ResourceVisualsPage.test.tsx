import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MenuHost } from '@omniviewdev/kit';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { heldDrafts } from '../../../shell/core/drafts';
import { ResourceVisualsPage } from './ResourceVisualsPage';
import type { VisualEngineClient, VisualPreviewDraft, VisualRule } from './rules';
import { CATALOG, documentText, hostWith } from './testing';

// The page over an engine and a host in memory: what a press writes, and what stays of a draft. A press acts on the rule the person saw, wherever it stands now, and on nothing when another window changed or deleted it.

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
    configurable: true,
    get: function get(this: HTMLElement) {
      return this.getAttribute('role') === 'region' ? 900 : 0;
    },
  });
  HTMLCanvasElement.prototype.getContext = () => null;
});
afterEach(cleanup);

const own = (id: string, label: string, icon = 'box'): VisualRule => ({
  id,
  label,
  target: { provider: 'acme', type: 'acme:widgets' },
  style: { icon },
});

async function open(initial = documentText(1)) {
  const host = hostWith(initial);
  const preview = vi.fn(async (_draft: VisualPreviewDraft) => ({
    matches: 0,
    items: [],
    issues: [],
  }));
  const engine: VisualEngineClient = { catalog: async () => CATALOG, preview, putAsset: vi.fn() };
  render(
    <MenuHost>
      <ResourceVisualsPage engine={engine} settings={() => host.client} />
    </MenuHost>,
  );
  await screen.findByRole('treegrid');
  return { ...host, preview };
}

const row = (name: string) =>
  screen.getByRole('row', { name: new RegExp(`^${name}(?:$| |Not saved)`, 'u') });
const choose = (name: string) => {
  fireEvent.click(row(name));
};
const press = (name: string) => {
  fireEvent.click(screen.getByRole('button', { name }));
};
const shown = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((each) => each.querySelector('td')?.textContent);
const titles = () => heldDrafts().map((draft) => draft.title);
const ids = (text: string | undefined) =>
  (JSON.parse(text ?? '{}') as { rules: ReadonlyArray<{ id: string }> }).rules.map(({ id }) => id);

describe('the Resource Visuals page', () => {
  it('lists the packs by family, and narrows by search, use and overrides', async () => {
    await open();
    expect(shown()).toEqual(['Models3', 'rover', 'rover-sport', 'comet', 'Types1', 'Widget']);
    expect(screen.getByRole('tab', { name: 'All, 4' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /^In use/ }));
    expect(shown()).toEqual(['Models1', 'rover', 'Types1', 'Widget']);
    fireEvent.click(screen.getByRole('button', { name: /^In use/ }));
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'comet' } });
    await waitFor(() => {
      expect(shown()).toEqual(['Models1', 'comet']);
    });
    expect(screen.getByRole('tab', { name: 'All, 1' })).toBeTruthy();
    expect(row('comet').querySelector('mark')?.textContent).toBe('comet');
  });

  it('writes an override of every part with one press, and takes it back with one', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    press('Save');
    await screen.findByRole('button', { name: 'Edit' });
    expect(host.commits).toHaveLength(1);
    expect(ids(host.commits[0])).toHaveLength(3);
    press('Reset');
    await screen.findByRole('button', { name: 'Override' });
    expect(ids(host.commits[1])).toEqual([]);
  });

  it('keeps the draft of each entry while another is shown, and holds them as unsaved', async () => {
    await open();
    choose('rover');
    press('Override');
    fireEvent.change(screen.getByRole('textbox', { name: 'Spoken as' }), {
      target: { value: 'Mine' },
    });
    expect(titles()).toEqual(['rover']);
    choose('comet');
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('comet');
    expect(within(row('rover')).getByLabelText('Not saved')).toBeTruthy();
    press('Override');
    expect(titles()).toEqual(['2 visuals']);
    press('Cancel');
    choose('rover');
    expect(screen.getByRole('textbox', { name: 'Spoken as' })).toHaveValue('Mine');
    press('Cancel');
    expect(titles()).toEqual([]);
  });

  it('makes a rule of the person’s own, and asks for what it lacks first', async () => {
    const host = await open();
    press('New rule');
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('aria-disabled', 'true');
    fireEvent.change(screen.getByRole('textbox', { name: 'Rule name' }), {
      target: { value: 'Mine' },
    });
    expect(titles()).toEqual(['Mine']);
    fireEvent.change(screen.getByRole('combobox', { name: 'Applies to' }), {
      target: { value: 'type\nacme\nacme:widgets' },
    });
    fireEvent.click(screen.getByRole('radio', { name: 'rocket' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Door' }));
    press('Save');
    await waitFor(() => {
      expect(host.commits).toHaveLength(1);
    });
    const { rules } = JSON.parse(host.commits[0] ?? '') as { rules: readonly VisualRule[] };
    expect(rules.map(({ label, part, style, order }) => [label, part, style, order])).toEqual([
      ['Mine', undefined, { icon: 'rocket' }, 0],
      ['Mine', 'door', { icon: 'rocket' }, 1],
    ]);
    expect(rules[1]?.id).toBe(`${rules[0]?.id ?? ''}/door`);
  });

  const remove = async () => {
    fireEvent.click(screen.getByRole('button', { name: /^Actions for (Alpha|Bravo)/u }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete', hidden: true }));
  };

  it('deletes the rule the person chose, by its id, when another window put a rule before it since the list was drawn', async () => {
    const host = await open(documentText(1, own('user/a', 'Alpha'), own('user/b', 'Bravo')));
    choose('Bravo');
    host.elsewhere(
      documentText(2, own('user/c', 'Charlie'), own('user/a', 'Alpha'), own('user/b', 'Bravo')),
    );
    await remove();
    await waitFor(() => {
      expect(host.commits).toHaveLength(1);
    });
    expect(ids(host.commits[0])).toEqual(['user/c', 'user/a']);
  });

  it('writes nothing for a rule another window changed since the list was drawn, and says so', async () => {
    const host = await open(documentText(1, own('user/a', 'Alpha')));
    choose('Alpha');
    host.elsewhere(documentText(2, own('user/a', 'Alpha', 'rocket')));
    await remove();
    expect(
      await screen.findByText('This rule was changed in another window. Review it and try again.'),
    ).toBeTruthy();
    expect(host.commits).toEqual([]);
  });

  it('turns a pack off', async () => {
    const host = await open();
    fireEvent.click(screen.getByRole('switch', { name: 'Use Charts' }));
    await waitFor(() => {
      expect(JSON.parse(host.commits[0] ?? '{}')).toMatchObject({
        packs: { disabled: ['acme/charts'] },
      });
    });
  });

  it('asks the engine for the matches of what is chosen once it rests', async () => {
    const { preview } = await open();
    preview.mockClear();
    choose('rover-sport');
    choose('comet');
    await waitFor(() => {
      expect(preview).toHaveBeenCalled();
    });
    expect(preview.mock.calls.map(([draft]) => draft.rules?.[0]?.id)).toEqual([
      'user/acme/charts/model/comet',
    ]);
  });

  it('leaves the cells of a line that a search keeps as they are', async () => {
    await open();
    const kept = row('rover');
    const changes: MutationRecord[] = [];
    const watch = new MutationObserver((records) => changes.push(...records));
    watch.observe(kept, { subtree: true, childList: true, characterData: true, attributes: true });
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'ro' } });
    await waitFor(() => {
      expect(row('rover').querySelector('mark')?.textContent).toBe('ro');
    });
    expect(row('rover')).toBe(kept);
    await Promise.resolve();
    // The row number may move; besides it only the marked words change.
    const cells = changes.filter(
      ({ target }) =>
        target !== kept && !(target as Element).closest('[data-ov-clip], [data-ov-tip]'),
    );
    expect(cells).toEqual([]);
    watch.disconnect();
  });
});
