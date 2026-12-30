import { timeText } from '@omniviewdev/kit';
import { Activity } from 'react';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { FieldState } from '../core/fields';
import { hostError } from '../../plugins/host/checks/testing';
import { heldDrafts } from '../core/drafts';
import { ChecksSettings } from './ChecksSettings';
import { checkOf, fakeChecksSettings } from './testing';

const AXE = readFileSync(
  createRequire(
    path.join(path.dirname(fileURLToPath(import.meta.url)), '../../../packages/kit/package.json'),
  ).resolve('axe-core/axe.min.js'),
  'utf8',
);

/** The ids of the rules of axe-core that `element` breaks. The colours are the probe's: jsdom paints nothing. */
async function axe(element: Element): Promise<readonly string[]> {
  if (!('axe' in window)) {
    window.eval(AXE);
  }

  const run = (
    window as unknown as {
      axe: {
        run: (
          context: Element,
          options: Record<string, unknown>,
        ) => Promise<{ violations: ReadonlyArray<{ id: string }> }>;
      };
    }
  ).axe.run;
  return (
    await run(element, {
      rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
    })
  ).violations.map(({ id }) => id);
}

// jsdom has no `showModal` or `close`, which a sheet uses.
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

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** The page's form as far as the Checks page reads it: whether background checks are on. */
const formOf = (background: boolean) => ({
  subscribe: () => () => undefined,
  field: () => ({ value: background, dirty: false, busy: false }) as unknown as FieldState,
});

async function open(host = fakeChecksSettings(), background = true) {
  const user = userEvent.setup();
  const view = render(<ChecksSettings level="h3" form={formOf(background)} api={host.api} />);
  await screen.findByRole('region', { name: 'Checks of the connection' });
  await waitFor(() => {
    expect(host.read.length).toBeGreaterThan(0);
  });
  await act(async () => undefined);
  return { host, user, view };
}

const rowOf = (title: string): HTMLElement =>
  within(screen.getByRole('region', { name: 'Checks of the connection' }))
    .getByText(title)
    .closest('tr') as HTMLElement;
const said = (name: string): string => screen.getByRole('list', { name }).textContent ?? '';

describe('the checks of a connection', () => {
  it('says what each check is and what it reads', async () => {
    const host = fakeChecksSettings();
    host.answers({ listed: { checks: [checkOf({ needs: ['body', 'metric'], clock: '1m' })] } });
    await open(host);

    const row = rowOf('Widget has failed').textContent;
    expect(row).toContain('warning');
    expect(row).toContain('stable');
    expect(row).toContain('group::v1::Widget');
    expect(row).toContain('body, metric');
    expect(row).toContain('every 1m');
    expect(host.read[0]).toBe(JSON.stringify({ plugin: 'fixture-plugin', connection: 'c-1' }));
  });

  it('draws every row state of a check', async () => {
    const host = fakeChecksSettings();
    const id = (name: string) => `fixture/${name}`;
    host.answers({
      listed: {
        checks: [
          checkOf({ id: id('on'), title: 'On check' }),
          checkOf({ id: id('off'), title: 'Off check', enabled: false }),
          checkOf({ id: id('stopped'), title: 'Stopped check' }),
          checkOf({ id: id('provider'), title: 'Other provider check', refusals: ['provider'] }),
          checkOf({ id: id('params'), title: 'Bad values check', refusals: ['params'] }),
          checkOf({ id: id('refused'), title: 'Refused check' }),
        ],
        notLoaded: [
          { check: id('broken'), field: 'when', message: 'does not compile' },
          { check: '', field: 'schema', message: 'unknown schema' },
        ],
      },
      coverage: {
        quarantines: [{ check: id('stopped'), cause: 'breaches', at: '2026-12-01T10:00:00Z' }],
        rows: [
          {
            type: 'group::v1::Widget',
            check: id('refused'),
            cleared: 0,
            unknown: {},
            skipped: 0,
            evidenceErrors: 0,
            quarantined: false,
            refused: ['facts.size'],
          },
        ],
      },
    });
    await open(host);

    const state = (title: string) => rowOf(title).querySelector('[data-check-state]')?.textContent;
    expect(state('On check')).toBe('On');
    expect(state('Off check')).toBe('Off');
    expect(state('Stopped check')).toBe('Stopped: it took too much');
    expect(state('Other provider check')).toBe('Does not run: it is for another provider');
    expect(state('Bad values check')).toBe(
      'Does not run: it does not accept the values set for it',
    );
    expect(state('Refused check')).toBe('Judges nothing of some types');
    expect(said('Not checked')).toContain(
      'fixture/refused judges no object of group::v1::Widget: facts.size',
    );
    expect(said('Not loaded')).toContain('fixture/broken: when: does not compile');
    expect(said('Not loaded')).toContain('A whole pack: schema: unknown schema');
  });

  it('says which checks of another plugin did not run, and whose each check is', async () => {
    const host = fakeChecksSettings();
    host.answers({
      listed: { checks: [checkOf({ by: 'acme' })] },
      coverage: {
        notRun: [
          { type: 'group::v1::Widget', check: 'acme/failed', plugin: 'acme', reason: 'not-asked' },
        ],
      },
    });
    await open(host);

    expect(rowOf('Widget has failed').textContent).toContain('from acme');
    expect(said('Not checked')).toContain(
      'acme/failed did not run on group::v1::Widget: the plugin does not ask to read the type',
    );
  });

  it('draws 512 checks without drawing 512 rows', async () => {
    // jsdom lays nothing out: the region is given the height a table of rows is drawn in.
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(360);
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(360);
    const host = fakeChecksSettings();
    host.answers({
      listed: {
        checks: Array.from({ length: 512 }, (_, i) =>
          checkOf({ id: `fixture/c${String(i)}`, title: `Check ${String(i)}` }),
        ),
      },
    });
    await open(host);

    const drawn = within(
      screen.getByRole('region', { name: 'Checks of the connection' }),
    ).getAllByRole('row').length;
    expect(drawn).toBeGreaterThan(1);
    expect(drawn).toBeLessThan(100);
  });
});

