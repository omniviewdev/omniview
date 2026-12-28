// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  bound,
  connection,
  createTwin,
  fakeConnections,
  filled,
  stored,
} from '../credentials-page/testing';
import { createDataSourcesPage } from './DataSourcesPage';
import { PASSED, source, tabStrip, world, type World } from './testing';
import type { Health } from './types';

// The Workbench layout and the switch: two arrangements of one page, over one state.

beforeAll(() => {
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
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 40; turn += 1) {
      await Promise.resolve();
    }
  });
};

const SAVED = [source('ds-1', 'Main'), source('ds-2', 'Second', 'metrics', 'https://b.example')];
const DENIED: Health = {
  pluginId: 'alpha',
  connection: 'default',
  datasource: 'ds-2',
  lastGood: 0,
  since: 1,
  class: 'denied',
  stopped: [],
  unansweredSince: 0,
};

async function open(over: World = {}) {
  const made = world({ saved: SAVED, ...over });
  const at = '2026-11-20T08:00:00.000Z';
  const twin = createTwin({
    ...filled(Date.UTC(2026, 9, 1)),
    plugins: [{ id: 'alpha', name: 'alpha', running: true }],
    credentials: {
      alpha: [
        stored({
          id: 'cr-a',
          label: 'api token',
          type: 'core.bearer/v1',
          created: at,
          updated: at,
        }),
      ],
    },
    bindings: { alpha: [bound('ds-1', 'token', 'cr-a'), bound('ds-2', 'token', 'cr-a')] },
    declarations: {
      alpha: {
        reason: '',
        maxLabelBytes: 64,
        types: [],
        slots: [
          { name: 'token', title: 'API access', description: '', accepts: ['core.bearer/v1'] },
        ],
      },
    },
  });
  const page = createDataSourcesPage({
    client: made.client,
    credentials: twin.client,
    limit: () => () => undefined,
  });
  const connections = fakeConnections([connection('beta', 'b-1', 'East')]);
  const view = render(
    <page.Page
      {...({
        connections: { store: connections.source },
        tabs: tabStrip().tabs,
      } as unknown as Parameters<typeof page.Page>[0])}
    />,
  );
  await flush();
  return { ...made, view };
}

const click = async (
  name: string | RegExp,
  scope: Pick<typeof screen, 'getByRole'> = screen,
  role: 'button' | 'radio' = 'button',
) => {
  // As a keyboard does: what is pressed has the focus.
  const pressed = scope.getByRole(role, { name });
  pressed.focus();
  fireEvent.click(pressed);
  await flush();
};

const to = async (layout: 'Cards' | 'Workbench') => {
  await click(layout, screen, 'radio');
};

const type = (label: RegExp, value: string) => {
  fireEvent.change(screen.getByRole('textbox', { name: label }), { target: { value } });
};

const list = () => screen.getByRole('toolbar', { name: 'Sources' });
const rows = () =>
  within(list())
    .getAllByRole('button')
    .map((row) => row.textContent);
const current = () =>
  within(list())
    .getAllByRole('button')
    .find((row) => row.getAttribute('aria-current') === 'true')?.textContent;
const commands = () =>
  ['Add source', 'Refresh'].filter((name) => screen.queryByRole('button', { name }) !== null);

