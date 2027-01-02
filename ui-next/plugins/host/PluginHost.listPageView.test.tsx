import { MenuHost } from '@omniviewdev/kit';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ContextV1, ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { installPopover, teardown } from '../../shell/notices/testing';
import { installDialog } from '../../shell/palette/testing';
import { acme, answering, startedOn, widgetPage, WIDGETS, type Widget } from '../testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE } from './pages/route';

// jsdom lays nothing out: the table's region gets the size a browser would give it, so rows are in view.
Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

// What a list's hook answers besides its rows, through the real host: the commands as the hook has them, the row the panel is of, the panel and the unsaved mark.

installDialog();
beforeAll(installPopover);
afterAll(teardown);

const declared = { onSelect: vi.fn() };

function useView(context: ContextV1): ListPageViewV1<Widget> {
  const [open, setOpen] = useState<string>();
  const [made, setMade] = useState(0);
  return {
    ...answering(WIDGETS)(context),
    commands: {
      primary: {
        id: 'create',
        label: `Create widget ${String(made)}`,
        onSelect: () => {
          setMade(made + 1);
        },
      },
    },
    current: open,
    lead: made > 0 ? <p>made {made}</p> : null,
    onOpenRow: (row) => {
      setOpen(row.key);
    },
    panel:
      open === undefined
        ? undefined
        : {
            label: `Widget ${open}`,
            content: <p>details</p>,
            onClose: () => {
              setOpen(undefined);
            },
          },
    unsaved: made > 0,
  };
}

const page = widgetPage('Widgets', useView);
const entry: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    pages: {
      widgets: {
        ...page,
        definition: {
          ...page.definition,
          commands: {
            primary: { id: 'old', label: 'Declared primary', onSelect: declared.onSelect },
            menu: [{ id: 'kept', label: 'Declared entry', onSelect: declared.onSelect }],
          },
        },
      },
    },
  }),
};

function mount() {
  const entries = [entry];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: NO_ROUTE,
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    session: startedOn(entries),
  };
  return render(
    <MenuHost>
      <PluginHost {...props} />
    </MenuHost>,
  );
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("what a list's hook answers beside its rows", () => {
  it('puts its commands in place of the declared ones, member by member, as the hook has them now', async () => {
    const user = userEvent.setup();
    mount();
    await user.click(await screen.findByRole('button', { name: 'Create widget 0' }));
    expect(screen.getByRole('button', { name: 'Create widget 1' })).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Declared primary' })).toBeNull();
    await user.click(screen.getByRole('button', { name: /More actions/u }));
    expect(screen.getByRole('menuitem', { name: 'Declared entry' })).toBeDefined();
  });

  it('opens the panel of a row that is pressed or entered, and marks that row as current', async () => {
    const user = userEvent.setup();
    mount();
    const cell = await screen.findByRole('cell', { name: 'beta' });
    await user.click(cell);
    expect(screen.getByRole('complementary', { name: 'Widget b' })).toBeDefined();
    expect(cell.closest('tr')!.getAttribute('aria-current')).toBe('true');
    within(screen.getByRole('complementary')).getByText('details');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('complementary')).toBeNull();
  });

  it('marks the tab as unsaved while the hook says so', async () => {
    const user = userEvent.setup();
    mount();
    await screen.findByRole('button', { name: 'Create widget 0' });
    expect(screen.queryByRole('tab', { name: /unsaved changes/u })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Create widget 0' }));
    expect(screen.getByText('made 1')).toBeDefined();
    expect(screen.getByRole('tab', { name: /unsaved changes/u })).toBeDefined();
  });
});
