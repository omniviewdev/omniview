import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FolderSheet, type FolderSheetProps } from './FolderSheet';
import { set } from './cardTesting';
import { folderActions, folderCard, homeFolder, homeRow } from './folderTesting';
import type { CardConflict, SaidFolderCard } from '../../../shell/organization/types';

// The sheet of a folder (FolderSheet.tsx): a new one, connections that are added, a name, and how it looks.

const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
let shown: HTMLStyleElement;
beforeEach(() => {
  // jsdom has no Popover API either: a popover is `display: none` until a rule says otherwise.
  shown = document.createElement('style');
  shown.textContent = '[popover] { display: block !important; }';
  document.head.append(shown);
  dialog.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };
});
afterEach(() => {
  cleanup();
  shown.remove();
  delete dialog.showModal;
});

const eu = homeRow('acme', 'eu', 'prod', 'Acme');
const us = homeRow('beta', 'us', 'prod', 'Beta');
const mine = homeRow('acme', 'in', 'staging', 'Acme');
const payments = homeFolder('g_pay', 'Payments', { rows: [mine] });
const kept = homeFolder('keeper/l', 'Lab', { keeper: { plugin: 'keeper', name: 'Keeper' } });

function mount(of: FolderSheetProps['of'], first?: SaidFolderCard) {
  const actions = folderActions(first);
  const onClose = vi.fn();
  render(
    <FolderSheet
      of={of}
      connections={[eu, us, mine]}
      folders={[payments, kept]}
      actions={actions}
      onClose={onClose}
    />,
  );
  return { actions, onClose, user: userEvent.setup() };
}

const name = () => screen.getByRole('textbox', { name: 'Name' });
const button = (label: string) => screen.getByRole('button', { name: label });
const options = () => screen.getAllByRole('option').map((option) => option.textContent);

