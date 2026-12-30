import type { ReactNode } from 'react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { incompatibleFailure, readIncompatibility } from '../../plugins/loader/failure';
import type { RegistryClient } from './core/catalog';
import { createPluginsModel } from './core/model';
import {
  catalogEntry,
  harness,
  inventoryEntry,
  publishedRelease,
  registryFixture,
  settle,
} from './core/testing';
import { Detail, type DetailProps } from './Detail';
import { ExtensionFactsContext } from './extensionFacts';

/** The page without the plugin host: it says it has no extension authority. */
function Hostless({ children }: { readonly children: ReactNode }) {
  return <ExtensionFactsContext.Provider value={null}>{children}</ExtensionFactsContext.Provider>;
}

// What the pane draws while a part of it that is a chunk of its own has not arrived, and when it never does: both chunks here fail to load.

vi.mock('./OutdatedLane', () => {
  throw new Error('the chunk could not be loaded');
});
vi.mock('./ThemeRegistryGallery', () => {
  throw new Error('the chunk could not be loaded');
});

const stops: Array<() => void> = [];

afterEach(() => {
  for (const stop of stops.splice(0)) {
    stop();
  }
});

/** The pane of `id` over a real model of `berry`, which waits for `cedar`, and `cedar`. */
async function open(props: Pick<DetailProps, 'source' | 'published'> & { readonly id: string }) {
  const h = harness([
    inventoryEntry('berry', { phase: 'Failed' }),
    inventoryEntry('cedar', { phase: 'Failed' }),
  ]);
  const facts = readIncompatibility({
    pluginProtocol: 1,
    accepted: { oldest: 1, newest: 1 },
    waitsFor: 'cedar',
  });
  if (facts === undefined) {
    throw new Error("the host's facts were not read");
  }

  h.entries.set([
    { id: 'berry', name: 'berry', phase: 'failed', failure: incompatibleFailure(facts) },
  ]);
  const model = createPluginsModel(h.deps);
  stops.push(model.attach());
  await act(async () => {
    await settle();
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Detail model={model} onUninstall={() => undefined} {...props} />
    </QueryClientProvider>,
    { wrapper: Hostless },
  );
  await act(async () => {
    await settle();
  });
}

describe('a chunk of the pane that cannot be loaded', () => {
  it("leaves the plain lane of a plugin that waits, with the other's name", async () => {
    await open({ id: 'berry', source: 'installed' });

    const lane = document.querySelector('[data-pl-part="lane"]');
    expect(lane).toHaveTextContent('Berry waits for Cedar');
    expect(lane).toHaveTextContent('Waits for Cedar, which needs an update.');
    expect(screen.getByRole('tab', { name: 'Overview' })).toBeInTheDocument();
  });

  it("leaves a registry theme's page without its gallery", async () => {
    const client: RegistryClient = registryFixture({
      releases: async () => ({
        versions: [publishedRelease('1.0.0', { capabilities: ['themes'] })],
        effectiveChannel: 'stable',
        more: false,
      }),
      themePresentation: async () => null,
      themeImage: async () => '',
    });
    const entry = catalogEntry('palette', { capabilities: ['themes'] });
    await open({
      id: 'palette',
      source: 'registry',
      published: {
        entry,
        client,
        catalog: {
          entries: new Map([['palette', entry]]),
          loading: false,
          fetching: false,
          failed: false,
          reason: undefined,
          fetchedAt: 1,
          refresh: () => undefined,
        },
        onChoose: () => undefined,
      },
    });

    expect(await screen.findByRole('button', { name: 'Install 1.0.0' })).toBeInTheDocument();
    await act(async () => {
      await settle();
    });
    expect(screen.getByRole('tab', { name: 'Overview' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Palette' })).toBeInTheDocument();
  });
});