describe('the Workbench', () => {
  it('lists what needs a person first, beside the first of it, and changes what is beside at a press', async () => {
    await open({ health: [DENIED] });
    expect(screen.queryByRole('toolbar', { name: 'Sources' })).toBeNull();
    await to('Workbench');
    expect(rows()).toEqual(['SecondSign-in refused', 'MainNot read yet', 'Beta1 connection']);
    expect(current()).toBe('SecondSign-in refused');
    expect(screen.getByRole('region', { name: 'Second' })).toBeTruthy();
    await click(/^Main/, within(list()));
    expect(current()).toBe('MainNot read yet');
    expect(screen.getByRole('region', { name: 'Main' })).toBeTruthy();
    // The same commands as Cards, and the switch with them.
    expect(commands()).toEqual(['Add source', 'Refresh']);
    // Nothing to go back to where the list is beside.
    expect(screen.queryByRole('button', { name: 'Sources' })).toBeNull();
  });

  it('keeps the source that is open through the switch, both ways, with the focus on the switch', async () => {
    await open();
    await click('Second');
    await to('Workbench');
    expect(current()).toBe('SecondNot read yet');
    expect(document.activeElement).toBe(screen.getByRole('radio', { name: 'Workbench' }));
    await to('Cards');
    expect(screen.getByRole('region', { name: 'Second' })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByRole('radio', { name: 'Cards' }));
  });

  it('keeps the address, the step, the sign-in and a running test through the switch in the middle of adding', async () => {
    let answer: () => void = () => undefined;
    const { client } = await open({
      tried: async () =>
        new Promise((resolve) => {
          answer = () => {
            resolve(PASSED);
          };
        }),
    });
    await click('Metrics server');
    type(/^Address/, 'https://metrics.example');
    fireEvent.change(screen.getByRole('combobox', { name: /Sign in with/ }), {
      target: { value: 'saved:cr-a' },
    });
    await to('Workbench');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /^Address/ }).value).toBe(
      'https://metrics.example',
    );
    expect(screen.getByRole<HTMLSelectElement>('combobox', { name: /Sign in with/ }).value).toBe(
      'saved:cr-a',
    );
    expect(current()).toBe('Metrics serverNot saved yet');
    expect(commands()).toEqual([]);
    await click('Test');
    await to('Cards');
    expect(screen.getByRole('heading', { level: 2 }).textContent).toBe('Testing Metrics server');
    await to('Workbench');
    await act(async () => {
      answer();
    });
    await flush();
    expect(screen.getByRole('region', { name: 'Test' }).textContent).toContain(
      'Metrics server works',
    );
    expect(client.trySource).toHaveBeenCalledTimes(1);
  });

  it('closes each step of adding as it is done, with a way to change it, and saves at the last', async () => {
    const { client } = await open();
    await to('Workbench');
    await click('Add source');
    await click('Metrics server');
    await click('Next');
    type(/^Address/, 'https://metrics.example');
    await click('Test');
    const part = (name: string) => screen.getByRole('region', { name });
    expect(part('Choose a type').textContent).toBe('Choose a typeMetrics serverChange');
    expect(part('Address and sign-in').textContent).toBe(
      'Address and sign-inmetrics.exampleChange',
    );
    await click('Next');
    expect(part('Test').textContent).toBe('TestPassedChange');
    await click('Save source');
    expect(client.setUp).toHaveBeenCalledTimes(1);
    // The only connection there is was ticked, so the source that was made says who reads it.
    expect(current()).toBe('Metrics serverEast');
    expect(document.activeElement?.textContent).toBe('Metrics serverEast');
  });

  it('marks changes that are not saved in both layouts, and keeps them while another source is looked at', async () => {
    await open();
    await to('Workbench');
    await click(/^Main/, within(list()));
    await click('Edit');
    type(/^Name/, 'Renamed');
    expect(current()).toBe('MainChanges not saved');
    await click(/^Second/, within(list()));
    expect(rows()[0]).toBe('MainChanges not saved');
    await to('Cards');
    await click('Sources');
    expect(screen.getByRole('button', { name: 'Main' }).textContent).toContain('Changes not saved');
    await click('Main');
    expect(screen.getByRole<HTMLInputElement>('textbox', { name: /^Name/ }).value).toBe('Renamed');
  });

  it('is one column where it is narrow, the list or what was chosen, with the way back', async () => {
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 640,
      height: 800,
      top: 0,
      left: 0,
      right: 640,
      bottom: 800,
      x: 0,
      y: 0,
      toJSON: () => ({}),
    });
    await open();
    await to('Workbench');
    expect(list()).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Main' })).toBeNull();
    await click(/^Main/, within(list()));
    expect(screen.queryByRole('toolbar', { name: 'Sources' })).toBeNull();
    expect(screen.getByRole('region', { name: 'Main' })).toBeTruthy();
    await click('Sources');
    expect(document.activeElement?.textContent).toBe('MainNot read yet');
  });

  it('keeps how far a source was scrolled through the switch', async () => {
    await open();
    const offsets = new WeakMap<Element, number>();
    vi.spyOn(Element.prototype, 'scrollTop', 'get').mockImplementation(function read(
      this: Element,
    ) {
      return offsets.get(this) ?? 0;
    });
    vi.spyOn(Element.prototype, 'scrollTop', 'set').mockImplementation(function write(
      this: Element,
      to: number,
    ) {
      offsets.set(this, to);
    });
    await click('Main');
    const scroller = () =>
      screen.getByRole('region', { name: 'Main' }).closest<HTMLElement>('[data-kept-scroll]')!;
    scroller().scrollTop = 240;
    fireEvent.scroll(scroller());
    await to('Workbench');
    expect(scroller().scrollTop).toBe(240);
  });

  it('says that a question is open while one is, and that a source whose test was refused was not tested', async () => {
    let refuse: () => void = () => undefined;
    const { client, asks } = await open({
      tried: async () =>
        new Promise((_, reject) => {
          refuse = () => {
            reject(
              new Error(
                JSON.stringify({
                  type: 'about:blank',
                  code: 'FORBIDDEN',
                  title: 'Forbidden',
                  status: 403,
                  detail: 'The change was not confirmed.',
                }),
              ),
            );
          };
        }),
    });
    await click('Metrics server');
    type(/^Address/, 'https://metrics.example');
    await click('Test');
    const waiting = () => screen.queryByText('Waiting for approval…');
    // A test that asks nothing says nothing of a question.
    expect(waiting()).toBeNull();
    const steps = () => screen.getByRole('list', { name: 'Test' }).textContent;
    expect(steps()).toContain('Checking');
    await act(async () => {
      asks(true);
    });
    // Said by the title, over the page and not in its column, so that nothing moves when it comes and goes; and nothing is said to be checked before a yes.
    expect(waiting()?.closest('[data-page-top]')?.querySelector('h1')?.textContent).toBe(
      'Data sources',
    );
    expect(steps()).toContain('Waiting for approval');
    expect(steps()).not.toContain('Checking');
    await act(async () => {
      asks(false);
      refuse();
    });
    await flush();
    expect(waiting()).toBeNull();
    expect(screen.getByRole('heading', { level: 2, name: /.*/ }).textContent).toBe(
      'Metrics server was not tested',
    );
    expect(screen.getByText('The change was not confirmed.')).toBeTruthy();
    expect(screen.queryByText(/did not pass/)).toBeNull();
    expect(client.trySource).toHaveBeenCalledTimes(1);
  });

  it("says nothing of a question that another window's change asks", async () => {
    const { asks } = await open();
    await act(async () => {
      asks(true);
    });
    expect(screen.queryByText('Waiting for approval…')).toBeNull();
  });

  it('withdraws the question of a save with Cancel, and says no error of it', async () => {
    let given: AbortSignal | undefined;
    const { client, asks } = await open({
      setUp: async (_datasource, signal) =>
        new Promise((_, reject) => {
          given = signal;
          signal?.addEventListener('abort', () => {
            reject(new Error('cancelled'));
          });
        }),
    });
    await click('Metrics server');
    type(/^Address/, 'https://metrics.example');
    await click('Test');
    await click('Next');
    await click('Save source');
    const cancel = () => screen.getByRole('button', { name: 'Cancel' });
    // What is saved after a yes is not stopped half way.
    expect(cancel().getAttribute('aria-disabled')).toBe('true');
    await act(async () => {
      asks(true);
    });
    const read = vi.spyOn(client, 'list');
    await click('Cancel');
    await flush();
    // A yes may have been given as Cancel was pressed: what was saved is read, not supposed.
    expect(read).toHaveBeenCalled();
    expect(given?.aborted).toBe(true);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(client.setUp).toHaveBeenCalledTimes(1);
  });

  it('trims the spaces that an address was pasted with', async () => {
    const { client } = await open();
    await click('Metrics server');
    type(/^Address/, '  https://metrics.example \n');
    await click('Test');
    expect(client.trySource.mock.calls[0]?.[1].settings).toEqual([
      { name: 'url', value: 'https://metrics.example' },
    ]);
  });
});
