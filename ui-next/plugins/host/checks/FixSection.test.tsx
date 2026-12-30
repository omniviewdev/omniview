import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ChangeOp } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/plugin-sdk/pkg/action/models';
import type { FixRun } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import { offerReasonWords } from '../../../shell/checks/words';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';
import { FindingDetail } from './FindingDetail';
import { explanationOf, fakeFindingService, hostError, offerOf } from './testing';

// The fixes of a finding in its sheet, over a host that offers, previews and runs what the test says.

// jsdom has no modal dialog.
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.open = true;
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const AXE = readFileSync(
  createRequire(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../packages/kit/package.json',
    ),
  ).resolve('axe-core/axe.min.js'),
  'utf8',
);

type Axe = {
  readonly run: (
    context: Element,
    options: Record<string, unknown>,
  ) => Promise<{ readonly violations: ReadonlyArray<{ readonly id: string }> }>;
};

async function violationsOf(element: Element): Promise<string[]> {
  if (!('axe' in window)) {
    new Function(AXE).call(window);
  }

  // What axe-core puts on the window, which has no type of its own here.
  const axe = Reflect.get(window, 'axe') as Axe;
  const { violations } = await axe.run(element, {
    rules: { 'color-contrast': { enabled: false } },
  });
  return violations.map((one) => one.id);
}

const WHERE = { plugin: 'alpha', connection: 'c-1', id: 'f-1' };
const fixed = (over: Parameters<typeof explanationOf>[0] = {}) =>
  explanationOf({ ...over, finding: { fixes: ['scale'], ...over.finding } });

function mount(findings = fakeFindingService(fixed())) {
  const service = fakeProblemsService(findings);
  const problems = createHostProblems(
    service.api,
    () => 'Alpha Cloud',
    () => 'north',
  );
  problems.attach();
  render(
    <FindingDetail
      host={problems}
      finding={WHERE}
      open={() => undefined}
      close={() => undefined}
    />,
  );
  return { findings, user: userEvent.setup() };
}

const section = async (): Promise<HTMLElement> =>
  (await screen.findByRole('heading', { name: 'Fixes' })).parentElement!;
const inSheet = (name: string | RegExp) =>
  within(screen.getByRole('dialog')).queryByRole('button', { name });
/** How far the writes of several are, in words that stand on the page: a busy button shows its ring and not its label. */
const progress = (words: string) =>
  within(screen.getByRole('dialog')).getByText(words).closest('button');
const named = (name: string) =>
  findingsCalls.filter(([call]) => call === name).map(([, input]) => input);
let findingsCalls: ReadonlyArray<readonly [string, unknown]> = [];

describe('what is offered', () => {
  it('says of each fix what it does, whether it can be undone, and why it cannot be run', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({
      state: 'fires',
      fixes: [
        offerOf(),
        offerOf({
          id: 'drop',
          title: 'Delete the widget',
          effect: 'destructive',
          rollback: 'none',
          rollbackReason: 'A deleted widget is gone.',
          offer: '',
          reason: 'withheld',
          detail: 'It reads a value that may be a secret.',
        }),
        offerOf({
          id: 'hand',
          title: 'Add a replica by hand',
          kind: 'manual',
          effect: '',
          rollback: '',
          offer: '',
          verifySeconds: 0,
        }),
      ],
    });
    mount(findings);
    const fixes = await section();

    expect(await within(fixes).findByText('Set one replica')).toBeInTheDocument();
    expect(fixes).toHaveTextContent('Writes to the object. Can be rolled back.');
    expect(fixes).toHaveTextContent(
      'Destroys something. Cannot be rolled back. The check says: A deleted widget is gone.',
    );
    expect(fixes).toHaveTextContent('Not offered. It reads a value that may be a secret.');
    expect(fixes).toHaveTextContent('Add a replica by hand');
    expect(fixes).toHaveTextContent('To be done by hand.');
    expect(within(fixes).getAllByRole('button', { name: /^Preview/ })).toHaveLength(1);
    expect(
      within(fixes).getByRole('button', { name: 'Preview set one replica' }),
    ).toBeInTheDocument();
  });

  it.each([
    ['not-firing', 'The check does not fire on the object now.'],
    ['action-missing', 'The object has no action for this fix.'],
    ['unsupported', 'This host does not run this kind of fix.'],
    ['no-preview', 'What it would change cannot be previewed for this object.'],
    ['params', 'Its values cannot be made for this object.'],
    ['running', 'A run of this finding is under way.'],
    ['unavailable', 'The actions of the object could not be read now.'],
    ['unpinned', 'Its plugin cannot hold the write to what was previewed.'],
  ])('words the reason %s', async (reason, words) => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: '', reason })] });
    mount(findings);

    expect(await within(await section()).findByText(words)).toBeInTheDocument();
    expect(inSheet(/^Preview/)).toBeNull();
  });

  it.each([
    ['unproven', 'off', "Whether the finding still holds can't be told: checks are turned off."],
    [
      'unproven',
      'denied',
      "Whether the finding still holds can't be told: access to its type was refused.",
    ],
    ['clear', '', 'The check does not fire on the object now.'],
    ['gone', '', 'The object is gone.'],
  ])('says, of a finding the host judges %s (%s), only that', async (state, unproven, words) => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state, unproven, fixes: [] });
    mount(findings);
    const fixes = await section();

    expect(await within(fixes).findByText(words)).toBeInTheDocument();
    expect(fixes.textContent).not.toMatch(/cleared|fixed/i);
  });

  it('asks for no fix of a finding whose check declares none', async () => {
    const { findings } = mount(fakeFindingService(explanationOf()));
    await screen.findByRole('heading', { name: 'Evidence' });

    expect(findings.calls).toEqual([]);
    expect(screen.queryByRole('heading', { name: 'Fixes' })).toBeNull();
  });

  it("says the host's words when the fixes cannot be read, keeps the rest of the sheet, and reads again", async () => {
    const findings = fakeFindingService(fixed());
    findings.offers(hostError('RESOURCE_LIMIT', 'There are too many runs or requests. Try again.'));
    const { user } = mount(findings);
    const fixes = await section();

    expect(await within(fixes).findByText(/too many runs or requests/)).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Evidence' })).toBeInTheDocument();
    findings.offers({ state: 'fires', fixes: [offerOf()] });
    await user.click(within(fixes).getByRole('button', { name: 'Retry' }));

    expect(await within(fixes).findByText('Set one replica')).toBeInTheDocument();
  });

  it('says that a window that may not ask cannot apply fixes', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers(hostError('FORBIDDEN', 'The call is not allowed.'));
    mount(findings);

    expect(
      await within(await section()).findByText("Fixes can't be applied from this window."),
    ).toBeInTheDocument();
  });
});

