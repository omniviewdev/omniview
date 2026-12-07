import { MenuHost } from '@omniviewdev/kit';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { App } from './App';

// The whole screen, with the page of parts under the controls drawn for real, but with one part on it: the page takes `?part=<Name>` to show only that part (its probes use it). The page of every part is
// 31,000 elements, in which every lookup is dear, and on a slow runner these tests ran at their 5 s; `PartsPage.test.tsx` draws the whole page once and holds it to what it claims (every example captioned,
// nothing written on the document root). The tests that are only about the controls and the theme engine are in `App.appearance.test.tsx` (docs/ui-next/status/FM2a-fix.md).

const root = document.documentElement;
const renderApp = () => {
  window.history.replaceState(null, '', '/?part=Button');
  return render(<MenuHost><App /></MenuHost>);
};

afterEach(() => {
  cleanup();
  window.history.replaceState(null, '', '/');
});

describe('ui-next App', () => {
  it('renders the single ui-next screen', () => {
    renderApp();

    expect(screen.getByRole('heading', { level: 1, name: 'Omniview ui-next' })).toBeInTheDocument();
  });

  it('draws its three controls with the kit Button and shows the parts examples under them', () => {
    renderApp();

    for (const name of ['Next theme', 'Next density', 'Next text size']) {
      expect(screen.getByRole('button', { name })).toHaveProperty('dataset.ovVariant', 'secondary');
    }

    expect(screen.getByRole('heading', { level: 2, name: 'Parts' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 3, name: 'Button' })).toBeInTheDocument();
  });

  it('never writes a style or a custom property on the document root', async () => {
    const user = userEvent.setup();
    renderApp();
    // The shared test setup paints color-scheme on <html> before any test; what must hold is that the screen adds nothing.
    const before = root.getAttribute('style');
    for (const name of ['Next theme', 'Next density', 'Next text size']) {
      await user.click(screen.getByRole('button', { name }));
      expect(root.getAttribute('style')).toBe(before);
      expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
    }
  });
});