describe('connections that are added', () => {
  it('are ticked by name and app, and those that are in it are not', async () => {
    const { actions, onClose, user } = mount({ do: 'add', folder: payments });
    expect(button('Add')).toHaveAttribute('aria-disabled', 'true');
    await user.click(screen.getByRole('combobox', { name: 'Connections' }));
    expect(options()).toEqual(['prod Acme', 'prod Beta', 'staging Already in Payments']);
    for (const option of screen.getAllByRole('option')) {
      await user.click(option);
    }

    await user.keyboard('{Escape}');
    await user.click(button('Add 2'));
    expect(actions.add).toHaveBeenCalledWith(payments, [eu, us]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe('a new folder', () => {
  it('is written once it has a name', async () => {
    const { actions, user } = mount({ do: 'new' });
    expect(name()).toHaveFocus();
    expect(button('Create')).toHaveAttribute('aria-disabled', 'true');
    await user.keyboard('  Pay  ');
    await user.keyboard('{Enter}');
    expect(actions.create).toHaveBeenCalledWith('Pay', []);
  });

  it('says that an app keeps one of the name', async () => {
    const { user } = mount({ do: 'new' });
    await user.keyboard('lab');
    expect(name()).toHaveAccessibleDescription(
      'Keeper has a folder "Lab" too. They stay apart for now.',
    );
  });

  it('of a name that is taken offers to add to that folder', async () => {
    const { actions, onClose, user } = mount({ do: 'new' });
    actions.create.mockResolvedValueOnce({ kind: 'taken', folder: 'g_pay' });
    await user.keyboard('payments');
    await user.click(screen.getByRole('combobox', { name: 'Connections' }));
    await user.click(screen.getAllByRole('option')[0]);
    await user.keyboard('{Escape}');
    await user.click(button('Create'));
    expect(await screen.findByText('There is already a folder "Payments".')).toBeInTheDocument();
    await user.click(button('Add to it'));
    expect(actions.add).toHaveBeenCalledWith({ key: 'g_pay', name: 'Payments' }, [eu]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe('a sheet that is closed with something in it', () => {
  const ways: ReadonlyArray<[string, (user: ReturnType<typeof userEvent.setup>) => Promise<void>]> =
    [
      [
        'Escape',
        async () => {
          fireEvent(
            screen.getAllByRole('dialog')[0],
            new Event('cancel', { cancelable: true, bubbles: false }),
          );
          return Promise.resolve();
        },
      ],
      ['Cancel', async (user) => user.click(button('Cancel'))],
      ['Close', async (user) => user.click(button('Close'))],
    ];
  const sheets: ReadonlyArray<[string, FolderSheetProps['of']]> = [
    ['new', { do: 'new' }],
    ['add', { do: 'add', folder: payments }],
    ['rename', { do: 'rename', folder: payments }],
    ['edit', { do: 'edit', folder: payments }],
  ];
  it.each(
    sheets.flatMap(([name_, of]) => ways.map(([way, press]) => [name_, way, of, press] as const)),
  )(
    'asks before the %s sheet loses it by %s, and does not when nothing was typed',
    async (_name, _way, of, press) => {
      const empty = mount(of);
      await press(empty.user);
      expect(empty.onClose).toHaveBeenCalledTimes(1);
      cleanup();

      const { onClose, user } = mount(of);
      if (of.do === 'add') {
        await user.click(screen.getByRole('combobox', { name: 'Connections' }));
        await user.click(screen.getAllByRole('option')[0]);
        await user.keyboard('{Escape}');
      } else {
        await user.type(name(), 'x');
      }

      await press(user);
      expect(onClose).not.toHaveBeenCalled();
      const question = screen.getByRole('dialog', { name: 'Discard changes' });
      await user.click(within(question).getByRole('button', { name: 'Cancel' }));
      expect(screen.queryByRole('dialog', { name: 'Discard changes' })).not.toBeInTheDocument();
      await press(user);
      await user.click(button('Discard'));
      expect(onClose).toHaveBeenCalledTimes(1);
    },
  );

  it('is not closed by a press outside it', () => {
    const { onClose } = mount({ do: 'new' });
    fireEvent.click(screen.getByRole('dialog'));
    fireEvent.pointerDown(screen.getByRole('dialog'));
    expect(onClose).not.toHaveBeenCalled();
  });
});

const conflict = (over: Partial<CardConflict> = {}): CardConflict => ({
  step: 0,
  set: true,
  value: 'Pay',
  revision: 8,
  by: 'person',
  ...over,
});

describe('a folder that is edited', () => {
  it('sends what was changed and no more', async () => {
    const { actions, user } = mount(
      { do: 'edit', folder: payments },
      folderCard({ colour: set('red', 4) }),
    );
    expect(button('Save')).toHaveAttribute('aria-disabled', 'true');
    await user.click(screen.getByRole('radio', { name: 'None' }));
    await user.click(screen.getByRole('radio', { name: 'shield' }));
    await user.click(button('Save'));
    expect(actions.save).toHaveBeenCalledWith(payments, [
      { do: 'clear', group: 'g_pay', field: 'colour', was: 4 },
      { do: 'set', group: 'g_pay', field: 'icon', value: 'shield', was: 0 },
    ]);
  });

  it('has its owner, its note and its links, which are not on the sheet of its name', async () => {
    const link = { id: 'l_1', title: 'Runbook', address: 'https://a.example', revision: 6 };
    const { actions, user } = mount(
      { do: 'edit', folder: payments },
      folderCard({ note: set('Old', 3), links: [link] }),
    );
    await user.type(screen.getByRole('textbox', { name: 'Owner' }), 'Ann');
    await user.clear(screen.getByRole('textbox', { name: 'Note' }));
    await user.type(screen.getByRole('textbox', { name: 'Title' }), ' 2');
    await user.click(button('Add link'));
    expect(button('Save'), 'a new link without a word is none').not.toHaveAttribute(
      'aria-disabled',
    );
    await user.type(screen.getAllByRole('textbox', { name: 'Title' })[1], 'Board');
    expect(button('Save')).toHaveAttribute('aria-disabled', 'true');
    await user.type(screen.getAllByRole('textbox', { name: 'Address' })[1], 'https://b.example');
    await user.click(button('Save'));
    expect(actions.save.mock.lastCall?.[1]).toEqual([
      { do: 'clear', group: 'g_pay', field: 'note', was: 3 },
      { do: 'set', group: 'g_pay', field: 'owner', value: 'Ann', was: 0 },
      {
        do: 'putLink',
        group: 'g_pay',
        field: 'l_1',
        value: { title: 'Runbook 2', address: 'https://a.example' },
        was: 6,
      },
      { do: 'putLink', group: 'g_pay', value: { title: 'Board', address: 'https://b.example' } },
    ]);
    cleanup();

    mount({ do: 'rename', folder: payments });
    expect(screen.queryByRole('textbox', { name: 'Note' })).toBeNull();
  });

  it('asks about a link that another window changed', async () => {
    const link = { id: 'l_1', title: 'Runbook', address: 'https://a.example', revision: 6 };
    const { actions, user } = mount(
      { do: 'edit', folder: payments },
      folderCard({ links: [link] }),
    );
    actions.save.mockResolvedValueOnce({
      kind: 'conflicts',
      conflicts: [conflict({ value: { title: 'Theirs', address: 'https://c.example' } })],
    });
    await user.click(button('Remove link 1'));
    await user.click(button('Save'));
    expect(
      await screen.findByText(
        'Another window changed it to "Theirs (https://c.example)". Yours: none.',
      ),
    ).toBeInTheDocument();
    await user.click(button('Use mine'));
    expect(actions.save.mock.lastCall?.[1]).toEqual([
      { do: 'dropLink', group: 'g_pay', field: 'l_1', was: 8 },
    ]);
  });

  it('asks about what another window changed, and says mine over it', async () => {
    const { actions, onClose, user } = mount({ do: 'rename', folder: payments });
    actions.save.mockResolvedValueOnce({ kind: 'conflicts', conflicts: [conflict()] });
    expect(name()).toHaveValue('Payments');
    await user.clear(name());
    await user.type(name(), 'Billing{Enter}');
    expect(
      await screen.findByText('Another window changed it to "Pay". Yours: "Billing".'),
    ).toBeInTheDocument();
    expect(button('Keep theirs'), 'the safe answer has the focus').toHaveFocus();
    await user.click(button('Use mine'));
    expect(actions.save.mock.lastCall).toEqual([
      payments,
      [{ do: 'set', group: 'g_pay', field: 'name', value: 'Billing', was: 8 }],
    ]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('holds what is typed while it is saved, with the focus where it was, and a second press sends nothing', async () => {
    const { actions, onClose, user } = mount({ do: 'edit', folder: payments });
    let answer: (result: Awaited<ReturnType<typeof actions.save>>) => void = () => undefined;
    actions.save.mockImplementationOnce(
      async () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );
    await user.click(screen.getByRole('radio', { name: 'Blue' }));
    await user.click(name());
    await user.keyboard('{Enter}');
    await user.keyboard(' and more{Enter}');
    expect(name()).toHaveValue('Payments');
    expect(name()).toHaveFocus();
    expect(actions.save).toHaveBeenCalledTimes(1);

    act(() => {
      answer({ kind: 'conflicts', conflicts: [conflict({ value: 'green' })] });
    });
    const asked = await screen.findByText(/Another window changed it to "green"/);
    expect(asked.closest('[role="alert"]')).toHaveTextContent('Color');
    expect(onClose).not.toHaveBeenCalled();
  });

  it('asks nothing while the answers are saved: what was asked is about what was sent before', async () => {
    const { actions, user } = mount({ do: 'edit', folder: payments });
    actions.save
      .mockResolvedValueOnce({
        kind: 'conflicts',
        conflicts: [conflict({ value: 'Theirs' }), conflict({ step: 1, value: 'red' })],
      })
      .mockImplementationOnce(async () => new Promise(() => undefined));
    await user.type(name(), 's');
    await user.click(screen.getByRole('radio', { name: 'Blue' }));
    await user.click(button('Save'));
    await user.click((await screen.findAllByRole('button', { name: 'Keep theirs' }))[0]);
    await user.click(button('Use mine'));
    expect(actions.save).toHaveBeenCalledTimes(2);
    expect(screen.queryByText(/Another window changed it/)).toBeNull();
    expect(name()).toHaveAttribute('readonly');
  });

  it('asks about each, one after the other, and the focus goes on to the next', async () => {
    const { actions, user } = mount({ do: 'edit', folder: payments });
    actions.save.mockResolvedValueOnce({
      kind: 'conflicts',
      conflicts: [conflict(), conflict({ step: 1, value: 'red' })],
    });
    await user.type(name(), 's');
    await user.click(screen.getByRole('radio', { name: 'Blue' }));
    await user.click(button('Save'));
    const [first, second] = await screen.findAllByRole('button', { name: 'Keep theirs' });
    expect(first).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(second).toHaveFocus();
  });

  it('says the name that the folder has now', () => {
    const actions = folderActions();
    const props = {
      of: { do: 'add' as const, folder: payments },
      connections: [eu, mine],
      actions,
      onClose: vi.fn(),
    };
    const { rerender } = render(<FolderSheet {...props} folders={[payments]} />);
    rerender(<FolderSheet {...props} folders={[{ ...payments, name: 'Billing' }]} />);
    expect(screen.getByRole('dialog')).toHaveTextContent('Billing');
    expect(screen.getByRole('dialog')).not.toHaveTextContent('Payments');
  });

  it('or leaves theirs and writes nothing', async () => {
    const { actions, onClose, user } = mount({ do: 'rename', folder: payments });
    actions.save.mockResolvedValueOnce({ kind: 'conflicts', conflicts: [conflict()] });
    await user.clear(name());
    await user.type(name(), 'Billing{Enter}');
    await user.click(await screen.findByRole('button', { name: 'Keep theirs' }));
    expect(actions.save).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('shows what another window saves where nothing was changed here, and that the folder is gone', async () => {
    const { actions, user } = mount({ do: 'edit', folder: payments });
    act(() => {
      actions.say(folderCard({ name: set('Pay', 9) }));
    });
    expect(name()).toHaveValue('Pay');
    await user.type(name(), 's');
    act(() => {
      actions.say(folderCard({ gone: true }));
    });
    await waitFor(() => {
      expect(screen.getByText('This folder was deleted.')).toBeInTheDocument();
    });
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument();
  });

  it('that is closed before the host answers has it told', async () => {
    const { actions, user } = mount({ do: 'rename', folder: payments });
    let answer: ((of: { kind: 'refused'; reason: string }) => void) | undefined;
    actions.save.mockReturnValueOnce(
      new Promise((resolve) => {
        answer = resolve;
      }),
    );
    await user.type(name(), 's{Enter}');
    cleanup();
    answer?.({ kind: 'refused', reason: 'Omniview is closing.' });
    await waitFor(() => {
      expect(actions.unsaved).toHaveBeenCalledWith('Payments', 'Omniview is closing.');
    });
  });
});