async function previewed(findings = fakeFindingService(fixed())) {
  const mounted = mount(findings);
  findingsCalls = findings.calls;
  await mounted.user.click(await screen.findByRole('button', { name: 'Preview set one replica' }));
  await screen.findByRole('region', { name: 'Preview' });
  return mounted;
}

describe('a manual fix', () => {
  it('shows the steps of its check', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({
      state: 'fires',
      fixes: [
        offerOf({
          id: 'hand',
          title: 'Add a replica by hand',
          kind: 'manual',
          offer: '',
          steps: '1. Add a replica.',
        }),
      ],
    });
    mount(findings);

    const steps = await within(await section()).findByRole('region', {
      name: 'Steps of Add a replica by hand',
    });
    await waitFor(() => {
      expect(steps).toHaveTextContent('Add a replica.');
    });
  });
});

describe('a fix of every finding of the check', () => {
  it('is offered where more than one fires, names the ids alone, and says how many one question takes', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({
      state: 'fires',
      fixes: [
        offerOf({ several: 3, firing: 3 }),
        offerOf({ id: 'drain', title: 'Drain', several: 64, firing: 80 }),
        offerOf({ id: 'one', title: 'Only here' }),
      ],
    });
    const { user } = mount(findings);
    findingsCalls = findings.calls;
    await section();

    expect(inSheet('Fix 64 of 80')).toBeInTheDocument();
    expect(screen.queryAllByRole('button', { name: /^Fix / })).toHaveLength(2);
    await user.click(inSheet('Fix all 3')!);
    expect(named('applyFixAll')).toEqual([{ ...WHERE, fix: 'scale', token: expect.any(String) }]);
  });

  it('says which write is under way, and stops the press by its token', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [offerOf({ several: 3, firing: 3 })] });
    const done = findings.holdsAll();
    const { user } = mount(findings);
    findingsCalls = findings.calls;
    await section();
    await user.click(inSheet('Fix all 3')!);
    act(() => {
      findings.writes(2, 3);
    });

    expect(progress('Fixing 2 of 3')).toBeNull();
    await user.click(inSheet('Stop')!);
    const [pressed] = named('applyFixAll') as ReadonlyArray<{ token: string }>;
    expect(named('stopFixAll')).toEqual([{ plugin: WHERE.plugin, token: pressed.token }]);
    act(() => {
      done();
    });
    await waitFor(() => {
      expect(inSheet('Stop')).toBeNull();
    });
  });

  it('says after the run what became of the findings', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [offerOf({ several: 3, firing: 3 })] });
    findings.appliesAll({ record: 'batch-1', message: '2 fixed, 1 left out.' });
    const { user } = mount(findings);
    await section();
    await user.click(inSheet('Fix all 3')!);
    expect(
      await within(screen.getByRole('dialog')).findByText('2 fixed, 1 left out.'),
    ).toBeVisible();
    // The finding that was looked at is fixed and clears: what became of the others still stands.
    act(() => {
      findings.holds(fixed({ finding: cleared }));
    });
    await screen.findByText('The finding cleared.');
    expect(screen.getByText('2 fixed, 1 left out.')).toBeInTheDocument();
  });

  it.each([
    [true, 'success'],
    [undefined, 'warning'],
  ])('warns only where something was not fixed: done %s', async (done, tone) => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [offerOf({ several: 3, firing: 3 })] });
    findings.appliesAll({
      record: 'batch-1',
      message: '3 fixed.',
      ...(done === undefined ? {} : { done }),
    });
    const { user } = mount(findings);
    await section();
    await user.click(inSheet('Fix all 3')!);

    const said = await within(screen.getByRole('dialog')).findByText('3 fixed.');
    expect(said.closest('[data-ov-part="notice"]')).toHaveAttribute('data-ov-tone', tone);
  });

  it('keeps its progress and Stop while the finding reads as running, not firing or cleared', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [offerOf({ several: 3, firing: 3 })] });
    const done = findings.holdsAll();
    const { user } = mount(findings);
    findingsCalls = findings.calls;
    await section();
    await user.click(inSheet('Fix all 3')!);

    findings.offers({ state: 'fires', fixes: [offerOf({ offer: '', reason: 'running' })] });
    findings.says();
    await screen.findByText(offerReasonWords('running', undefined));
    act(() => {
      findings.writes(1, 3);
    });
    expect(progress('Fixing 1 of 3')).toBeNull();
    findings.offers({ state: 'clear', fixes: [] });
    findings.says();
    await screen.findByText('The check does not fire on the object now.');
    act(() => {
      findings.writes(2, 3);
    });

    expect(progress('Fixing 2 of 3')).toBeNull();
    await user.click(inSheet('Stop')!);
    expect(named('stopFixAll')).toHaveLength(1);
    act(() => {
      done();
    });
    await waitFor(() => {
      expect(inSheet('Stop')).toBeNull();
    });
  });

  it('says why where the host asked nothing, and is not offered for a fix that cannot run', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [offerOf({ several: 2, firing: 2 })] });
    findings.appliesAll({ message: 'Nothing can be fixed now.' });
    const { user } = mount(findings);
    await section();
    await user.click(inSheet('Fix all 2')!);

    expect(
      await within(await section()).findByText('Nothing can be fixed now.'),
    ).toBeInTheDocument();
    expect(screen.getAllByText('Nothing can be fixed now.')).toHaveLength(1);
    findings.offers({
      state: 'fires',
      fixes: [offerOf({ several: 2, firing: 2, offer: '', reason: 'running' })],
    });
    findings.says();
    await waitFor(() => {
      expect(inSheet('Fix all 2')).toBeNull();
    });
  });
});

