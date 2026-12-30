import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CardSheet, type CardSheetProps } from './CardSheet';
import { card, cardHost, refusal, set } from './cardTesting';
import type { CardResult, SaidCard } from '../../../shell/organization/types';

// The sheet of a card (CardSheet.tsx), over a host that a test speaks for: what it sends, what it says of a change of another window, and what becomes of a change that got no answer.

// jsdom has no `showModal`: the stand-in sets the attribute, as the markup would.
const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
beforeEach(() => {
  dialog.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };
});
afterEach(() => {
  cleanup();
  delete dialog.showModal;
});

function mount(first?: SaidCard, over: Partial<CardSheetProps['target']> = {}) {
  const host = cardHost(first);
  const onClose = vi.fn();
  const onSaved = vi.fn<CardSheetProps['onSaved']>();
  const onUnsaved = vi.fn<CardSheetProps['onUnsaved']>();
  const target = { serial: 1, plugin: 'acme', key: 'a', name: 'orders', app: 'Acme', ...over };
  render(
    <CardSheet
      target={target}
      organization={host}
      now={() => new Date('2026-12-28T15:00:00')}
      onSaved={onSaved}
      onUnsaved={onUnsaved}
      onClose={onClose}
    />,
  );
  return { host, onClose, onSaved, onUnsaved };
}

const box = (name: string) => screen.getByRole('textbox', { name });
const type = (name: string, value: string) => fireEvent.change(box(name), { target: { value } });
const pick = (name: string, value: string) =>
  fireEvent.change(screen.getByRole('combobox', { name }), { target: { value } });
const press = (name: string) => {
  fireEvent.click(screen.getByRole('button', { name }));
};

const save = async () =>
  act(async () => {
    press('Save');
    await Promise.resolve();
  });
const sent = (host: ReturnType<typeof cardHost>, at = 0) => host.change.mock.calls[at][0];
const conflict = (
  over: Partial<NonNullable<CardResult['conflicts']>[number]> = {},
): CardResult => ({
  revision: 0,
  conflicts: [
    {
      step: 0,
      set: true,
      value: 'staging',
      revision: 8,
      by: 'person',
      at: '2026-12-28T14:02:00',
      ...over,
    },
  ],
});

