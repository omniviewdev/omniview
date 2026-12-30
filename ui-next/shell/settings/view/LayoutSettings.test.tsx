import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import { afterEach, describe, expect, it } from 'vitest';
import { memoryLayoutHost } from '../../../plugins/host/layout/testing';
import { createHostDocument } from '../hostDocument';
import { LAYOUT_DOCUMENT } from '../layoutReset';
import { LayoutSettings } from './LayoutSettings';

// jsdom has no modal dialog: a stand-in that opens the element, as the attribute does.
const dialog = HTMLDialogElement.prototype as unknown as {
  showModal?: () => void;
  close?: () => void;
};
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

dialog.close ??= function close(this: HTMLDialogElement) {
  this.removeAttribute('open');
};

// The Layout page: one command behind one question, no sentence on the page in any state, and a reset that is a fresh document on the host's revision.

const ARRANGED = {
  version: 1,
  revision: 6,
  lists: {
    'acme/type:acme/res:/widgets': { columns: [{ id: 'name' }, { id: 'age', hidden: true }] },
  },
  details: { 'acme/type:acme/res:/widgets': { tabs: [{ id: 'logs' }], sections: [] } },
  chrome: { statusBar: [{ id: 'clock', hidden: true }] },
};

function mount(initial: unknown = ARRANGED) {
  const host = memoryLayoutHost(initial);
  const view = render(
    <LayoutSettings document={createHostDocument(host.client(), LAYOUT_DOCUMENT)} />,
  );
  return { host, ...view };
}

afterEach(cleanup);

describe('the Layout page', () => {
  it('has one row for each page with a choice of layouts, and no sentence', async () => {
    const { container } = mount();
    expect(screen.getByRole('heading', { name: 'Page Layouts' })).toBeInTheDocument();
    const row = screen.getByRole('radiogroup', { name: 'Relationships' });
    await waitFor(() => {
      expect(within(row).getByRole('radio', { name: 'List' })).toBeChecked();
    });
    // The default is not a change: there is nothing to reset.
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'Reset all',
    ]);
    expectNoProse(container);
  });

  it('is not a failure, and no layout is chosen or can be, while the layout is being read', async () => {
    const { host } = mount();
    const row = screen.getByRole('radiogroup', { name: 'Relationships' });
    expect(screen.queryByText('The layout could not be read.')).toBeNull();
    expect(within(row).queryByRole('radio', { checked: true })).toBeNull();
    const graph = within(row).getByRole('radio', { name: 'Graph' });
    expect(graph).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(graph);
    await within(row).findByRole('radio', { name: 'List', checked: true });
    expect(graph).not.toHaveAttribute('aria-disabled');
    expect(host.attempts()).toBe(0);
  });

  it('says so when the layout could not be read', async () => {
    const host = memoryLayoutHost(ARRANGED);
    host.fail(1);
    render(<LayoutSettings document={createHostDocument(host.client(), LAYOUT_DOCUMENT)} />);
    expect(await screen.findAllByText('The layout could not be read.')).not.toHaveLength(0);
  });

  it("keeps a layout chosen here, and gives the default back with the row's reset", async () => {
    const user = userEvent.setup();
    const { host } = mount();
    const row = screen.getByRole('radiogroup', { name: 'Relationships' });
    await waitFor(() => {
      expect(within(row).getByRole('radio', { name: 'List' })).toBeChecked();
    });
    await user.click(within(row).getByRole('radio', { name: 'Graph' }));
    expect(within(row).getByRole('radio', { name: 'Graph' })).toBeChecked();
    await waitFor(() => {
      expect(host.document()).toMatchObject({
        pages: { 'host/relationships': { layout: 'graph' } },
        lists: ARRANGED.lists,
      });
    });
    await user.click(screen.getByRole('button', { name: 'Reset Relationships layout' }));
    await waitFor(() => {
      expect((host.document() as { pages: Record<string, unknown> }).pages).toEqual({});
    });
    expect(within(row).getByRole('radio', { name: 'List' })).toBeChecked();
    expect(screen.queryByRole('button', { name: 'Reset Relationships layout' })).toBeNull();
  });

  it('asks in four words or fewer and writes nothing until it is answered', async () => {
    const user = userEvent.setup();
    const { host, container } = mount();
    await user.click(screen.getByRole('button', { name: 'Reset all' }));
    const dialog = screen.getByRole('dialog', { name: 'Reset all layouts?' });
    expect(dialog).toBeInTheDocument();
    expect('Reset all layouts?'.split(' ').length).toBeLessThanOrEqual(4);
    expectNoProse(container);
    expect(host.attempts()).toBe(0);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(host.attempts()).toBe(0);
    expect(host.document()).toEqual(ARRANGED);
  });

  it('replaces every arrangement with a fresh document at the next revision, once it is confirmed, and closes', async () => {
    const user = userEvent.setup();
    const { host, container } = mount();
    await user.click(screen.getByRole('button', { name: 'Reset all' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reset' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(host.commits).toEqual([{ version: 1, revision: 7, lists: {}, details: {}, chrome: {} }]);
    expectNoProse(container);
  });

  it('stays open with the reason when the host cannot be asked, and resets when it is asked again', async () => {
    const user = userEvent.setup();
    const { host, container } = mount();
    host.fail(1);
    await user.click(screen.getByRole('button', { name: 'Reset all' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reset' }));
    expect(
      await within(screen.getByRole('dialog')).findByText('The layout could not be read.'),
    ).toBeInTheDocument();
    expect(host.commits).toEqual([]);
    expectNoProse(container);
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reset' }));
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(host.document()).toEqual({
      version: 1,
      revision: 7,
      lists: {},
      details: {},
      chrome: {},
    });
  });

  it('says that a write the host would not keep could not be reset, and leaves what was there', async () => {
    const user = userEvent.setup();
    const { host } = mount();
    // The read answers, and the commit that follows does not.
    const client = host.client();
    const failing = {
      ...client,
      commit: async () =>
        Promise.reject(new Error('Settings could not be saved. Check the values and try again.')),
    };
    cleanup();
    render(<LayoutSettings document={createHostDocument(failing, LAYOUT_DOCUMENT)} />);
    await user.click(screen.getByRole('button', { name: 'Reset all' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Reset' }));
    expect(
      await within(screen.getByRole('dialog')).findByText('The layout could not be reset.'),
    ).toBeInTheDocument();
    expect(host.document()).toEqual(ARRANGED);
  });
});