describe('a preview and its apply', () => {
  it('shows the changes, warnings and blockers as text, and applies nothing that is blocked', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews({
      fix: offerOf(),
      changes: [{ op: ChangeOp.ChangeAdd, path: '/a', after: '<b>x</b>' }],
      warnings: ['Rolls <i>all</i>'],
      blockers: ['Quota'],
      opens: [],
    });
    const { user } = await previewed(findings);
    const result = screen.getByRole('region', { name: 'Preview' });

    expect(result).toHaveTextContent('<b>x</b>');
    expect(result).toHaveTextContent('Rolls <i>all</i>');
    expect(result).toHaveTextContent('Quota');
    expect(result.querySelector('b, i')).toBeNull();
    expect(inSheet('Apply Set one replica')).toHaveAttribute('aria-disabled', 'true');
    await user.click(inSheet('Apply Set one replica')!);
    expect(named('applyFix')).toEqual([]);
  });

  it('says what the host projects of the change, and nothing where it projects nothing', async () => {
    const answered = { fix: offerOf(), changes: [], warnings: [], blockers: [] };
    const findings = fakeFindingService(fixed());
    findings.previews({ ...answered, projected: 'clears', opens: ['Too <b>few</b>', 'Too many'] });
    const { user } = await previewed(findings);
    const fixes = await section();

    expect(fixes).toHaveTextContent('Projected to clear');
    expect(fixes).toHaveTextContent('Would open: Too <b>few</b>, Too many');
    expect(fixes.querySelector('b')).toBeNull();

    findings.previews({ ...answered, projected: 'still-fires', opens: [] });
    await user.click(inSheet('Preview set one replica')!);
    await waitFor(() => {
      expect(fixes).toHaveTextContent('Projected to still fire');
    });
    expect(fixes).not.toHaveTextContent('Would open');

    findings.previews({ ...answered, projected: 'not-projected', opens: [] });
    await user.click(inSheet('Preview set one replica')!);
    await waitFor(() => {
      expect(fixes).not.toHaveTextContent('Projected');
    });
    expect(fixes).not.toHaveTextContent('Would open');
  });

  it("sends the ids and the offer's hash, and nothing of what was read", async () => {
    const { user } = await previewed();

    await user.click(inSheet('Apply Set one replica')!);

    expect(named('previewFix')).toEqual([{ ...WHERE, fix: 'scale' }]);
    expect(named('applyFix')).toEqual([{ ...WHERE, fix: 'scale', offer: 'hash-1' }]);
    await waitFor(() => {
      expect(screen.queryByRole('region', { name: 'Preview' })).toBeNull();
    });
  });

  it('shows the fresh offer of a refused apply, and asks for a new preview', async () => {
    const findings = fakeFindingService(fixed());
    findings.applies({
      fresh: { state: 'fires', fixes: [offerOf({ title: 'Set two replicas', offer: 'hash-2' })] },
    });
    const { user } = await previewed(findings);
    findings.offers({
      state: 'fires',
      fixes: [offerOf({ title: 'Set two replicas', offer: 'hash-2' })],
    });

    await user.click(inSheet('Apply Set one replica')!);

    const fixes = await section();
    expect(
      await within(fixes).findByText('The offer changed, so nothing was run. Preview it again.'),
    ).toBeInTheDocument();
    expect(within(fixes).getByText('Set two replicas')).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Preview' })).toBeNull();
    expect(inSheet(/^Apply/)).toBeNull();
  });

  it('withdraws Apply when the offer changes while its preview is read', async () => {
    const { findings } = await previewed();
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: 'hash-2' })] });

    act(() => {
      findings.says();
    });

    expect(
      await screen.findByText('The offer changed since this preview. Preview it again.'),
    ).toBeInTheDocument();
    expect(inSheet(/^Apply/)).toBeNull();
  });

  it('reads the offers again where a preview answers another offer than is listed, and then offers Apply', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews({
      fix: offerOf({ offer: 'hash-2' }),
      changes: [],
      warnings: [],
      blockers: [],
      opens: [],
    });
    const { user } = mount(findings);
    findingsCalls = findings.calls;
    const press = await screen.findByRole('button', { name: 'Preview set one replica' });
    // What undoes the fix changed, which changes nothing that the host says of the finding.
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: 'hash-2' })] });

    await user.click(press);
    await waitFor(() => {
      expect(inSheet('Apply Set one replica')).toBeInTheDocument();
    });
    await user.click(inSheet('Apply Set one replica')!);

    expect(named('applyFix')).toEqual([{ ...WHERE, fix: 'scale', offer: 'hash-2' }]);
  });

  it('offers no Apply where the preview says that the write cannot be held', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews({
      fix: offerOf({ offer: '', reason: 'unpinned' }),
      changes: [],
      warnings: [],
      blockers: [],
      opens: [],
    });
    const mounted = mount(findings);

    await mounted.user.click(
      await screen.findByRole('button', { name: 'Preview set one replica' }),
    );

    expect(
      await screen.findByText('Its plugin cannot hold the write to what was previewed.'),
    ).toBeInTheDocument();
    expect(inSheet(/^Apply/)).toBeNull();
  });

  it("says in the host's words why a preview or an apply was not made", async () => {
    const findings = fakeFindingService(fixed());
    findings.previews(hostError('TIMEOUT', 'The cluster did not answer in time.'));
    const { user } = mount(findings);

    await user.click(await screen.findByRole('button', { name: 'Preview set one replica' }));
    expect(await screen.findByText('The cluster did not answer in time.')).toBeInTheDocument();
    expect(inSheet(/^Apply/)).toBeNull();

    findings.previews({ fix: offerOf(), changes: [], warnings: [], blockers: [], opens: [] });
    findings.applies(
      hostError('DECLINED', 'Nobody answered the question in time, so nothing was run.'),
    );
    await user.click(inSheet('Preview set one replica')!);
    await user.click(await screen.findByRole('button', { name: 'Apply Set one replica' }));

    expect(
      await screen.findByText('Nobody answered the question in time, so nothing was run.'),
    ).toBeInTheDocument();
  });

  it('shows no answer to a preview that another has replaced', async () => {
    const findings = fakeFindingService(fixed());
    const restart = offerOf({ id: 'restart', title: 'Restart the widget', offer: 'hash-r' });
    findings.offers({ state: 'fires', fixes: [offerOf(), restart] });
    const { user } = mount(findings);
    await screen.findByRole('button', { name: 'Preview set one replica' });
    const done = findings.waits();
    await user.click(inSheet('Preview set one replica')!);
    findings.previews({ fix: restart, changes: [], warnings: [], blockers: [], opens: [] });
    await user.click(inSheet('Preview restart the widget')!);
    await screen.findByRole('button', { name: 'Apply Restart the widget' });

    await act(async () => {
      done();
    });

    expect(inSheet('Apply Restart the widget')).toBeInTheDocument();
    expect(inSheet('Apply Set one replica')).toBeNull();
  });

  it('asks for no other change while an apply is out', async () => {
    const findings = fakeFindingService(fixed());
    const { user } = await previewed(findings);
    const done = findings.waits();

    await user.click(inSheet('Apply Set one replica')!);

    expect(inSheet('Turn check off')).toHaveAttribute('aria-disabled', 'true');
    await act(async () => {
      done();
    });
    await waitFor(() => {
      expect(inSheet('Turn check off')).not.toHaveAttribute('aria-disabled');
    });
  });

  it('shows a value of a preview only as the host sent it: in text, in no attribute and in no store of the window', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews({
      fix: offerOf(),
      changes: [
        {
          op: ChangeOp.ChangeReplace,
          path: '/spec/token',
          before: '[REDACTED]',
          after: 'canary-7f3a',
        },
      ],
      warnings: [],
      blockers: [],
      opens: [],
    });
    const stored = vi.spyOn(Storage.prototype, 'setItem');
    await previewed(findings);

    expect(screen.getByRole('region', { name: 'Preview' })).toHaveTextContent(
      '[REDACTED]→canary-7f3a',
    );
    const attributes = [...document.querySelectorAll('*')].flatMap((element) =>
      [...element.attributes].map((one) => one.value),
    );
    expect(attributes.filter((value) => value.includes('canary'))).toEqual([]);
    expect(stored.mock.calls.filter((call) => call.join().includes('canary'))).toEqual([]);
    expect(window.location.href).not.toContain('canary');
  });

  it('reaches Preview and Apply by keyboard, and has no accessibility violation', async () => {
    const { user } = await previewed();
    const apply = inSheet('Apply Set one replica')!;

    screen.getByRole('button', { name: 'Preview set one replica' }).focus();
    for (let step = 0; step < 8 && document.activeElement !== apply; step += 1) {
      await user.tab();
    }

    expect(apply).toHaveFocus();
    expect(await violationsOf(screen.getByRole('dialog'))).toEqual([]);
  });
});

