import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { Activity } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { heldDrafts } from '../../core/drafts';
import type * as RegistryDirectory from '../../registryDirectory';
import { PluginRegistrySettings } from './PluginRegistrySettings';

vi.mock('../../registryDirectory', async (original) => ({
  ...(await original<typeof RegistryDirectory>()),
  readRegistryDirectory: async () => ({
    canStoreTokens: true,
    registries: [
      {
        id: 'mine',
        source: 'mine',
        name: 'Mine',
        url: 'https://plugins.example',
        publicKey: '',
        builtin: false,
        hasToken: false,
      },
    ],
  }),
}));

afterEach(cleanup);

describe('a plugin registry’s token', () => {
  // A kept page of Settings is hidden, not dropped: a secret that was typed on it does not wait there.
  it('is forgotten when its page is left', async () => {
    const client = new QueryClient();
    const page = (mode: 'visible' | 'hidden') => (
      <QueryClientProvider client={client}>
        <Activity mode={mode}>
          <PluginRegistrySettings level="h3" />
        </Activity>
      </QueryClientProvider>
    );
    const view = render(page('visible'));
    fireEvent.click(await screen.findByRole('button', { name: 'Set token' }));
    fireEvent.change(screen.getByLabelText(/Bearer token/, { selector: 'input' }), {
      target: { value: 'typed-secret' },
    });
    expect(heldDrafts().map((draft) => draft.title)).toEqual(['Token for Mine']);

    view.rerender(page('hidden'));
    await act(async () => undefined);
    view.rerender(page('visible'));
    await act(async () => undefined);

    expect(screen.queryByDisplayValue('typed-secret')).toBeNull();
    expect(screen.queryByLabelText(/Bearer token/, { selector: 'input' })).toBeNull();
    expect(heldDrafts()).toEqual([]);
  });
});
