import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { ComponentProps } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HomeFolder } from '../home/Home';
import { FolderPanel } from './FolderPanel';
import { folderActions, homeFolder, homeRow } from './folderTesting';

// The panel that puts a connection into a folder (FolderPanel.tsx).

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

const eu = homeRow('acme', 'eu', 'prod-eu (eu-1)', 'Acme');
const lab = homeFolder('g_lab', 'Lab', { rows: [eu] });
const payments = homeFolder('g_pay', 'Payments');
const kept = homeFolder('keeper/p', 'Payments', { keeper: { plugin: 'keeper', name: 'Keeper' } });

function mount(
  folders: readonly HomeFolder[] = [lab, payments, kept],
  connections: ComponentProps<typeof FolderPanel>['connections'] = [eu],
  from?: HomeFolder,
  unseen?: number,
) {
  const actions = folderActions();
  const onClose = vi.fn();
  render(
    <FolderPanel
      connections={connections}
      unseen={unseen}
      from={from}
      folders={folders}
      actions={actions}
      onClose={onClose}
    />,
  );
  return { actions, onClose, user: userEvent.setup() };
}

const field = () => screen.getByRole('searchbox', { name: 'Find or name a folder' });
const lines = () =>
  within(screen.getByRole('group', { name: 'Folders' }))
    .getAllByRole('button')
    .map((line) => line.textContent);

