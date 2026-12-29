import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { category, setting } from '../model/testing';
import type { HostCategory } from '../model/types';
import { mount, teardown } from '../testing';
import { SettingsSlots } from './coreSlots';
import { Page, type PageView } from './Page';
import { sectionsOfPage } from './sectionTree';
import { createSlotRegistry, type SlotRegistry } from './slots';

afterEach(teardown);

/** The pages of a host that declares these categories, as the window draws them: every page over the real session and form. */
async function pagesOf(...declared: readonly HostCategory[]): Promise<readonly PageView[]> {
  const m = await mount({
    first: async () => ({
      categories: Object.fromEntries(declared.map((entry) => [entry.id, entry])),
    }),
  });
  const state = m.session.getState();
  if (state.phase !== 'ready') {
    throw new Error('The session is not ready.');
  }

  m.unmount();
  cleanup();
  return state.model.pages.map((page) => ({
    ...page,
    branch: 'core',
    sections: sectionsOfPage(state.model.schema.sections, page.fields),
    form: state.form,
    session: m.session,
  }));
}

const view = (
  page: PageView,
  slots: SlotRegistry,
  props: Partial<Parameters<typeof Page>[0]> = {},
) =>
  render(
    <SettingsSlots value={slots}>
      <Page headingLevel="h2" page={page} {...props} />
    </SettingsSlots>,
  );

const toggle = (id: string, label: string, extra = {}) =>
  setting(id, 'toggle', label, '', false, extra);

describe('a page of declared groups', () => {
  const sample = category(
    'sample',
    'Sample',
    'What the page is for',
    '',
    [
      toggle('loose', 'Loose row'),
      toggle('deep', 'Deep row', { group: 'inner' }),
      toggle('top', 'Top row', { group: 'outer' }),
      toggle('rare', 'Rare row', { group: 'rare' }),
    ],
    {
      groups: [
        { id: 'outer', label: 'Outer Group', order: 1 },
        { id: 'inner', label: 'Inner Group', parent: 'outer', order: 1 },
        { id: 'rare', label: 'Rare Group', order: 2, collapsed: true },
      ],
    },
  );

  it("draws the page's own rows without a header, each group under its titled separator, and a nested group inside its parent", async () => {
    const [page] = await pagesOf(sample);
    view(page, createSlotRegistry());
    const outer = screen.getByRole('region', { name: 'Outer Group' });
    expect(screen.getByRole('heading', { level: 3, name: 'Outer Group' })).toBeInTheDocument();
    expect(
      within(outer).getByRole('heading', { level: 4, name: 'Inner Group' }),
    ).toBeInTheDocument();
    expect(within(outer).getByText('Top row')).toBeInTheDocument();
    expect(within(outer).getByText('Deep row')).toBeInTheDocument();
    expect(screen.getByText('Loose row').closest('[data-ov-part="group-header"]')).toBeNull();
  });

  it('folds a group the host declares collapsed, and draws its rows when it is opened', async () => {
    const user = userEvent.setup();
    const [page] = await pagesOf(sample);
    view(page, createSlotRegistry());
    const trigger = screen.getByRole('button', { name: 'Rare Group' });
    expect(trigger).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('Rare row')).toBeNull();
    await user.click(trigger);
    expect(screen.getByText('Rare row')).toBeInTheDocument();
  });

  it('does not fold a group the host did not declare collapsed', async () => {
    const [page] = await pagesOf(sample);
    view(page, createSlotRegistry());
    expect(screen.queryByRole('button', { name: 'Outer Group' })).toBeNull();
  });
});