describe('why nothing is checked', () => {
  const notices = async (background: boolean, listed: { unreadable: boolean }, off: boolean) => {
    const host = fakeChecksSettings();
    host.answers({ listed, coverage: { off } });
    await open(host, background);
    const text = screen.getByTestId('checks-state').textContent ?? '';
    cleanup();
    return text;
  };

  it('reads differently for off, unreadable and background checks off', async () => {
    const off = await notices(true, { unreadable: false }, true);
    const unreadable = await notices(true, { unreadable: true }, true);
    const background = await notices(false, { unreadable: false }, true);

    expect(off).toContain('Checks are turned off for this connection.');
    expect(unreadable).toContain(
      'The check settings of this connection can’t be read, so no check runs on it.',
    );
    expect(background).toContain('Background checks are off, so nothing is checked.');
    expect(new Set([off, unreadable, background]).size).toBe(3);
  });

  it('offers to reset settings that cannot be read, and no switch', async () => {
    const host = fakeChecksSettings();
    host.answers({ listed: { unreadable: true }, coverage: { off: true } });
    const { user } = await open(host);

    expect(screen.queryByRole('switch', { name: 'Check this connection' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Reset settings' }));

    expect(host.runs).toEqual([
      {
        action: 'omniview/checks.reset_settings.v1',
        input: { plugin: 'fixture-plugin', connection: 'c-1' },
      },
    ]);
  });

  it('says each of the eight reasons a type is not checked in its own words', async () => {
    const reasons = [
      'waiting',
      'unsupported',
      'denied',
      'unavailable',
      'over-limit',
      'incomplete',
      'no-body',
      'withheld-labels',
    ];
    const host = fakeChecksSettings();
    host.answers({
      coverage: { types: reasons.map((reason) => ({ type: `type-${reason}`, reason })) },
    });
    await open(host);

    const items = within(screen.getByRole('list', { name: 'Not checked' }))
      .getAllByRole('listitem')
      .map((item) => item.textContent ?? '');
    expect(items).toHaveLength(reasons.length);
    expect(new Set(items.map((item) => item.slice(item.indexOf(' ') + 1))).size).toBe(
      reasons.length,
    );
    for (const item of items) {
      expect(item).toMatch(/^type-\S+: (Not checked|Only partly checked): /);
      expect(item).not.toContain('(');
    }
  });

  it('says what the engine could not judge, what is skipped or turned off and what a source keeps back', async () => {
    const host = fakeChecksSettings();
    host.answers({
      coverage: {
        stale: true,
        turnedOff: ['off-type'],
        skipped: [{ type: 'secret-type', checks: ['fixture/a', 'fixture/b'] }],
        rows: [
          {
            type: 'w',
            check: 'fixture/a',
            cleared: 1,
            unknown: { missing: 2, forbidden: 1 },
            skipped: 4,
            evidenceErrors: 0,
            quarantined: false,
            refused: [],
          },
        ],
        sources: [
          {
            check: 'fixture/a',
            binding: 'load',
            kind: 'metric',
            reason: 'no-provider',
            since: '2026-12-01T10:00:00Z',
          },
          {
            kind: 'metric',
            reason: 'not-connected',
            since: '2026-12-01T10:00:00Z',
            plugin: 'other',
            connection: 'p-1',
          },
        ],
      },
    });
    await open(host);

    const text = said('Not checked');
    expect(text).toContain('off-type: Not checked: every check of this type is turned off.');
    expect(text).toContain(
      'secret-type is sensitive. These checks do not judge it: fixture/a, fixture/b',
    );
    expect(text).toContain(
      'fixture/a cannot decide for 3 of w: a value it reads is missing (2), reading it is not allowed (1)',
    );
    expect(text).toContain(
      'fixture/a did not reach 4 of w in the last full check: it took too much',
    );
    expect(text).toContain(
      'fixture/a cannot read load (metric): the plugin of the connection serves no signals',
    );
    expect(text).toContain('A saved source is not connected: other p-1');
    expect(text).toContain('Some types were listed again and not checked since.');
  });

  it.each([
    [
      'a stopped check',
      {
        coverage: {
          quarantines: [
            { check: 'fixture/widget.failed', cause: 'breaches', at: '2026-12-01T10:00:00Z' },
          ],
        },
      },
    ],
    [
      'a check that was not loaded',
      {
        listed: { notLoaded: [{ check: 'fixture/x', field: 'when', message: 'does not compile' }] },
      },
    ],
    ['a check that cannot run here', { listed: { checks: [checkOf({ refusals: ['provider'] })] } }],
  ])('does not say that nothing was left out beside %s', async (_, answers) => {
    const host = fakeChecksSettings();
    host.answers(answers);
    await open(host);

    expect(screen.queryByText('The host reports nothing that was left out.')).toBeNull();
    expect(screen.getByText('Some checks did not run. Their state says why.')).toBeTruthy();
  });

  it('does not read an unread connection as covered', async () => {
    const host = fakeChecksSettings();
    host.answers({ coverage: { unread: 'waiting', passes: 0 } });
    await open(host);

    expect(screen.getByTestId('checks-state').textContent).toContain(
      'Not checked: what the connection holds is not read (waiting).',
    );
    expect(screen.queryByText('The host reports nothing that was left out.')).toBeNull();
  });
});

describe('a change', () => {
  it('asks the host and redraws only when the host has answered', async () => {
    const host = fakeChecksSettings();
    host.holdRuns();
    const { user } = await open(host);

    await user.click(screen.getByRole('switch', { name: 'Check this connection' }));
    expect(host.runs).toEqual([
      {
        action: 'omniview/checks.set_enabled.v1',
        input: { plugin: 'fixture-plugin', connection: 'c-1', enabled: false },
      },
    ]);
    expect(
      screen.getByRole('switch', { name: 'Check this connection' }).getAttribute('aria-checked'),
    ).toBe('true');

    host.answers({ coverage: { off: true } });
    await act(async () => {
      host.endRuns();
    });

    await waitFor(() => {
      expect(
        screen.getByRole('switch', { name: 'Check this connection' }).getAttribute('aria-checked'),
      ).toBe('false');
    });
  });

  it('changes nothing and says nothing when the person says no', async () => {
    const host = fakeChecksSettings();
    host.refuses(hostError('DECLINED', 'The action was declined.'));
    const { user } = await open(host);

    await user.click(screen.getByRole('switch', { name: 'Run Widget has failed' }));

    expect(host.runs).toEqual([
      {
        action: 'omniview/checks.set_enabled.v1',
        input: {
          plugin: 'fixture-plugin',
          connection: 'c-1',
          check: 'fixture/widget.failed',
          enabled: false,
        },
      },
    ]);
    expect(
      screen.getByRole('switch', { name: 'Run Widget has failed' }).getAttribute('aria-checked'),
    ).toBe('true');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('sends only the values that are not the default, from the check’s own form', async () => {
    const host = fakeChecksSettings();
    host.answers({
      listed: {
        checks: [
          checkOf({
            params: { limit: 3, reason: 'Stopped' },
            defaults: { limit: 3, reason: 'Stopped' },
            paramsSchema: {
              type: 'object',
              properties: { limit: { type: 'integer', minimum: 1 }, reason: { type: 'string' } },
              additionalProperties: false,
            },
          }),
        ],
      },
    });
    const { user } = await open(host);

    await user.click(screen.getByRole('button', { name: 'Change Widget has failed' }));
    const sheet = screen.getByRole('dialog');
    const limit = within(sheet).getByRole('spinbutton', { name: 'Limit' });
    await user.clear(limit);
    await user.type(limit, '0');
    await user.click(within(sheet).getByRole('button', { name: 'Save changes' }));
    expect(host.runs).toEqual([]);

    await user.clear(limit);
    await user.type(limit, '5');
    await user.click(within(sheet).getByRole('button', { name: 'Save changes' }));

    expect(host.runs).toEqual([
      {
        action: 'omniview/checks.set_params.v1',
        input: {
          plugin: 'fixture-plugin',
          connection: 'c-1',
          check: 'fixture/widget.failed',
          params: { limit: 5 },
          severity: '',
        },
      },
    ]);
  });

  // What a person changed of a check and has not saved is asked about before the window goes.
  it('holds a changed check as a draft, and not one that is as it opened', async () => {
    const host = fakeChecksSettings();
    host.answers({
      listed: {
        checks: [
          checkOf({
            params: { limit: 3 },
            defaults: { limit: 3 },
            paramsSchema: {
              type: 'object',
              properties: { limit: { type: 'integer', minimum: 1 } },
              additionalProperties: false,
            },
          }),
        ],
      },
    });
    const { user } = await open(host);
    const held = () => heldDrafts().map((draft) => draft.title);

    await user.click(screen.getByRole('button', { name: 'Change Widget has failed' }));
    expect(held()).toEqual([]);
    const limit = within(screen.getByRole('dialog')).getByRole('spinbutton', { name: 'Limit' });
    await user.clear(limit);
    await user.type(limit, '5');
    expect(held()).toEqual(['Widget has failed']);
    await user.clear(limit);
    await user.type(limit, '3');
    expect(held()).toEqual([]);
    await user.clear(limit);
    await user.type(limit, '5');
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    expect(held()).toEqual([]);
  });

  // Closing the Settings window hides it (`page.tsx`): the sheet and what was typed in it are there when it is shown again.
  it('keeps a changed check while its page is hidden', async () => {
    const host = fakeChecksSettings();
    host.answers({
      listed: {
        checks: [
          checkOf({
            params: { limit: 3 },
            defaults: { limit: 3 },
            paramsSchema: {
              type: 'object',
              properties: { limit: { type: 'integer', minimum: 1 } },
              additionalProperties: false,
            },
          }),
        ],
      },
    });
    const page = (mode: 'visible' | 'hidden') => (
      <Activity mode={mode}>
        <ChecksSettings level="h3" form={formOf(true)} api={host.api} />
      </Activity>
    );
    const view = render(page('visible'));
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Change Widget has failed' }));
    const limit = within(screen.getByRole('dialog')).getByRole('spinbutton', { name: 'Limit' });
    await user.clear(limit);
    await user.type(limit, '5');

    view.rerender(page('hidden'));
    await act(async () => undefined);
    view.rerender(page('visible'));
    await act(async () => undefined);

    expect(
      within(screen.getByRole('dialog')).getByRole('spinbutton', { name: 'Limit' }),
    ).toHaveValue('5');
    expect(heldDrafts().map((draft) => draft.title)).toEqual(['Widget has failed']);
  });

  it('shows the default and the bounds of a value, and a refusal says them', async () => {
    const host = fakeChecksSettings();
    host.answers({
      listed: {
        checks: [
          checkOf({
            params: { limit: 5, ratio: 1, floor: 2 },
            defaults: { limit: 3, ratio: 1 },
            paramsSchema: {
              type: 'object',
              properties: {
                limit: { type: 'integer', minimum: 1, maximum: 100, description: 'How many.' },
                ratio: { type: 'number', maximum: 2 },
                floor: { type: 'integer', minimum: 0 },
              },
            },
          }),
        ],
      },
    });
    const { user } = await open(host);
    await user.click(screen.getByRole('button', { name: 'Change Widget has failed' }));
    const sheet = screen.getByRole('dialog');

    expect(sheet.textContent).toContain('How many. A whole number from 1 to 100. Default: 3.');
    expect(sheet.textContent).toContain('A number, at most 2. Default: 1.');
    expect(sheet.textContent).toContain('A whole number, at least 0.');

    const limit = within(sheet).getByRole('spinbutton', { name: 'Limit' });
    await user.clear(limit);
    await user.type(limit, '101');
    await user.click(within(sheet).getByRole('button', { name: 'Save changes' }));

    expect(sheet.textContent).toContain(
      'This value was not accepted. A whole number from 1 to 100.',
    );
    expect(host.runs).toEqual([]);
  });

  it('saves nothing of a check whose values were not told', async () => {
    const host = fakeChecksSettings();
    host.answers({
      listed: {
        checks: [
          checkOf({
            defaults: { limit: 3 },
            paramsSchema: { type: 'object', properties: { limit: { type: 'integer' } } },
          }),
        ],
      },
    });
    const { user } = await open(host);

    await user.click(screen.getByRole('button', { name: 'Change Widget has failed' }));
    const save = within(screen.getByRole('dialog')).getByRole('button', { name: 'Save changes' });
    await user.click(save);

    expect(save.getAttribute('aria-disabled')).toBe('true');
    expect(host.runs).toEqual([]);
  });

  it('runs a stopped check again', async () => {
    const host = fakeChecksSettings();
    host.answers({
      coverage: {
        quarantines: [
          { check: 'fixture/widget.failed', cause: 'findings', at: '2026-12-01T10:00:00Z' },
        ],
      },
    });
    const { user } = await open(host);

    expect(said('Stopped checks')).toContain('fixture/widget.failed: it found too many things');
    await user.click(screen.getByRole('button', { name: 'Run again' }));

    expect(host.runs).toEqual([
      {
        action: 'omniview/checks.reenable.v1',
        input: { plugin: 'fixture-plugin', connection: 'c-1', check: 'fixture/widget.failed' },
      },
    ]);
  });
});

describe('suppressions', () => {
  const one = {
    id: 's-1',
    scope: 'check',
    check: 'fixture/widget.failed',
    reason: 'accepted-risk',
    note: 'known',
    author: 'person',
    created: '2026-12-01T10:00:00Z',
    expires: '2027-01-01T10:00:00Z',
  };

  it('lists each with its end, removes one and exports them all', async () => {
    const host = fakeChecksSettings();
    host.answers({
      suppressions: [one, { id: 's-2', scope: 'connection', created: '2026-12-01T10:00:00Z' }],
    });
    const { user } = await open(host);

    const list = said('Suppressions');
    expect(list).toContain('One check: fixture/widget.failed');
    expect(list).toContain('Accepted risk');
    expect(list).toContain('known');
    expect(list).toContain(`Until ${timeText(Date.parse(one.expires))}`);
    expect(list).toContain('Every finding on the connection');
    expect(list).toContain('Until you remove it');

    await user.click(screen.getByRole('button', { name: 'Remove suppression s-1' }));
    expect(host.runs).toEqual([
      {
        action: 'omniview/checks.unsuppress.v1',
        input: { plugin: 'fixture-plugin', connection: 'c-1', suppression: 's-1' },
      },
    ]);

    await user.click(screen.getByRole('button', { name: 'Export YAML' }));
    expect(host.saved).toEqual([{ name: 'suppressions-c-1.yaml', text: 'suppressions: []\n' }]);
  });

  it('names the object of what hides one object or one finding', async () => {
    const host = fakeChecksSettings();
    const object = {
      provider: 'fixture',
      type: 'group::v1::Widget',
      id: 'w-1',
      scope: [{ dimension: 'area', value: 'north' }],
    };
    const at = { created: '2026-12-01T10:00:00Z' };
    host.answers({
      suppressions: [
        { ...at, id: 's-1', scope: 'subject', object },
        {
          ...at,
          id: 's-2',
          scope: 'finding',
          finding: 'f-1',
          check: 'fixture/widget.failed',
          object,
        },
        { ...at, id: 's-3', scope: 'subject' },
        { ...at, id: 's-4', scope: 'finding', finding: 'f-4' },
      ],
    });
    await open(host);

    const list = said('Suppressions');
    expect(list).toContain('Every finding on group::v1::Widget w-1 (area north)');
    expect(list).toContain(
      'fixture/widget.failed on group::v1::Widget w-1 (area north), this finding only',
    );
    expect(list).toContain('Every finding on an object with no finding now');
    expect(list).toContain('One finding with no object now: f-4');
  });

  it('keeps the focus in the list after one is removed, and in the section after the last', async () => {
    const host = fakeChecksSettings();
    const two = [
      { id: 's-1', scope: 'connection', created: '2026-12-01T10:00:00Z' },
      { id: 's-2', scope: 'connection', created: '2026-12-01T10:00:00Z' },
    ];
    host.answers({ suppressions: two });
    const { user } = await open(host);
    const removed = async (id: string, left: typeof two): Promise<void> => {
      host.answers({ suppressions: left });
      await user.click(screen.getByRole('button', { name: `Remove suppression ${id}` }));
      await waitFor(() => {
        expect(screen.queryByRole('button', { name: `Remove suppression ${id}` })).toBeNull();
      });
    };

    await removed('s-1', two.slice(1));
    expect(document.activeElement?.getAttribute('aria-label')).toBe('Remove suppression s-2');

    await removed('s-2', []);
    expect(document.activeElement).toBe(screen.getByRole('group', { name: 'Suppressions' }));
  });

  it('says that a browser page is shown none, and offers no export', async () => {
    const host = fakeChecksSettings();
    host.answers({ suppressions: hostError('FORBIDDEN', 'The call is not allowed.') });
    await open(host);

    expect(screen.getByText('Suppressions are not shown to a browser page.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Export YAML' })).toBeNull();
  });
});

describe('the page', () => {
  it('shows another connection when it is chosen, with nothing of the one before', async () => {
    const host = fakeChecksSettings();
    const { user } = await open(host);
    host.answers({ listed: { checks: [checkOf({ title: 'South check' })] } });

    await user.click(screen.getByRole('combobox', { name: 'Connection' }));
    await user.click(screen.getByRole('option', { name: 'South (fixture-plugin)', hidden: true }));

    await screen.findByText('South check');
    expect(screen.queryByText('Widget has failed')).toBeNull();
    expect(host.read.at(-1)).toBe(JSON.stringify({ plugin: 'fixture-plugin', connection: 'c-2' }));
  });

  it('does not draw a late answer of the connection that was left', async () => {
    const host = fakeChecksSettings();
    const { user } = await open(host);
    const gates: Array<(title: string) => void> = [];
    Object.assign(host.api, {
      checks: async () => {
        const { promise, resolve } = Promise.withResolvers<string>();
        gates.push(resolve);
        return { checks: [checkOf({ title: await promise })], notLoaded: [], unreadable: false };
      },
    });

    await act(async () => {
      host.change();
    });
    await user.click(screen.getByRole('combobox', { name: 'Connection' }));
    await user.click(screen.getByRole('option', { name: 'South (fixture-plugin)', hidden: true }));
    await act(async () => {
      gates[0]('A late North check');
    });
    expect(screen.queryByText('A late North check')).toBeNull();

    await act(async () => {
      gates[1]('South check');
    });
    await screen.findByText('South check');
  });

  it('reads again when the host says findings changed, and stops when it goes', async () => {
    const host = fakeChecksSettings();
    const { view } = await open(host);
    host.answers({ listed: { checks: [checkOf({ title: 'Newer check' })] } });

    await act(async () => {
      host.change();
    });
    await screen.findByText('Newer check');

    view.unmount();
    expect(host.listeners.size).toBe(0);
  });

  it('says a read failed without the error’s own text, and reads again', async () => {
    const host = fakeChecksSettings();
    host.fails(new Error('secret-canary-91af'));
    const user = userEvent.setup();
    render(<ChecksSettings level="h3" form={formOf(true)} api={host.api} />);

    await screen.findByText('Couldn’t read the checks of this connection.');
    expect(document.body.innerHTML).not.toContain('secret-canary-91af');

    host.fails(undefined);
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await screen.findByText('Widget has failed');
  });

  it('breaks no rule of axe', async () => {
    const host = fakeChecksSettings();
    host.answers({
      coverage: {
        types: [{ type: 'w', reason: 'denied' }],
        quarantines: [
          { check: 'fixture/widget.failed', cause: 'findings', at: '2026-12-01T10:00:00Z' },
        ],
      },
      suppressions: [{ id: 's-1', scope: 'connection', created: '2026-12-01T10:00:00Z' }],
      listed: {
        notLoaded: [{ check: 'fixture/x', field: 'when', message: 'does not compile' }],
        checks: [
          checkOf({
            paramsSchema: { type: 'object', properties: { limit: { type: 'integer' } } },
            params: { limit: 1 },
            defaults: { limit: 1 },
          }),
        ],
      },
    });
    const { user, view } = await open(host);

    expect(await axe(view.container)).toEqual([]);
    await user.click(screen.getByRole('button', { name: 'Change Widget has failed' }));
    expect(await axe(screen.getByRole('dialog'))).toEqual([]);
  });
});