// What the plugin refuses to preview, as for a right that is missing, is told by its blockers alone.
describe('a preview that is blocked and lists no change', () => {
  it('says the blocker, and never that there is no change', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews({
      fix: offerOf(),
      changes: [],
      warnings: [],
      blockers: ['You may not patch widgets.'],
      opens: [],
    });
    await previewed(findings);
    const result = screen.getByRole('region', { name: 'Preview' });

    expect(result).toHaveTextContent('You may not patch widgets.');
    expect(result).not.toHaveTextContent('reported no changes');
    expect(await section()).not.toHaveTextContent('0 changes');
    expect(inSheet('Apply Set one replica')).toHaveAttribute('aria-disabled', 'true');
  });
});

// Nobody knows whether a write with no answer was made, and the run says so in the place of what the check says.
describe('a run whose write got no answer', () => {
  it.each(['verifying', 'unproven'])(
    'says that it is not known whether it was done (%s)',
    async (state) => {
      const findings = fakeFindingService(fixed());
      findings.ran([run({ state, unanswered: true, canRollBack: false })]);
      mount(findings);
      const runs = await screen.findByRole('list', { name: 'Runs' });

      expect(runs).toHaveTextContent('It is not known whether this was done.');
      expect(runs).not.toHaveTextContent('The check still fires');
      expect(runs).not.toHaveTextContent("can't be told");
    },
  );

  it('says of a rollback that is not proven that it may not have rolled back all of the fix', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run({ state: 'unproven', ofRun: 'run-1', canRollBack: false })]);
    mount(findings);
    const runs = await screen.findByRole('list', { name: 'Runs' });

    expect(runs).toHaveTextContent("It can't be told whether all of the fix was rolled back.");
    expect(runs).not.toHaveTextContent('finding cleared');
  });

  it('says where a rollback left what the fix wrote', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([
      run({
        state: 'unproven',
        stayed: ['/spec/a', '/spec/b', '/spec/c', '/spec/d'],
        canRollBack: false,
      }),
    ]);
    mount(findings);
    const runs = await screen.findByRole('list', { name: 'Runs' });

    expect(runs).toHaveTextContent(
      'Not rolled back as a whole: not shown as put back: /spec/a, /spec/b, /spec/c and 1 more.',
    );
    expect(runs).not.toHaveTextContent("can't be told");
  });

  it('says only that the finding cleared, where it did', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run({ state: 'cleared', unanswered: true })]);
    mount(findings);

    expect(await screen.findByRole('list', { name: 'Runs' })).not.toHaveTextContent('not known');
  });
});