describe('the slot registry', () => {
  const custom = (meta: Pick<HostCategory, 'page' | 'pageOnly'> = {}) =>
    category('custom', 'Custom', '', '', [toggle('one', 'One row')], meta);

  it('draws the view a page names in its `page`, in place of nothing the host did not declare', async () => {
    const [page] = await pagesOf(custom({ page: 'plugin:acme:view', pageOnly: true }));
    const slots = createSlotRegistry();
    slots.registerPage({
      id: 'plugin:acme:view',
      position: 'replace',
      render: ({ pageId }) => <p>The view of {pageId}</p>,
    });
    view(page, slots);
    expect(screen.getByText('The view of custom')).toBeInTheDocument();
    expect(screen.queryByText('One row')).toBeNull();
  });

  it('draws the rows below a view that is not the whole page, and above it a view that asks for the top', async () => {
    const [page] = await pagesOf(custom({ page: 'plugin:acme:view' }));
    const slots = createSlotRegistry();
    slots.registerPage({
      id: 'after',
      on: ['plugin:acme:view'],
      position: 'after-rows',
      render: () => <p>Below</p>,
    });
    slots.registerPage({
      id: 'before',
      on: ['plugin:acme:view'],
      position: 'before-rows',
      render: () => <p>Above</p>,
    });
    view(page, slots);
    const text = document.body.textContent ?? '';
    expect(text.indexOf('Above')).toBeLessThan(text.indexOf('One row'));
    expect(text.indexOf('One row')).toBeLessThan(text.indexOf('Below'));
  });

  it('falls back to the declared rows when the named view is not registered', async () => {
    const [page] = await pagesOf(custom({ page: 'plugin:acme:missing' }));
    view(page, createSlotRegistry());
    expect(screen.getByText('One row')).toBeInTheDocument();
  });

  it('answers to a field the page draws as well as to a page or an editor', async () => {
    const [page] = await pagesOf(custom());
    const slots = createSlotRegistry();
    slots.registerPage({
      id: 'by-field',
      on: ['custom.one'],
      position: 'before-rows',
      render: () => <p>Summary</p>,
    });
    view(page, slots);
    expect(screen.getByText('Summary')).toBeInTheDocument();
  });

  it("draws a setting's declared editor in its own row, and the standard control when none is registered", async () => {
    const [page] = await pagesOf(
      category('custom', 'Custom', '', '', [
        setting('tint', 'text', 'Tint', '', 'red', { editor: 'plugin:acme:tint' }),
        toggle('plain', 'Plain'),
      ]),
    );
    const slots = createSlotRegistry();
    slots.registerEditor({
      id: 'plugin:acme:tint',
      render: ({ field }) => (
        <output aria-label="Custom tint">
          {typeof field.value === 'string' ? field.value : ''}
        </output>
      ),
    });
    view(page, slots);
    expect(screen.getByLabelText('Custom tint')).toHaveTextContent('red');
    cleanup();
    view(page, createSlotRegistry());
    expect(screen.queryByLabelText('Custom tint')).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Tint' })).toBeInTheDocument();
  });

  it('stops answering when a registration is undone', () => {
    const slots = createSlotRegistry();
    const stop = slots.registerPage({ id: 'x', position: 'replace', render: () => null });
    expect(slots.pageSlots(['x'])).toHaveLength(1);
    stop();
    expect(slots.pageSlots(['x'])).toHaveLength(0);
  });
});

describe('the header and the group landing page', () => {
  const pages = async () =>
    pagesOf(
      category('tools', 'Tools', 'Everything about tools', '', [], { order: 1 }),
      category('build', 'Build', 'How things are built', '', [toggle('fast', 'Fast build')], {
        parent: 'tools',
        order: 1,
      }),
    );

  it('lists the child pages of a page that has none of its own, and opens the one that is chosen', async () => {
    const user = userEvent.setup();
    const all = await pages();
    const onSelect = vi.fn();
    view(
      all.find((page) => page.id === 'tools')!,
      createSlotRegistry(),
      { pages: all, onSelect },
    );
    await user.click(screen.getByRole('button', { name: /Build/ }));
    expect(onSelect).toHaveBeenCalledWith('build');
  });

  it('names the ancestors of a page as links ahead of its title', async () => {
    const user = userEvent.setup();
    const all = await pages();
    const onSelect = vi.fn();
    view(
      all.find((page) => page.id === 'build')!,
      createSlotRegistry(),
      { pages: all, onSelect },
    );
    expect(screen.getByRole('heading', { level: 2, name: 'Build' })).toBeInTheDocument();
    await user.click(
      within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByRole('button', {
        name: 'Tools',
      }),
    );
    expect(onSelect).toHaveBeenCalledWith('tools');
  });

  it('shows Revert changes only when the page has changes and something to revert them with', async () => {
    const user = userEvent.setup();
    const all = await pages();
    const build = all.find((page) => page.id === 'build')!;
    const onRevert = vi.fn();
    const { unmount } = view(build, createSlotRegistry(), { changes: 0, onRevert });
    expect(screen.queryByRole('button', { name: 'Revert changes' })).toBeNull();
    unmount();
    view(build, createSlotRegistry(), { changes: 2 });
    expect(screen.queryByRole('button', { name: 'Revert changes' })).toBeNull();
    cleanup();
    view(build, createSlotRegistry(), { changes: 2, onRevert });
    await user.click(screen.getByRole('button', { name: 'Revert changes' }));
    expect(onRevert).toHaveBeenCalledTimes(1);
  });

  it('says so when the revert did not go through', async () => {
    const build = (await pages()).find((page) => page.id === 'build')!;
    view(build, createSlotRegistry(), { changes: 2, onRevert: vi.fn(), revertFailed: true });
    expect(screen.getByRole('alert')).toHaveTextContent('Couldn’t revert the changes.');
    cleanup();
    view(build, createSlotRegistry(), { changes: 2, onRevert: vi.fn() });
    expect(screen.queryByRole('alert')).toBeNull();
  });
});
