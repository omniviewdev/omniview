import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { paintTheme } from '../ui-next/consent/theme';
import { ConsentPage } from './ConsentPage';

const root = document.documentElement;
const request = {
  id: 'r',
  title: 'Restart web?',
  message: '',
  effect: 'write',
  sessionID: 's',
  credentialID: '',
  mcpName: '',
  pluginName: '',
  connectionName: '',
  argumentsJSON: '{}',
  incarnation: '',
  kind: 'window',
  providerDeclared: true,
  stage: 'exact',
  target: {
    Provider: 'p',
    Connection: 'c',
    ResourceType: 't',
    Object: 'web',
    Action: 'restart',
    Scope: null,
  },
};

function prefer(...queries: readonly string[]) {
  vi.spyOn(window, 'matchMedia').mockImplementation((media) =>
    Object.assign(new EventTarget(), {
      media,
      matches: queries.some((query) => media.includes(query)),
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
    }),
  );
}

async function shown(theme: unknown) {
  root.setAttribute('data-ov-theme', 'void');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) =>
      path.endsWith('/request')
        ? Response.json({ request, challenge: 'c', theme })
        : new Response(null, { status: 204 }),
    ),
  );
  render(<ConsentPage Confirm={ActionConfirm} onTheme={paintTheme} />);
  await screen.findByRole('button', { name: 'Cancel' });
  const id = root.getAttribute('data-ov-theme');
  cleanup();
  return id;
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  root.removeAttribute('data-ov-theme');
});

it('draws the question in the theme of the app', async () => {
  prefer();
  expect(await shown({ fixed: 'light' })).toBe('light');
  expect(await shown({ fixed: 'solarized-dark' })).toBe('solarized-dark');
  // The app follows the system: so does its question.
  const system = { dark: 'carbon', light: 'solarized-light' };
  expect(await shown(system)).toBe('solarized-light');
  prefer('prefers-color-scheme: dark');
  expect(await shown(system)).toBe('carbon');
  expect(await shown({ fixed: 'light' })).toBe('light');
  prefer('prefers-contrast: more');
  expect(await shown(system)).toBe('high-contrast-light');
});

it('still asks when the host names no theme it knows', async () => {
  prefer();
  for (const theme of [undefined, null, 'light', {}, { fixed: 'plugin:x/y/z' }, { fixed: 1 }]) {
    expect(await shown(theme)).toBe('void');
  }
});
