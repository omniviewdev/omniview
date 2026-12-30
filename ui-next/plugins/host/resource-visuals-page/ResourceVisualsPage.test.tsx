import { PATIENCE_MS } from '../../../shell/within';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MenuHost } from '@omniviewdev/kit';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installDialog } from '../../../graph/testing';
import { heldDrafts } from '../../../shell/core/drafts';
import type { HostConnection } from '../../../shell/connections/types';
import { ResourceVisualsPage } from './ResourceVisualsPage';
import { type VisualEngineClient, type VisualPreviewDraft, type VisualRule } from './rules';
import { CATALOG, documentText, hostWith } from './testing';

// The page over an engine and a host in memory: what a press writes, and what stays of a draft. A press acts on the rule the person saw, wherever it stands now, and on nothing when another window changed or deleted it.

beforeAll(() => {
  installDialog();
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

const OTHER = 'This rule was changed in another window.';

async function open(initial = documentText(1), catalog = CATALOG, overrides?: string) {
  const host = hostWith(initial, overrides);
  const preview = vi.fn(async (_draft: VisualPreviewDraft) => ({
    matches: 0,
    items: [],
    issues: [],
    read: true,
  }));
  const engine: VisualEngineClient = {
    catalog: async () => catalog,
    preview,
    putAsset: vi.fn(),
    putPicture: vi.fn(),
  };
  render(
    <MenuHost>
      <ResourceVisualsPage engine={engine} settings={() => host.client} />
    </MenuHost>,
  );
  await screen.findByRole('treegrid');
  return { ...host, preview, engine };
}

const row = (name: string) =>
  screen.getByRole('row', { name: new RegExp(`^${name}(?:$| |Not saved)`, 'u') });
const choose = (name: string) => {
  fireEvent.doubleClick(row(name));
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

  const save = async () => {
    press('Save');
    await screen.findByRole('button', { name: 'Edit' });
  };
  const item = async (name: string) => {
    fireEvent.click(screen.getByRole('button', { name: /^Actions for/u }));
    fireEvent.click(await screen.findByRole('menuitem', { name, hidden: true }));
  };

  it('writes an override of every part with one press, and takes it back with one from its menu', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    await save();
    expect(host.commits).toHaveLength(1);
    expect(ids(host.commits[0])).toHaveLength(3);
    // Nothing that deletes stands among the buttons that Cancel stood with.
    expect(screen.queryByRole('button', { name: /Reset/u, hidden: false })?.textContent ?? '').toBe(
      '',
    );
    await item('Reset…');
    await screen.findByRole('button', { name: 'Override' });
    expect(ids(host.commits[1])).toEqual([]);
  });

  it('asks before a reset that loses more than one change', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Spoken as' }), {
      target: { value: 'Mine' },
    });
    await save();
    await item('Reset…');
    const dialog = await screen.findByRole('dialog', { hidden: true });
    expect(dialog.textContent).toContain('Color, Spoken as');
    expect(host.commits).toHaveLength(1);
    fireEvent.click(within(dialog).getByRole('button', { name: 'Reset', hidden: true }));
    await screen.findByRole('button', { name: 'Override' });
    expect(ids(host.commits[1])).toEqual([]);
  });

  it('takes the second press of a double click for no press of what came in its place', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    await save();
    fireEvent.click(screen.getByRole('button', { name: 'Edit' }), { detail: 2 });
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
    press('Edit');
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    press('Cancel');
    expect(cancel.isConnected).toBe(false);
    expect(host.commits).toHaveLength(1);
  });

  it('puts the focus where the next step is', async () => {
    await open();
    choose('rover');
    press('Override');
    expect(document.activeElement).toHaveAttribute('role', 'radio');
    press('Cancel');
    expect(screen.getByRole('button', { name: 'Override' })).toHaveFocus();
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    screen.getByRole('button', { name: 'Save' }).focus();
    await save();
    expect(screen.getByRole('button', { name: 'Edit' })).toHaveFocus();
    press('New rule');
    expect(screen.getByRole('textbox', { name: 'Rule name' })).toHaveFocus();
    press('Cancel');
    expect(document.activeElement).toHaveAttribute('aria-current', 'true');
  });

  it('keeps the draft of each entry while another is shown, and holds what was typed as unsaved', async () => {
    await open();
    choose('rover');
    press('Override');
    expect(titles()).toEqual([]);
    fireEvent.change(screen.getByRole('textbox', { name: 'Spoken as' }), {
      target: { value: 'Mine' },
    });
    expect(heldDrafts()).toMatchObject([{ title: 'rover', plugin: 'host' }]);
    choose('comet');
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('comet');
    expect(within(row('rover')).getByLabelText('Not saved')).toBeTruthy();
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    expect(titles()).toEqual(['2 visuals']);
    press('Cancel');
    choose('rover');
    expect(screen.getByRole('textbox', { name: 'Spoken as' })).toHaveValue('Mine');
    press('Cancel');
    expect(titles()).toEqual([]);
  });

  it('locks the form while it is written, and shows what is written then', async () => {
    const host = await open(documentText(1, own('user/a', 'Alpha')));
    choose('Alpha');
    press('Edit');
    const name = screen.getByRole('textbox', { name: 'Rule name' });
    fireEvent.change(name, { target: { value: 'Beta' } });
    let done: (value?: unknown) => void = () => undefined;
    host.holding.wait = new Promise((resolve) => {
      done = resolve;
    });
    press('Save');
    expect(name.closest('[inert]')).not.toBeNull();
    fireEvent.change(name, { target: { value: 'typed while it saved' } });
    expect(name).toHaveValue('Beta');
    done();
    await screen.findByRole('button', { name: 'Edit' });
    expect(host.commits[0]).toContain('Beta');
  });

  it('keeps the draft of a rule that another window changed or deleted, says so, and writes it when the person says', async () => {
    const host = await open(documentText(1, own('user/a', 'Alpha')));
    choose('Alpha');
    press('Edit');
    fireEvent.change(screen.getByRole('textbox', { name: 'Rule name' }), {
      target: { value: 'Mine' },
    });
    host.elsewhere(documentText(2, own('user/a', 'Theirs')));
    expect(await screen.findByRole('alert')).toHaveTextContent(OTHER);
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('aria-disabled', 'true');
    press('Keep mine');
    expect(screen.queryByRole('alert')).toBeNull();

    host.elsewhere(documentText(3));
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent(
        'This rule was deleted in another window.',
      );
    });
    expect(screen.getByRole('textbox', { name: 'Rule name' })).toHaveValue('Mine');
    expect(titles()).toEqual(['Mine']);
    press('Keep mine');
    await save();
    expect(ids(host.commits.at(-1))).toEqual(['user/a']);
    expect(host.commits.at(-1)).toContain('"label":"Mine"');
  });

  it('refuses to save over what another window wrote and this one was not told of, and then says what became of it', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    const [lead] = CATALOG.packs[0].rules;
    host.elsewhere(
      documentText(2, {
        id: `user/${lead.id}`,
        target: lead.target,
        when: lead.when,
        style: { icon: 'rocket' },
      }),
      true,
    );
    press('Save');
    expect(await screen.findByRole('alert')).toHaveTextContent(OTHER);
    expect(host.commits).toEqual([]);
  });

  it('lets this window turn a rule off and move it under an open draft of it', async () => {
    const host = await open(documentText(1, own('user/a', 'Alpha'), own('user/b', 'Bravo')));
    choose('Bravo');
    press('Edit');
    fireEvent.change(screen.getByRole('textbox', { name: 'Rule name' }), {
      target: { value: 'Beta' },
    });
    await item('Turn off');
    await waitFor(() => {
      expect(host.commits).toHaveLength(1);
    });
    await item('Move up');
    await waitFor(() => {
      expect(host.commits).toHaveLength(2);
    });
    expect(screen.queryByRole('alert')).toBeNull();
    await save();
    const { rules } = JSON.parse(host.commits[2] ?? '') as { rules: readonly VisualRule[] };
    expect(rules.map(({ label, enabled, order }) => [label, enabled, order])).toEqual([
      ['Beta', false, 0],
      ['Alpha', undefined, 1],
    ]);
  });

  it('counts nothing where nothing was read, and offers no switch for a pack that could not be read', async () => {
    const [pack] = CATALOG.packs as readonly [(typeof CATALOG.packs)[number]];
    const broken = {
      ...pack,
      id: 'acme:visuals/broken.json',
      enabled: false,
      rules: [],
      types: [],
      issues: [{ index: -1, message: 'No.' }],
    };
    await open(undefined, {
      ...CATALOG,
      packs: [{ ...pack, types: pack.types.map((type) => ({ ...type, matches: null })) }, broken],
    });
    expect(row('Widget').textContent).toContain('\u2014');
    expect(screen.getByRole('tab', { name: /Broken/u })).toBeTruthy();
    expect(screen.getAllByRole('switch')).toHaveLength(1);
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
      ['Mine', 'door', { icon: 'rocket' }, 0],
    ]);
    expect(rules[1]?.id).toBe(`${rules[0]?.id ?? ''}/door`);
  });

  const remove = async () => item('Delete');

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
    host.elsewhere(documentText(2, own('user/a', 'Alpha', 'rocket')), true);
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

  it('calls the connections of the matches what the window calls them', async () => {
    const row = (key: string, label?: string) =>
      ({ plugin: 'acme', key, name: 'East', label }) as unknown as HostConnection;
    let listed = {
      loaded: true,
      read: new Set<string>(),
      failed: false,
      connections: [row('a', 'East (1f)'), row('b', 'East (2e)')],
    };
    const told = new Set<() => void>();
    const engine: VisualEngineClient = {
      catalog: async () => CATALOG,
      preview: async () => ({
        matches: 2,
        items: ['a', 'b'].map((connection) => ({
          key: `res:${connection}`,
          name: connection,
          plugin: 'acme',
          connection,
          now: null,
          next: null,
        })),
        issues: [],
        read: true,
      }),
      putAsset: vi.fn(),
      putPicture: vi.fn(),
    };
    render(
      <MenuHost>
        <ResourceVisualsPage
          engine={engine}
          settings={() => hostWith(documentText(1)).client}
          connections={{
            subscribe: (listener) => {
              told.add(listener);
              return () => told.delete(listener);
            },
            getSnapshot: () => listed,
          }}
        />
      </MenuHost>,
    );
    expect(await screen.findByText('East (1f)')).toBeTruthy();
    expect(screen.getByText('East (2e)')).toBeTruthy();
    // Another name is told while the page is open.
    act(() => {
      listed = { ...listed, connections: [row('a', 'West'), row('b')] };
      told.forEach((listener) => {
        listener();
      });
    });
    expect(screen.getByText('West')).toBeTruthy();
    expect(screen.queryByText('East (2e)')).toBeNull();
  });

  it('asks the engine for the matches of what is chosen once it rests', async () => {
    const { preview } = await open();
    preview.mockClear();
    choose('rover-sport');
    choose('comet');
    await waitFor(() => {
      expect(preview).toHaveBeenCalled();
    });
    expect(preview.mock.calls.map(([draft]) => draft.packs?.[0]?.rule)).toEqual([
      'acme/charts/model/comet',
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

  it('takes a save whose answer was lost for a save, and one that was not taken for none', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    host.holding.lose = true;
    await save();
    expect(host.commits).toHaveLength(1);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(titles()).toEqual([]);
  });

  it('says that nothing is known of a save when its call broke', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    host.holding.wait = Promise.reject(new TypeError('Failed to fetch'));
    press('Save');
    expect(await screen.findByRole('alert')).toHaveTextContent('not known whether this was saved');
    expect(titles()).toEqual(['rover']);
  });

  it('unlocks a form that the host does not answer, says that nothing is known, and takes the answer when it comes', async () => {
    const host = await open(documentText(1, own('user/a', 'Alpha')));
    choose('Alpha');
    press('Edit');
    const name = screen.getByRole('textbox', { name: 'Rule name' });
    fireEvent.change(name, { target: { value: 'Beta' } });
    let answer: (value?: unknown) => void = () => undefined;
    host.holding.wait = new Promise((resolve) => {
      answer = resolve;
    });
    vi.useFakeTimers();
    try {
      press('Save');
      await act(async () => vi.advanceTimersByTimeAsync(PATIENCE_MS));
    } finally {
      vi.useRealTimers();
    }

    expect(screen.getByRole('alert')).toHaveTextContent('not known whether this was saved');
    expect(name.closest('[inert]')).toBeNull();
    fireEvent.change(name, { target: { value: 'Gamma' } });
    answer();
    // What was typed since stands on what was saved.
    await waitFor(() => {
      expect(screen.queryByRole('alert')).toBeNull();
    });
    expect(name).toHaveValue('Gamma');
    host.holding.wait = undefined;
    await save();
    expect(host.commits.map((text) => /"label":"(\w+)"/u.exec(text)?.[1])).toEqual([
      'Beta',
      'Gamma',
    ]);
  });

  it('takes an image although the window wrote something else while it was on its way', async () => {
    let arrive: (asset: { id: string; src: string }) => void = () => undefined;
    const { engine, commits } = await open();
    vi.mocked(engine.putAsset).mockReturnValue(
      new Promise((resolve) => {
        arrive = resolve;
      }),
    );
    choose('rover');
    press('Override');
    fireEvent.change(screen.getByLabelText('Image'), {
      target: { files: [new File(['x'], 'own.png')] },
    });
    await waitFor(() => {
      expect(engine.putAsset).toHaveBeenCalled();
    });
    fireEvent.click(screen.getByRole('switch', { name: 'Use Charts' }));
    await waitFor(() => {
      expect(commits).toHaveLength(1);
    });
    arrive({ id: 'e'.repeat(64), src: '' });
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute('aria-disabled');
    });
    await save();
    expect(commits[1]).toContain('e'.repeat(64));
  });

  it('stores the image of a type as a picture', async () => {
    const { engine } = await open();
    vi.mocked(engine.putPicture).mockResolvedValue({ id: 'e'.repeat(64), src: '' });
    choose('Widget');
    press('Override');
    fireEvent.change(screen.getByLabelText('Image'), {
      target: { files: [new File(['x'], 'own.png')] },
    });
    await waitFor(() => {
      expect(engine.putPicture).toHaveBeenCalled();
    });
    expect(engine.putAsset).not.toHaveBeenCalled();
  });

  it('brings the draft of some parts to the entry that has them again, and asks before it is for all', async () => {
    const [lead] = CATALOG.packs[0].rules;
    const host = await open(
      documentText(1, {
        id: 'user/1',
        target: lead.target,
        when: lead.when,
        style: { tone: 'red' },
      }),
    );
    fireEvent.doubleClick(screen.getByRole('row', { name: /^rover, Wheel, Door/u }));
    press('Override');
    fireEvent.change(screen.getByRole('textbox', { name: 'Spoken as' }), {
      target: { value: 'Typed' },
    });
    choose('rover');
    await item('Reset…');
    fireEvent.click(
      within(await screen.findByRole('dialog', { hidden: true })).getByRole('button', {
        name: 'Reset',
        hidden: true,
      }),
    );
    await waitFor(() => {
      expect(host.commits).toHaveLength(1);
    });
    await waitFor(() => {
      expect(screen.getByRole('alert')).toHaveTextContent('one with its other parts again');
    });
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('rover');
    expect(screen.getByRole('textbox', { name: 'Spoken as' })).toHaveValue('Typed');
    press('Keep mine');
    expect(screen.getByRole('checkbox', { name: 'Resource' })).toBeChecked();
    await save();
    expect(ids(host.commits[1])).toHaveLength(3);
  });

  it('names the unsaved changes that a reset of everything discards', async () => {
    await open();
    choose('rover');
    press('Override');
    fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
    fireEvent.click(screen.getByRole('button', { name: /^More/u }));
    fireEvent.click(await screen.findByRole('menuitem', { name: /^Reset visual/u, hidden: true }));
    const dialog = await screen.findByRole('dialog', { hidden: true });
    expect(within(dialog).getAllByRole('listitem', { hidden: true }).at(-1)?.textContent).toBe(
      'Also discards your unsaved changes in 1 rule',
    );
  });

  it('writes a reset where it shows no rules: the saved ones may be some that the host cannot read', async () => {
    const host = await open(documentText(0));
    const commit = vi.spyOn(host.client, 'commit');
    fireEvent.click(screen.getByRole('button', { name: /^More/u }));
    fireEvent.click(await screen.findByRole('menuitem', { name: /^Reset visual/u, hidden: true }));
    const dialog = await screen.findByRole('dialog', { hidden: true });
    fireEvent.click(within(dialog).getByRole('button', { name: 'Reset', hidden: true }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    });
    expect(commit.mock.calls.map(([, values]) => values)).toEqual([
      {
        'resourceVisuals.configuration': documentText(1),
        'resourceVisuals.overrides': '{"version":1}',
      },
    ]);
  });

  /** Presses, and waits until the page gives up on the answer. Answers what lets the host take it. */
  const unanswered = async (host: Awaited<ReturnType<typeof open>>, start: () => void) => {
    let answer: (value?: unknown) => void = () => undefined;
    host.holding.wait = new Promise((resolve) => {
      answer = resolve;
    });
    vi.useFakeTimers();
    try {
      start();
      await act(async () => vi.advanceTimersByTimeAsync(PATIENCE_MS));
    } finally {
      vi.useRealTimers();
    }

    return answer;
  };
  const speak = (value: string) => {
    fireEvent.change(screen.getByRole('textbox', { name: 'Spoken as' }), { target: { value } });
  };

  it('knows its own late save under a draft that was begun since', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    speak('First');
    const answer = await unanswered(host, () => {
      press('Save');
    });
    press('Cancel');
    press('Override');
    speak('Second');
    answer();
    await waitFor(() => {
      expect(within(row('rover')).getByLabelText('Not saved')).toBeTruthy();
      expect(host.commits).toHaveLength(1);
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 20)));
    expect(screen.queryByText(OTHER)).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Spoken as' })).toHaveValue('Second');
    await save();
    expect(host.commits[1]).toContain('Second');
  });

  it('shows what a late save made in a form that nothing was typed in', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    speak('First');
    const answer = await unanswered(host, () => {
      press('Save');
    });
    press('Cancel');
    press('Override');
    answer();
    await waitFor(() => {
      expect(screen.getByRole('textbox', { name: 'Spoken as' })).toHaveValue('First');
    });
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says that an earlier save came first when the next one is refused for it', async () => {
    const host = await open();
    choose('rover');
    press('Override');
    speak('First');
    const answer = await unanswered(host, () => {
      press('Save');
    });
    speak('Second');
    press('Save');
    answer();
    expect(await screen.findByText('Your earlier save came first. Save again.')).toBeTruthy();
    expect(screen.queryByText(OTHER)).toBeNull();
    host.holding.wait = undefined;
    await save();
    expect(host.commits).toHaveLength(2);
    expect(host.commits[1]).toContain('Second');
  });

  it('keeps the form of a late save while an image is on its way to it', async () => {
    const host = await open();
    let arrive: (asset: { id: string; src: string }) => void = () => undefined;
    vi.mocked(host.engine.putAsset).mockReturnValue(
      new Promise((resolve) => {
        arrive = resolve;
      }),
    );
    choose('rover');
    press('Override');
    speak('First');
    const answer = await unanswered(host, () => {
      press('Save');
    });
    fireEvent.change(screen.getByLabelText('Image'), {
      target: { files: [new File(['x'], 'own.png')] },
    });
    answer();
    await waitFor(() => {
      expect(host.commits).toHaveLength(1);
    });
    await act(async () => new Promise((resolve) => setTimeout(resolve, 20)));
    arrive({ id: 'e'.repeat(64), src: '' });
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute('aria-disabled');
    });
    await save();
    expect(host.commits[1]).toContain('e'.repeat(64));
  });

  it('takes back that nothing is known of a pack once the answer comes', async () => {
    const host = await open();
    const answer = await unanswered(host, () => {
      fireEvent.click(screen.getByRole('switch', { name: 'Use Charts' }));
    });
    expect(screen.getByText(/not known whether this was saved/u)).toBeTruthy();
    answer();
    await waitFor(() => {
      expect(screen.queryByText(/not known whether this was saved/u)).toBeNull();
    });
    expect(screen.getByRole('switch', { name: 'Use Charts' })).not.toBeChecked();
  });

  it('still knows nothing of a save whose call breaks after the page gave up on it', async () => {
    const host = await open();
    let fail: (error: Error) => void = () => undefined;
    host.holding.wait = new Promise((_, reject) => {
      fail = reject;
    });
    vi.useFakeTimers();
    try {
      fireEvent.click(screen.getByRole('switch', { name: 'Use Charts' }));
      await act(async () => vi.advanceTimersByTimeAsync(PATIENCE_MS));
    } finally {
      vi.useRealTimers();
    }

    await act(async () => {
      fail(new TypeError('Failed to fetch'));
      await new Promise((resolve) => setTimeout(resolve, 20));
    });
    expect(screen.getByText(/not known whether this was saved/u)).toBeTruthy();
  });

  it('says wherever it is that changes which cannot be read go with the next one', async () => {
    await open(
      undefined,
      { ...CATALOG, overrideIssues: [{ index: -1, message: 'They cannot be read.' }] },
      '{',
    );
    const said = 'They cannot be read. Your next change of a type or pack replaces them.';
    expect(screen.getByText(said)).toBeTruthy();
    fireEvent.click(screen.getByRole('tab', { name: /Charts/u }));
    expect(screen.getByText(said)).toBeTruthy();
  });

  it('shows an override that the engine refuses as one in no force', async () => {
    const [lead] = CATALOG.packs[0].rules;
    const refused = {
      id: `user/${lead.id}`,
      target: lead.target,
      when: lead.when,
      style: { tone: 'red' as const },
    };
    await open(documentText(1, refused), {
      ...CATALOG,
      userIssues: [{ index: 0, rule: refused.id, message: 'Not this one.' }],
    });
    choose('rover');
    expect(screen.getByText('Not this one.')).toBeTruthy();
    const standings = screen.getByRole('region', { name: 'Precedence' });
    expect(within(standings).getByText('Yours').closest('li')).not.toHaveAttribute('aria-current');
    expect(within(standings).getByText('Charts').closest('li')).toHaveAttribute('aria-current');
  });
});
