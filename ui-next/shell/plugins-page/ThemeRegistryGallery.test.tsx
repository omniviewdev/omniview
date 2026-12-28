import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ThemeRegistryGallery } from './ThemeRegistryGallery';
import { catalogEntry, publishedRelease } from './core/testing';

const variant = {
  id: 'night',
  name: 'Night',
  scheme: 'dark',
  contrast: 'normal',
  swatches: null,
  warnings: 0,
  preview_sha256: 'b'.repeat(64),
} as const;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it('does not infer a passing contrast result from a registry warning count', async () => {
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      observe = vi.fn();
      disconnect = vi.fn();
    },
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ThemeRegistryGallery
        plugin={catalogEntry('palette')}
        release={publishedRelease('1.0.0')}
        read={async () => ({
          families: [
            {
              id: 'ice',
              name: 'Ice',
              contract: 3,
              variants: [
                variant,
                { ...variant, id: 'day', name: 'Day', scheme: 'light', warnings: 1 },
              ],
            },
          ],
        })}
        image={async () => ''}
      />
    </QueryClientProvider>,
  );

  const night = within((await screen.findByRole('heading', { name: 'Night' })).closest('li')!);
  const day = within(screen.getByRole('heading', { name: 'Day' }).closest('li')!);
  expect(night.getByText('Contrast result not provided')).toBeVisible();
  expect(night.queryByText(/accessibility warning/)).not.toBeInTheDocument();
  expect(day.getByText('Contrast result not provided')).toBeVisible();
  expect(day.getByText('Registry reports 1 accessibility warning')).toBeVisible();
  expect(screen.queryByText(/contrast passed/i)).not.toBeInTheDocument();
});