// A plugin that answers a dry run as it answers a run may have written: the sheet says the outcome is not known, as the preview of an action does.
describe('a preview whose outcome was lost', () => {
  it('says so, offers no apply, and does not say that the preview failed', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews(
      hostError('ACTIVITY_OBSERVATION_LOST', 'It is not known whether this was done.'),
    );
    const { user } = mount(findings);
    const fixes = await section();

    await user.click(await within(fixes).findByRole('button', { name: 'Preview set one replica' }));

    expect(await within(fixes).findByRole('alert')).toHaveTextContent(
      "The preview's outcome is unknown. Check the target before trying again.",
    );
    expect(inSheet('Apply Set one replica')).toBeNull();
  });
});

describe('the runs of a fix', () => {
  it.each([
    ['asking', 'Waiting for approval'],
    ['running', 'Running'],
    ['verifying', 'Waiting for the check to clear'],
    ['cleared', 'The finding cleared'],
    ['not-cleared', 'The check still fires'],
    ['gone', 'The object is gone'],
    ['unproven', "It can't be told whether the finding cleared"],
    ['rolled-back', 'Rolled back'],
    ['run-failed', 'The run failed or was canceled'],
  ])('says of a run that is %s: %s', async (state, words) => {
    const findings = fakeFindingService(fixed());
    findings.ran([run({ state, canRollBack: false })]);
    mount(findings);
    const runs = await screen.findByRole('list', { name: 'Runs' });

    expect(within(runs).getByRole('listitem')).toHaveTextContent(`Set one replica: ${words}`);
    expect(runs.textContent).not.toMatch(/worked/i);
  });

  it('rolls back the run that the host says can be, by its record', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run(), run({ record: 'run-0', state: 'run-failed', canRollBack: false })]);
    const { user } = mount(findings);
    findingsCalls = findings.calls;
    await screen.findByRole('list', { name: 'Runs' });

    expect(screen.getAllByRole('button', { name: /^Roll back/ })).toHaveLength(1);
    await user.click(inSheet('Roll back Set one replica')!);

    expect(named('rollback')).toEqual([{ plugin: 'alpha', connection: 'c-1', run: 'run-1' }]);
  });

  it('keeps the runs of a finding that cleared, offers nothing for it, and never says the fix did it', async () => {
    const findings = fakeFindingService(
      fixed({ finding: { state: 'resolved', resolution: 'cleared' } }),
    );
    findings.ran([run({ state: 'cleared', canRollBack: false })]);
    mount(findings);

    expect(await screen.findByText('The finding cleared.')).toBeInTheDocument();
    expect(await screen.findByRole('list', { name: 'Runs' })).toHaveTextContent(
      'The finding cleared',
    );
    expect(inSheet(/^Preview/)).toBeNull();
    expect(screen.getByRole('dialog').textContent).not.toMatch(/worked/i);
  });

  it('offers no roll back once the finding cannot be read', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run()]);
    mount(findings);
    await screen.findByRole('button', { name: 'Roll back Set one replica' });

    act(() => {
      findings.holds(hostError('NOT_FOUND', 'The finding was not found.'));
    });

    await screen.findByText(/no longer holds this finding/);
    expect(inSheet(/^Roll back/)).toBeNull();
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
  });
});