describe('the sheet of a card', () => {
  it('says what it is of and what the label does not do, and promises no protection', () => {
    mount(card({ environment: set('production') }));
    const sheet = screen.getByRole('dialog', { name: 'Edit details' });
    expect(within(sheet).getByText('Acme')).toBeInTheDocument();
    expect(
      within(sheet).getByText('Only a label: Omniview does not ask or block because of it.'),
    ).toBeInTheDocument();
    expect(sheet.textContent).not.toMatch(/protect|shield|\bsafe|\block|read-only/i);
    expect(screen.getByRole('combobox', { name: 'Environment' })).toHaveValue('production');
    expect(screen.getByText('Plugins can read this. No passwords or tokens.')).toBeInTheDocument();
  });

  it('opens with the focus on the connection that heads it: no hint hangs, Enter does nothing, and Tab goes to the first field', async () => {
    const user = userEvent.setup();
    const { onClose } = mount(card({ environment: set('production'), owner: set('Ann') }));

    expect(document.activeElement).toHaveTextContent('orders');
    expect(document.activeElement?.closest('[data-ov-tip]')).toBeNull();
    await user.keyboard('{Enter}');
    expect(onClose).not.toHaveBeenCalled();
    await user.tab();
    expect(screen.getByRole('combobox', { name: 'Environment' })).toHaveFocus();
  });

  it('says who set a field and when', () => {
    mount(
      card({
        owner: set('Ann'),
        note: { set: false, value: '', revision: 3, by: 'person', at: '2026-12-27T09:05:00' },
      }),
    );
    expect(box('Owner').closest('[data-ov-tip]')).toHaveAttribute(
      'data-ov-tip',
      'Set by you today 2:02 PM',
    );
    expect(box('Note').closest('[data-ov-tip]')).toHaveAttribute(
      'data-ov-tip',
      'Cleared by you Sun 9:05 AM',
    );
  });

  it('sends what was changed and no more, and closes', async () => {
    const { host, onClose, onSaved } = mount(card({ owner: set('Ann', 3), note: set('old', 2) }));
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('aria-disabled', 'true');
    type('Owner', 'Bob');
    pick('Environment', 'staging');
    await save();
    expect(sent(host)).toEqual({
      operation: expect.any(String) as string,
      seen: 5,
      steps: [
        { do: 'set', at: 'acme/a', field: 'environment', value: 'staging', was: 0 },
        { do: 'set', at: 'acme/a', field: 'owner', value: 'Bob', was: 3 },
      ],
    });
    expect(onSaved).toHaveBeenCalledWith({
      plugin: 'acme',
      key: 'a',
      name: 'orders',
      revision: 9,
      final: undefined,
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('shows what another window changes, and keeps what is typed here', () => {
    const { host } = mount();
    type('Owner', 'Bob');
    act(() => {
      host.say(card({ note: set('of theirs', 6), tags: [{ text: 'eu', revision: 7 }] }));
    });
    expect(box('Owner')).toHaveValue('Bob');
    expect(box('Note')).toHaveValue('of theirs');
    expect(screen.getByRole('button', { name: /Remove eu/ })).toBeInTheDocument();
  });

  it('asks for a new environment whether it counts as production', async () => {
    const { host } = mount();
    pick('Environment', '+');
    expect(box('New environment')).toHaveFocus();
    type('New environment', 'Live');
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('aria-disabled', 'true');
    pick('Counts as production', 'yes');
    await save();
    const [word, field] = sent(host).steps;
    expect(word).toMatchObject({
      do: 'putWord',
      value: { label: 'Live', production: true },
      was: 0,
    });
    expect(field).toMatchObject({ do: 'set', field: 'environment', value: word.field });
  });

  it('adds a tag with Enter and the one that is still typed with Save', async () => {
    const { host } = mount(card({ tags: [{ text: 'eu', revision: 2 }] }));
    type('Tags', 'one');
    fireEvent.keyDown(box('Tags'), { key: 'Enter' });
    type('Tags', 'two');
    press('Remove eu');
    await save();
    expect(sent(host).steps).toEqual([
      { do: 'dropTag', at: 'acme/a', value: 'eu' },
      { do: 'addTag', at: 'acme/a', value: 'one' },
      { do: 'addTag', at: 'acme/a', value: 'two' },
    ]);
  });

  it('says the refusal of the host, and keeps what was typed', async () => {
    const { host, onClose } = mount();
    host.change.mockRejectedValue(refusal('A link needs an http or https address.'));
    press('Add link');
    type('Address', 'javascript:alert(1)');
    await save();
    expect(screen.getByRole('alert')).toHaveTextContent('A link needs an http or https address.');
    expect(box('Address')).toHaveValue('javascript:alert(1)');
    expect(onClose).not.toHaveBeenCalled();
    type('Address', 'https://x.example');
    expect(screen.getByRole('alert')).toBeEmptyDOMElement();
    await save();
    expect(sent(host, 1).operation).not.toBe(sent(host).operation);
    expect(box('Owner')).not.toHaveAttribute('readonly');
  });

  it('asks before it drops what was typed', () => {
    const { onClose } = mount();
    type('Owner', 'Bob');
    press('Cancel');
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.click(
      within(screen.getByRole('dialog', { name: 'Discard changes' })).getByRole('button', {
        name: 'Discard',
      }),
    );
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes at once when nothing was typed', () => {
    const { onClose, host } = mount();
    press('Cancel');
    expect(onClose).toHaveBeenCalledTimes(1);
    cleanup();
    expect(host.followed()).toBe(false);
  });

  it('can change nothing where the host cannot, and says why', () => {
    mount(card({ locked: 'What you organized was saved by a newer version of Omniview.' }));
    expect(
      screen.getByText('What you organized was saved by a newer version of Omniview.'),
    ).toBeInTheDocument();
    expect(box('Owner')).toHaveAttribute('readonly');
    expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
  });

  it('offers to keep or clear what was said of an earlier system', async () => {
    const { host } = mount(card({ environment: set('production', 3, { doubt: 'replaced' }) }));
    expect(
      screen.getByText('Set before this connection was replaced: Environment'),
    ).toBeInTheDocument();
    press('Keep');
    expect(screen.queryByText(/Set before this connection/)).toBeNull();
    await save();
    expect(sent(host).steps).toEqual([
      { do: 'set', at: 'acme/a', field: 'environment', value: 'production', was: 3 },
    ]);
  });
});

describe('a field that another window changed', () => {
  const clash = () => screen.getByText(/^Another window/);
  const conflicted = async (over = {}) => {
    const mounted = mount(card({ environment: set('production', 3) }));
    mounted.host.change.mockResolvedValueOnce(conflict(over));
    fireEvent.change(screen.getByRole('combobox', { name: 'Environment' }), {
      target: { value: '' },
    });
    type('Owner', 'Bob');
    await save();
    return mounted;
  };

  it('says who set it to what and when, and changes nothing before the person answers', async () => {
    const { host, onClose } = await conflicted();
    expect(clash()).toHaveTextContent(
      'Another window set this to Staging at 2:02 PM. Yours: cleared.',
    );
    expect(
      screen.queryByRole('textbox', { name: 'Owner' }),
      'nothing else is changed meanwhile',
    ).toBeNull();
    expect(screen.getByRole('button', { name: 'Keep theirs' })).toHaveFocus();
    expect(host.change).toHaveBeenCalledTimes(1);
    expect(onClose).not.toHaveBeenCalled();
  });

  it('is written over by "Use mine", with the revision that was shown', async () => {
    const { host, onClose } = await conflicted();
    await act(async () => {
      press('Use mine');
      await Promise.resolve();
    });
    expect(sent(host, 1).steps).toEqual([
      { do: 'clear', at: 'acme/a', field: 'environment', was: 8 },
      { do: 'set', at: 'acme/a', field: 'owner', value: 'Bob', was: 0 },
    ]);
    expect(sent(host, 1).operation).not.toBe(sent(host).operation);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('stays by "Keep theirs", and the rest is saved', async () => {
    const { host } = await conflicted();
    await act(async () => {
      press('Keep theirs');
      await Promise.resolve();
    });
    expect(sent(host, 1).steps).toEqual([
      { do: 'set', at: 'acme/a', field: 'owner', value: 'Bob', was: 0 },
    ]);
  });

  it('says a link that was removed, and a stored importance as it is', async () => {
    const { host } = mount(
      card({ links: [{ id: 'l1', title: 'Runbook', address: 'https://a.example', revision: 4 }] }),
    );
    type('Address', 'https://b.example');
    host.change.mockResolvedValueOnce(conflict({ set: false, value: undefined, revision: 0 }));
    await save();
    expect(clash()).toHaveTextContent(
      'Another window removed this at 2:02 PM. Yours: Runbook, https://b.example.',
    );
    cleanup();
    const other = mount(card());
    fireEvent.click(screen.getByRole('radio', { name: 'Critical' }));
    other.host.change.mockResolvedValueOnce(conflict({ value: 'low' }));
    await save();
    expect(clash()).toHaveTextContent(
      'Another window set this to low at 2:02 PM. Yours: Critical.',
    );
  });

  it('says a field that was cleared as cleared, and names the day when it is not today', async () => {
    await conflicted({ set: false, value: undefined, at: '2026-12-27T14:02:00' });
    expect(clash()).toHaveTextContent('Another window cleared this Sun 2:02 PM.');
  });
});

describe('a change that got no answer', () => {
  it('is sent again as it was, and nothing else can be done with the card before', async () => {
    const { host, onSaved, onClose } = mount();
    host.change.mockRejectedValueOnce(new Error('Failed to fetch'));
    type('Owner', 'Bob');
    await save();
    expect(screen.getByRole('alert')).toHaveTextContent('It is not known whether this was saved.');
    expect(box('Owner')).toHaveAttribute('readonly');
    act(() => {
      host.say(card({ revision: 9, owner: set('Bob', 9) }));
    });

    await act(async () => {
      press('Try again');
      await Promise.resolve();
    });
    expect(sent(host, 1)).toEqual(sent(host));
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe('a system that was replaced while the sheet is open', () => {
  const replaced = async () => {
    const mounted = mount(card());
    act(() => {
      mounted.host.say(card({ revision: 8 }));
    });
    type('Owner', 'Bob');
    mounted.host.change.mockResolvedValueOnce({
      revision: 0,
      conflicts: [{ step: 0, set: false, doubt: 'replaced', revision: 8, by: '', at: '' }],
    });
    await save();
    return mounted;
  };

  it('is told in the words of Keep and Clear, and sends what the person had seen', async () => {
    const { host, onClose } = await replaced();
    expect(sent(host).seen, 'the revision of the opening').toBe(5);
    expect(
      screen.getByText('This connection was replaced. Not saved yet: Owner'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('is marked by Keep alone', async () => {
    const { host } = await replaced();
    await act(async () => {
      press('Keep');
      await Promise.resolve();
    });
    expect(sent(host, 1).seen).toBe(8);
    expect(sent(host, 1).steps.map(({ field }) => field)).toEqual(['owner']);
  });

  it('asks the same of a connection that only changed, and Keep saves what was typed', async () => {
    const { host } = mount(card());
    type('Owner', 'Bob');
    host.change.mockResolvedValueOnce({
      revision: 0,
      conflicts: [{ step: 0, set: false, doubt: 'unconfirmed', revision: 8, by: '', at: '' }],
    });
    await save();

    expect(screen.getByText('This connection changed. Not saved yet: Owner')).toBeInTheDocument();

    await act(async () => {
      press('Keep');
      await Promise.resolve();
    });
    expect(sent(host, 1).seen).toBe(8);
    expect(sent(host, 1).steps.map(({ field }) => field)).toEqual(['owner']);
  });

  it('keeps what was typed in the sheet by Back, where nothing stands there of the earlier one, and a second Save sends it', async () => {
    const { host, onClose } = await replaced();
    expect(screen.queryByRole('button', { name: 'Clear' })).toBeNull();
    await act(async () => {
      press('Back');
      await Promise.resolve();
    });
    expect(host.change).toHaveBeenCalledTimes(1);
    expect(box('Owner')).toHaveValue('Bob');
    expect(onClose).not.toHaveBeenCalled();

    await save();
    expect(sent(host, 1).seen).toBe(8);
    expect(sent(host, 1).steps.map(({ field }) => field)).toEqual(['owner']);
  });

  it('takes what stood there of the earlier system off by Clear, and saves it with Save', async () => {
    const { host } = mount(card({ note: set('old', 3) }));
    type('Owner', 'Bob');
    host.change.mockImplementationOnce(async () => {
      host.say(card({ revision: 8, note: set('old', 3, { doubt: 'unconfirmed' }) }));
      return {
        revision: 0,
        conflicts: [{ step: 0, set: false, doubt: 'unconfirmed', revision: 8, by: '', at: '' }],
      };
    });
    await save();
    expect(
      screen.getByText('Not confirmed since this connection changed: Note. Not saved yet: Owner'),
    ).toBeInTheDocument();

    await act(async () => {
      press('Clear');
      await Promise.resolve();
    });
    expect(box('Note')).toHaveValue('');
    await save();
    expect(sent(host, 1).steps.map(({ field }) => field)).toEqual(['owner', 'note']);
  });
});

describe('an importance that this version does not know', () => {
  it('is said as it is stored, and is not lost by a save', async () => {
    const { host } = mount(card({ criticality: set('high', 3) }));
    expect(screen.getByRole('radio', { name: 'high' })).toBeChecked();
    type('Owner', 'Bob');
    host.change.mockResolvedValueOnce({
      revision: 0,
      conflicts: [
        { step: 0, set: true, value: 'low', revision: 8, by: 'person', at: '2026-12-28T14:02:00' },
      ],
    });
    await save();
    expect(sent(host).steps).toHaveLength(1);
  });
});

describe('a host that does not answer', () => {
  const hanging = async () => {
    const mounted = mount();
    let settle: (result: CardResult) => void = () => undefined;
    mounted.host.change.mockReturnValueOnce(
      new Promise((resolve) => {
        settle = resolve;
      }),
    );
    type('Owner', 'Bob');
    await save();
    return {
      ...mounted,
      settle: (result: CardResult) => {
        settle(result);
      },
    };
  };

  it('keeps no one in the sheet, which closes when the person says so', async () => {
    const { onClose, onSaved, settle } = await hanging();
    expect(box('Owner')).toHaveValue('Bob');
    press('Cancel');
    const question = screen.getByRole('dialog', { name: 'Close without an answer' });
    expect(question).toHaveTextContent(
      'The host has not answered. The details may still be saved.',
    );
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.click(within(question).getByRole('button', { name: 'Close anyway' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    cleanup();
    await act(async () => {
      settle({ revision: 9 });
      await Promise.resolve();
    });
    expect(onSaved, 'the notice has its Undo').toHaveBeenCalledTimes(1);
    expect(onClose, 'another sheet may be open by now').toHaveBeenCalledTimes(1);
  });

  it('takes nothing in that would be lost with the sheet, and leaves the focus where it is', async () => {
    const user = userEvent.setup();
    const { host, onClose, settle } = await hanging();
    await user.click(box('Note'));
    await user.keyboard('more');
    await user.click(box('Tags'));
    await user.keyboard('blue{Enter}');
    pick('Environment', 'production');
    press('Add link');
    for (const name of ['Owner', 'Note', 'Tags']) {
      expect(box(name)).toHaveAttribute('readonly');
    }

    expect(box('Owner')).toHaveValue('Bob');
    expect(box('Note')).toHaveValue('');
    expect(box('Tags')).toHaveValue('');
    expect(box('Tags')).toHaveFocus();
    expect(screen.getByRole('combobox', { name: 'Environment' })).toHaveValue('');
    expect(screen.queryByRole('group', { name: 'Link 1' })).toBeNull();
    await act(async () => {
      settle({ revision: 9 });
      await Promise.resolve();
    });
    expect(host.change).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('and answers after all closes the sheet without the question', async () => {
    const { onClose, settle } = await hanging();
    press('Cancel');
    await act(async () => {
      settle({ revision: 9 });
      await Promise.resolve();
    });
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('asks as Save does when the change is sent again to another system', async () => {
    const { host } = mount();
    host.change
      .mockRejectedValueOnce(new Error('Failed to fetch'))
      .mockResolvedValueOnce({
        revision: 0,
        conflicts: [{ step: 0, set: false, doubt: 'replaced', revision: 8, by: '' }],
      });
    type('Owner', 'Bob');
    await save();
    act(() => {
      host.say(card({ revision: 8 }));
    });
    await act(async () => {
      press('Try again');
      await Promise.resolve();
    });
    expect(sent(host, 1)).toEqual(sent(host));
    expect(
      screen.getByText('This connection was replaced. Not saved yet: Owner'),
    ).toBeInTheDocument();
  });
});

describe('an answer that comes after the sheet was closed', () => {
  const late = async (answer: CardResult | Error) => {
    const mounted = mount(card());
    const gate = Promise.withResolvers<CardResult>();
    mounted.host.change.mockReturnValueOnce(gate.promise);
    type('Owner', 'Bob');
    await save();
    cleanup();
    await act(async () => {
      if (answer instanceof Error) {
        gate.reject(answer);
      } else {
        gate.resolve(answer);
      }

      await Promise.resolve();
    });
    return mounted;
  };

  it.each<[string, () => CardResult | Error, string]>([
    [
      'a conflict',
      () => conflict(),
      'Another window changed it at the same time. Nothing was changed.',
    ],
    [
      'another system',
      () => conflict({ doubt: 'replaced' }),
      'The connection was replaced. Nothing was changed.',
    ],
    [
      'a refusal',
      () => refusal('A tag has at most 64 characters.'),
      'A tag has at most 64 characters.',
    ],
    ['no answer', () => new Error('Failed to fetch'), 'It is not known whether this was saved.'],
  ])('tells %s', async (_, answer, reason) => {
    const { onUnsaved, onSaved, onClose } = await late(answer());
    expect(onUnsaved.mock.calls).toEqual([[{ name: 'orders', reason }]]);
    expect(onSaved).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe('many tags', () => {
  // The kit holds each row of a field below its control in the control's track, and centres the label on the control alone.
  it('are a row of the field below its input', () => {
    mount(card({ tags: [{ text: 'eu', revision: 2 }] }));
    const chips = screen.getByRole('group', { name: 'Tags on this card' });
    expect(chips.parentElement).toHaveAttribute('data-ov-layout', 'aligned');
    expect(chips).not.toContainElement(box('Tags'));
  });
});
