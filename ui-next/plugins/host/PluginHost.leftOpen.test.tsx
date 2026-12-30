import { panelSwitch } from '../../shell/panel/testing';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import type { LeftOpenApi } from './leftopen/model';
import { createActivityFeed } from '../../shell/panel/activity';
import { acme } from '../testing';
import { PluginHost } from './PluginHost';
import { NO_ROUTE } from './pages/route';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

// The host answers what was left open to its own windows alone, and refuses a page in a browser each time it asks.
it.each([
  ['asks for what was left open in a window of the host', true],
  ['asks for no list of what was left open in a page of a browser', false],
])('%s', async (_, native) => {
  if (native) {
    vi.stubGlobal('webkit', { messageHandlers: { external: { postMessage: vi.fn() } } });
  }

  const list = vi.fn<LeftOpenApi['list']>(async () => ({
    entries: [],
    dropped: 0,
    unsaved: false,
  }));
  const plugins = [
    { id: 'acme', name: 'Acme plugin', phase: 'ready' as const, contribution: acme() },
  ];
  const control = createActivityFeed({
    cancel: async () => undefined,
    markRead: async () => undefined,
    clear: async () => undefined,
    restore: async () => undefined,
  });
  control.push([]);
  render(
    <PluginHost
      plugins={{ getSnapshot: () => plugins, subscribe: () => () => undefined }}
      inventory="ready"
      link={NO_ROUTE}
      onRetry={() => undefined}
      onRetryInventory={() => undefined}
      panel={createPanelStore()}
      activity={control.feed}
      leftOpen={{ list, dismiss: async () => undefined, subscribe: () => () => undefined }}
    />,
  );
  const user = userEvent.setup();
  await user.click(panelSwitch());
  await user.click(screen.getByRole('tab', { name: /^Activity/ }));
  // The tool is drawn: only now does its silence say anything.
  await screen.findByText('No activity');
  if (native) {
    // The list is asked for by an effect of the drawn tool, which can run after its words are on screen.
    await waitFor(() => {
      expect(list).toHaveBeenCalled();
    });
  } else {
    expect(list).not.toHaveBeenCalled();
  }
});