const run = (over: Partial<FixRun> = {}): FixRun => ({
  fix: 'scale',
  title: 'Set one replica',
  record: 'run-1',
  state: 'not-cleared',
  canRollBack: true,
  ...over,
});
const cleared = { state: 'resolved', resolution: 'cleared' } as const;
const absent = () => hostError('NOT_FOUND', 'The finding was not found.');

describe('after a run', () => {
  it('rolls back a fix that cleared the finding', async () => {
    const findings = fakeFindingService(fixed({ finding: cleared }));
    findings.ran([run({ state: 'cleared' })]);
    const { user } = mount(findings);
    findingsCalls = findings.calls;

    await user.click(await screen.findByRole('button', { name: 'Roll back Set one replica' }));

    expect(named('rollback')).toEqual([{ plugin: 'alpha', connection: 'c-1', run: 'run-1' }]);
  });

  it('offers no roll back of an object that is gone', async () => {
    const findings = fakeFindingService(
      fixed({ finding: { state: 'resolved', resolution: 'subject-gone' } }),
    );
    findings.ran([run({ state: 'cleared' })]);
    mount(findings);

    await screen.findByRole('list', { name: 'Runs' });

    expect(inSheet(/^Roll back/)).toBeNull();
  });

  it('asks for the runs of a finding that cannot be read, and follows them', async () => {
    const findings = fakeFindingService(absent());
    findings.ran([run({ state: 'running', canRollBack: false })]);
    mount(findings);
    const runs = await screen.findByRole('list', { name: 'Runs' });
    expect(runs).toHaveTextContent('Set one replica: Running');

    findings.ran([run({ state: 'unproven' })]);
    act(() => {
      findings.says();
    });

    await waitFor(() => {
      expect(screen.getByRole('list', { name: 'Runs' })).toHaveTextContent(
        "It can't be told whether the finding cleared",
      );
    });
    expect(inSheet(/^Roll back/)).toBeNull();
  });

  it('keeps the runs and their titles when the connection drops, and says what became of them', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run({ state: 'running', canRollBack: false })]);
    mount(findings);
    await screen.findByRole('list', { name: 'Runs' });

    findings.ran([run({ state: 'unproven' })]);
    act(() => {
      findings.holds(absent());
    });

    await screen.findByText(/no longer holds this finding/);
    await waitFor(() => {
      expect(screen.getByRole('list', { name: 'Runs' })).toHaveTextContent(
        "Set one replica: It can't be told whether the finding cleared",
      );
    });
  });

  it('keeps the title of a fix whose object is gone', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run({ state: 'verifying', canRollBack: false })]);
    mount(findings);
    await screen.findByRole('list', { name: 'Runs' });

    findings.offers({ state: 'gone', fixes: [] });
    findings.ran([run({ state: 'gone', canRollBack: false })]);
    act(() => {
      findings.says();
    });

    await waitFor(() => {
      expect(screen.getByRole('list', { name: 'Runs' })).toHaveTextContent(
        'Set one replica: The object is gone',
      );
    });
  });

  it('names a run by what the run says of its fix, and by its id never', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers({ state: 'fires', fixes: [] });
    findings.ran([
      run({ title: 'Set two replicas' }),
      run({ record: 'run-2', title: undefined, state: 'run-failed', canRollBack: false }),
    ]);
    mount(findings);

    const items = within(await screen.findByRole('list', { name: 'Runs' })).getAllByRole(
      'listitem',
    );

    expect(items[0]).toHaveTextContent('Set two replicas: The check still fires');
    expect(items[1]).toHaveTextContent('Fix: The run failed or was canceled');
    expect(items[1]).not.toHaveTextContent('scale');
  });

  it('says that a run which undoes a fix is one', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([
      run(),
      run({ record: 'run-2', state: 'rolled-back', canRollBack: false, ofRun: 'run-1' }),
    ]);
    mount(findings);

    const items = within(await screen.findByRole('list', { name: 'Runs' })).getAllByRole(
      'listitem',
    );

    expect(items[1]).toHaveTextContent('Rollback of Set one replica: Rolled back');
    expect(items[0]).not.toHaveTextContent('Rollback of');
  });

  it('tells a screen reader of the latest run in a line that is there before any run', async () => {
    const findings = fakeFindingService(fixed());
    mount(findings);
    await screen.findByText('Set one replica');
    const line = screen.getByRole('status', { name: 'Latest run' });
    expect(line).toBeEmptyDOMElement();

    findings.ran([
      run({ record: 'run-0', state: 'run-failed', canRollBack: false }),
      run({ state: 'running', canRollBack: false }),
    ]);
    act(() => {
      findings.says();
    });

    await waitFor(() => {
      expect(line).toHaveTextContent(/^Set one replica: Running$/);
    });
  });

  it('draws no heading where there is nothing to say under it', async () => {
    const findings = fakeFindingService(fixed({ finding: cleared }));
    mount(findings);
    await screen.findByText('The finding cleared.');
    await waitFor(() => {
      expect(findings.calls.length).toBeGreaterThan(0);
    });
    await act(async () => undefined);

    expect(screen.queryByRole('heading', { name: 'Fixes' })).toBeNull();
  });
});