describe('the folders of the panel', () => {
  it('are of each kind, and only one that can take the connection is offered', async () => {
    const { actions, onClose, user } = mount();
    expect(field()).toHaveFocus();
    expect(screen.getByRole('dialog')).toHaveTextContent('prod-eu (eu-1)');
    expect(lines()).toEqual(['Lab Already in Lab', 'Payments', 'Payments Kept in Keeper']);
    const [mine, , theirs] = within(screen.getByRole('group', { name: 'Folders' })).getAllByRole(
      'button',
    );
    expect(mine).toHaveAttribute('aria-disabled', 'true');
    expect(theirs).toHaveAttribute('aria-disabled', 'true');
    await user.click(mine);
    await user.click(theirs);
    expect(actions.add).not.toHaveBeenCalled();
    await user.click(field());
    await user.keyboard('{Enter}');
    expect(actions.add, 'Enter in an empty field takes none').not.toHaveBeenCalled();
    await user.keyboard('{ArrowDown}{ArrowDown}{Enter}');
    expect(actions.add).toHaveBeenCalledWith(payments, [eu]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('are found by keyboard alone, and a new one is the last line', async () => {
    const { actions, user } = mount();
    await user.keyboard('lab');
    expect(lines()).toEqual(['Lab Already in Lab']);
    await user.clear(field());
    await user.keyboard('Pay');
    expect(lines()).toEqual(['Payments', 'Payments Kept in Keeper', 'New folder "Pay"']);
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}');
    expect(screen.getByRole('button', { name: 'New folder "Pay"' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(actions.create).toHaveBeenCalledWith('Pay', [eu], undefined);
  });

  it('offers no new one of a name that a folder beside it has, whatever its case', async () => {
    const { user } = mount();
    await user.keyboard(' PAYMENTS ');
    expect(lines()).toEqual(['Payments', 'Payments Kept in Keeper']);
  });

  it('says that an app keeps one of the name, and makes it', async () => {
    const { actions, user } = mount([kept]);
    await user.keyboard('payments');
    expect(
      screen.getByText('Keeper has a folder "Payments" too. They stay apart for now.'),
    ).toBeInTheDocument();
    await user.keyboard('{Enter}');
    expect(actions.create).toHaveBeenCalledWith('payments', [eu], undefined);
  });
});

describe('what Enter in the field takes', () => {
  const nonProd = homeFolder('g_non', 'Non-prod');
  const prod = homeFolder('g_prod', 'Prod');
  const paymentsEu = homeFolder('g_eu', 'Payments EU');
  const strasse = homeFolder('g_str', 'STRASSE');
  const inside = homeFolder('g_in', 'Inside', { parent: 'g_prod' });
  it.each<[string, string, HomeFolder[], HomeFolder | 'new' | undefined]>([
    ['the folder of exactly that name', 'prod', [nonProd, prod], prod],
    [
      'none, where that one has the connection',
      'Prod',
      [nonProd, { ...prod, rows: [eu] }],
      undefined,
    ],
    ['a new one, where another only begins so', 'Payments', [paymentsEu, kept], 'new'],
    ['a name as the host compares it', 'stra\u200dße', [nonProd, strasse], strasse],
    ['a new one beside a name that only looks alike', 'ı', [homeFolder('g_i', 'i')], 'new'],
    ['one that stands in another', 'inside', [prod, inside], inside],
    ['none for an empty field', '  ', [prod], undefined],
  ])('is %s', async (_what, typed, folders, taken) => {
    const { actions, user } = mount(folders);
    await user.type(field(), typed);
    const marked = document.querySelector('[data-marked]')?.textContent;
    expect(marked?.startsWith('New folder') === true).toBe(taken === 'new');
    await user.keyboard('{Enter}');
    expect(actions.add.mock.calls.map(([folder]) => folder)).toEqual(
      taken === 'new' || taken === undefined ? [] : [taken],
    );
    expect(actions.create).toHaveBeenCalledTimes(taken === 'new' ? 1 : 0);
  });
});

describe('a change that the panel cannot make', () => {
  it('for a name that another window took offers that folder', async () => {
    const { actions, onClose, user } = mount([lab, { ...payments, name: 'ＰＡＹ' }]);
    actions.create.mockResolvedValueOnce({ kind: 'taken', folder: 'g_pay' });
    await user.keyboard('pay{Enter}');
    expect(await screen.findByText('There is already a folder "ＰＡＹ".')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Add to it' }));
    expect(actions.add).toHaveBeenCalledWith({ key: 'g_pay', name: 'ＰＡＹ' }, [eu]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('says it in the words of the host', async () => {
    const { actions, user } = mount();
    actions.add.mockResolvedValueOnce({ kind: 'refused', reason: 'This folder is not there.' });
    await user.keyboard('payments{Enter}');
    expect(await screen.findByRole('alert')).toHaveTextContent('This folder is not there.');
  });

  it('sends the same one again when nobody knows whether it was made', async () => {
    const { actions, onClose, user } = mount();
    const again = vi.fn(async () => Promise.resolve({ kind: 'saved' as const }));
    actions.add.mockResolvedValueOnce({ kind: 'unknown', again });
    await user.keyboard('payments{Enter}');
    await screen.findByRole('button', { name: 'Try again' });
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose, 'it may have been made').not.toHaveBeenCalled();
    const question = screen.getByRole('dialog', { name: 'Close without an answer' });
    await user.click(within(question).getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: 'Try again' }));
    expect(again).toHaveBeenCalledTimes(1);
    expect(actions.add).toHaveBeenCalledTimes(1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe('several connections', () => {
  const us = homeRow('acme', 'us', 'prod-us', 'Acme');

  it('go into a folder that has some of them, and it says how many', async () => {
    const { actions, user } = mount([lab, payments], [eu, us], undefined, 1);
    expect(screen.getByRole('dialog')).toHaveTextContent(
      'prod-eu (eu-1) and 1 more, 1 not shown now',
    );
    expect(lines()).toEqual(['Lab 1 of 2', 'Payments']);
    await user.click(screen.getByRole('button', { name: /^Lab/ }));
    expect(actions.add).toHaveBeenCalledWith(lab, [eu, us]);
  });

  it('are moved out of the folder that they are in, also into a new one', async () => {
    const { actions, user } = mount([lab, payments], [eu, us], lab);
    expect(screen.getByRole('dialog', { name: 'Move to folder' })).toBeInTheDocument();
    expect(lines()).toEqual(['Lab Already in Lab', 'Payments']);
    await user.click(screen.getByRole('button', { name: 'Payments' }));
    expect(actions.transfer).toHaveBeenCalledWith(lab, payments, [eu, us]);
    await user.type(field(), 'Pay{Enter}');
    expect(actions.create).toHaveBeenCalledWith('Pay', [eu, us], lab);
  });
});

describe('a change that takes long', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('is said after half a second by the line that was pressed, which takes no second press', async () => {
    vi.useFakeTimers();
    const many = Array.from({ length: 4096 }, (_, index) =>
      homeRow('acme', String(index), `c-${String(index)}`, 'Acme'),
    );
    const { actions } = mount([lab, payments], many, lab);
    vi.mocked(actions.transfer).mockReturnValue(new Promise(() => undefined));
    const press = () => {
      fireEvent.click(screen.getByRole('button', { name: /^Payments/ }));
    };

    press();
    await act(async () => vi.advanceTimersByTimeAsync(400));
    expect(lines().join()).not.toContain('Moving');
    await act(async () => vi.advanceTimersByTimeAsync(200));
    expect(lines()).toEqual(['Lab Already in Lab', 'Payments Moving 4,096 connections…']);
    press();
    expect(actions.transfer).toHaveBeenCalledOnce();
  });
});