describe('a refused change', () => {
  it('says that the fix did not run where the finding cleared while the question was open', async () => {
    const findings = fakeFindingService(fixed());
    findings.applies(hostError('CONFLICT', 'It is busy or changed. Read it again.'));
    const { user } = await previewed(findings);
    const done = findings.waits();
    await user.click(inSheet('Apply Set one replica')!);
    act(() => {
      findings.holds(fixed({ finding: cleared }));
    });
    await screen.findByText('The finding cleared.');

    await act(async () => {
      done();
    });

    expect(await screen.findByRole('alert')).toHaveTextContent('The fix did not run.');
    expect(screen.getByRole('alert')).not.toHaveTextContent('busy');
  });

  it('says that the fix did not run where the host found the finding clear before anyone was asked', async () => {
    const findings = fakeFindingService(fixed());
    findings.applies({
      fresh: { state: 'clear', fixes: [offerOf({ offer: '', reason: 'not-firing' })] },
    });
    const { user } = await previewed(findings);
    findings.holdsQuietly(fixed({ finding: cleared }));

    await user.click(inSheet('Apply Set one replica')!);

    await screen.findByText('The finding cleared.');
    expect(screen.getByRole('alert')).toHaveTextContent('The fix did not run.');
  });

  it("keeps the host's words of a failure that may have written, after the finding cleared", async () => {
    const findings = fakeFindingService(fixed());
    findings.applies(hostError('TIMEOUT', 'The plugin did not answer in time.'));
    const { user } = await previewed(findings);
    const done = findings.waits();
    await user.click(inSheet('Apply Set one replica')!);
    act(() => {
      findings.holds(fixed({ finding: cleared }));
    });
    await screen.findByText('The finding cleared.');

    await act(async () => {
      done();
    });

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The plugin did not answer in time.',
    );
  });

  it('drops what was said of an earlier press once the finding is resolved', async () => {
    const findings = fakeFindingService(fixed());
    findings.refuses(hostError('CONFLICT', 'The check could not be changed.'));
    const { user } = mount(findings);
    await user.click(await screen.findByRole('button', { name: 'Turn check off' }));
    await screen.findByText('The check could not be changed.');

    act(() => {
      findings.holds(fixed({ finding: cleared }));
    });

    await screen.findByText('The finding cleared.');
    expect(screen.queryByText('The check could not be changed.')).toBeNull();
  });

  it('is said beside the Apply that was refused, and takes the focus there', async () => {
    const findings = fakeFindingService(fixed());
    findings.applies(hostError('CONFLICT', 'It is busy or changed. Read it again.'));
    const { user } = await previewed(findings);

    await user.click(inSheet('Apply Set one replica')!);

    const said = await screen.findByRole('alert');
    expect(said).toHaveTextContent('It is busy or changed. Read it again.');
    expect(inSheet('Apply Set one replica')!.closest('li')).toContainElement(said);
    expect(said.parentElement).toHaveFocus();

    act(() => {
      findings.holds(fixed({ finding: cleared }));
    });
    await screen.findByText('The finding cleared.');
    expect(screen.queryByText('It is busy or changed. Read it again.')).toBeNull();
  });

  it('is said at the offer when the offer that stands is another', async () => {
    const findings = fakeFindingService(fixed());
    findings.applies({ fresh: { state: 'fires', fixes: [offerOf({ offer: 'hash-2' })] } });
    const { user } = await previewed(findings);
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: 'hash-2' })] });

    await user.click(inSheet('Apply Set one replica')!);

    const said = await screen.findByRole('alert');
    expect(said).toHaveTextContent('The offer changed, so nothing was run. Preview it again.');
    expect(inSheet('Preview set one replica')!.closest('li')).toContainElement(said);
  });

  it('is said beside the Roll back that was refused', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run()]);
    findings.applies(hostError('CONFLICT', 'It is busy or changed. Read it again.'));
    const { user } = mount(findings);

    await user.click(await screen.findByRole('button', { name: 'Roll back Set one replica' }));

    const said = await screen.findByRole('alert');
    expect(inSheet('Roll back Set one replica')!.closest('li')).toContainElement(said);
  });

  it('leaves the fix buttons busy and unavailable while another change is out', async () => {
    const findings = fakeFindingService(fixed());
    findings.ran([run()]);
    const { user } = await previewed(findings);
    const done = findings.waits();

    await user.click(inSheet('Apply Set one replica')!);

    expect(inSheet('Apply Set one replica')).toHaveAttribute('aria-busy', 'true');
    expect(inSheet('Apply Set one replica')).not.toHaveAttribute('aria-disabled');
    expect(inSheet('Roll back Set one replica')).toHaveAttribute('aria-disabled', 'true');
    // What the host offers while the run is under way is not a change of what was previewed.
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: 'hash-2' })] });
    act(() => {
      findings.says();
    });
    await act(async () => undefined);
    expect(
      screen.queryByText('The offer changed since this preview. Preview it again.'),
    ).toBeNull();
    expect(inSheet('Apply Set one replica')).toBeInTheDocument();
    // Nor is the button taken away when the host then offers nothing because of the run.
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: '', reason: 'running' })] });
    act(() => {
      findings.says();
    });
    await screen.findByText('A run of this finding is under way.');
    expect(inSheet('Apply Set one replica')).toHaveAttribute('aria-busy', 'true');
    await act(async () => {
      done();
    });
  });

  it('is not the offer having changed where the host only says that a run is under way', async () => {
    const { findings } = await previewed();
    findings.offers({ state: 'fires', fixes: [offerOf({ offer: '', reason: 'running' })] });

    act(() => {
      findings.says();
    });

    expect(await screen.findByText('A run of this finding is under way.')).toBeInTheDocument();
    expect(
      screen.queryByText('The offer changed since this preview. Preview it again.'),
    ).toBeNull();
    expect(inSheet(/^Apply/)).toBeNull();
  });

  it('gives a window that may not ask no Retry that cannot help', async () => {
    const findings = fakeFindingService(fixed());
    findings.offers(hostError('FORBIDDEN', 'The call is not allowed.'));
    mount(findings);

    const fixes = await section();
    await within(fixes).findByText("Fixes can't be applied from this window.");

    expect(within(fixes).queryByRole('button', { name: 'Retry' })).toBeNull();
  });
});

describe('how a fix says it is undone', () => {
  const unlisted = 'This fix cannot be undone here: the action that would undo it is not listed.';

  it.each([
    [
      'none',
      'A deleted widget is gone.',
      'Cannot be rolled back. The check says: A deleted widget is gone.',
      'A deleted widget is gone.',
    ],
    [
      'none',
      'Gone.” It is safe to run',
      'Cannot be rolled back. The check says: Gone.” It is safe to run',
      'Gone.” It is safe to run',
    ],
    ['none', '', 'Cannot be rolled back.', undefined],
    ['unavailable', unlisted, unlisted, undefined],
  ])(
    'words a rollback that is %s, quoting what the check says and nothing else: %s',
    async (rollback, rollbackReason, words, quoted) => {
      const findings = fakeFindingService(fixed());
      findings.offers({ state: 'fires', fixes: [offerOf({ rollback, rollbackReason })] });
      mount(findings);

      const paragraph = (await screen.findByText('Set one replica'))
        .closest('li')!
        .querySelector('p')!;

      expect(paragraph.textContent).toBe(`Writes to the object. ${words}`);
      expect(paragraph.querySelector('q')?.textContent).toBe(quoted);
    },
  );
});

describe('a preview whose values are withheld', () => {
  it.each([
    'Values that may be secrets are withheld.',
    'Values are withheld for this sensitive resource type. Some warnings were omitted.',
    'Values that may be secrets are withheld. Some changes were omitted.',
    'Values are withheld for this sensitive resource type. Some warnings and changes were omitted.',
    'Values are withheld: the object could not be read as it was previewed.',
  ])(
    "says so where each value would be, and says the host's notice in no one else's name: %s",
    async (notice) => {
      const findings = fakeFindingService(fixed());
      findings.previews({
        fix: offerOf(),
        blockers: [],
        opens: [],
        warnings: ['Restarts.', notice],
        changes: [
          { op: ChangeOp.ChangeReplace, path: '/a' },
          { op: ChangeOp.ChangeAdd, path: '/b' },
          { op: ChangeOp.ChangeRemove, path: '/c' },
        ],
      });
      await previewed(findings);
      const result = screen.getByRole('region', { name: 'Preview' });
      const rows = within(result).getAllByRole('listitem');

      expect(rows.map((one) => within(one).queryAllByText('Value withheld').length)).toEqual([
        2, 1, 1,
      ]);
      expect([...result.querySelectorAll('q')].map((one) => one.textContent)).toEqual([
        'Restarts.',
      ]);
      expect(within(result).getByText(notice)).toBeInTheDocument();
      expect(screen.getByText('3 changes, 1 warning')).toBeInTheDocument();
    },
  );

  it('quotes a warning that reads like the notice where no value is withheld', async () => {
    const findings = fakeFindingService(fixed());
    findings.previews({
      fix: offerOf(),
      blockers: [],
      opens: [],
      warnings: ['Values that may be secrets are withheld.'],
      changes: [{ op: ChangeOp.ChangeReplace, path: '/a', before: '1', after: '2' }],
    });
    await previewed(findings);

    expect(screen.getByRole('region', { name: 'Preview' }).querySelector('q')).toHaveTextContent(
      'Values that may be secrets are withheld.',
    );
    expect(screen.queryByText('Value withheld')).toBeNull();
  });
});
