import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
  type BoundFunctions,
  type queries,
} from '@testing-library/react';
import { useLayoutEffect } from 'react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi, type Mock } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { ConsentPage, type ActionConfirmProps } from './ConsentPage';
import batchOf20 from '../backend/pkg/actions/testdata/bulk/consent-20.json?raw';
import stopBorrowed from '../backend/pkg/actions/testdata/stop-borrowed.json?raw';
import batchOf21 from '../backend/pkg/actions/testdata/bulk/consent-21.json?raw';

// jsdom has no modal top layer. Keep its open state so the real controls can receive focus.
HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

// A page that goes may still owe the host a word (`rendered`, `resize`): React runs a pending effect as it unmounts, and the page sends from a chain of promises. The word is let out before the next page's channel
// stands where this one's did, so that no page is counted with another's calls.
const leave = async () => {
  cleanup();
  await new Promise((done) => setImmediate(done));
};

afterEach(async () => {
  await leave();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  Reflect.deleteProperty(document, 'fonts');
  vi.useRealTimers();
});

const challenge = 'private-answer-challenge';
const inert = '<img src=x onerror=globalThis.injected=true>';
const parameters = `{
  "integer": 9007199254740993,
  "decimal": 0.123456789012345678900,
  "negativeZero": -0,
  "text": "${inert}"
}`;
const request: ActionConfirmProps['request'] = {
  id: 'host-request-id',
  stage: 'exact',
  providerDeclared: true,
  incarnation: 'object-incarnation',
  title: `Detail ${inert}`,
  // This provider prose must not make an exact approval look like a group gate.
  message: 'This is only a preliminary request to start the connection.',
  effect: 'destructive',
  kind: 'agent',
  sessionID: 'host-agent-session',
  credentialID: 'host-credential',
  mcpName: 'remove_object',
  pluginName: 'Sample plugin',
  connectionName: 'Sample connection',
  argumentsJSON: parameters,
  target: {
    Provider: 'sample-plugin',
    Connection: 'connection-42',
    ResourceType: 'objects/v1',
    Object: inert,
    Action: 'remove',
    Scope: { scope: 'test-scope' },
  },
};

function privateChannel(response: Response) {
  const fetch = vi
    .fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(response)
    .mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

const requestURL = '/__omniview_consent/request';
const answerURL = '/__omniview_consent/answer';
const renderedURL = '/__omniview_consent/rendered';
const resizeURL = '/__omniview_consent/resize';
const paintedURL = '/__omniview_consent/painted';
// The page tells the host it drew the prompt, and how tall it is; those calls are not part of the decision exchange.
const exchange = (fetch: Mock<typeof globalThis.fetch>) =>
  fetch.mock.calls.filter(
    ([url]) => url !== renderedURL && url !== resizeURL && url !== paintedURL,
  );
// The consent page is the window itself. Its technical rows sit in a disclosure that starts collapsed.
const findPrompt = async () => screen.findByRole('alertdialog');
// The lane takes the focus in a passive effect, which React runs after the commit that shows the prompt: the prompt can be found before the focus is there.
const focused = async (control: HTMLElement) =>
  waitFor(() => {
    expect(control).toHaveFocus();
  });
// The question takes an answer 700 ms after the page is first drawn. A test that presses it runs on a fake clock from before the page is rendered, and lets that moment pass once the page is up. Only `setTimeout` is
// faked, because Testing Library polls by interval; it drains its own waits through `jest.advanceTimersByTime` when it finds fake timers, and user-event is told not to wait on the clock.
const ARMING_MS = 700;
const fakeClock = () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  vi.stubGlobal('jest', { advanceTimersByTime: vi.advanceTimersByTime.bind(vi) });
};

const armed = async () =>
  act(async () => {
    vi.advanceTimersByTime(ARMING_MS);
  });

const person = () => userEvent.setup({ delay: null });
async function findDialog() {
  const prompt = await findPrompt();
  await person().click(within(prompt).getByRole('button', { name: 'Details' }));
  return prompt;
}

/** The value of a fact, by the host's label for it: the first of that name, which is on the front of the page. */
const factOf = (prompt: BoundFunctions<typeof queries>, label: string) =>
  prompt.getAllByText(
    (_, element) => element?.localName === 'dt' && element.textContent === label,
  )[0].nextElementSibling as HTMLElement;

function expectDecision(fetch: Mock<typeof globalThis.fetch>, approved: boolean) {
  const calls = exchange(fetch);
  expect(calls.map(([url]) => url)).toEqual([requestURL, answerURL]);
  expect(calls[0]).toEqual([
    requestURL,
    expect.objectContaining({ credentials: 'omit', cache: 'no-store', redirect: 'error' }),
  ]);
  expect(calls[1]).toEqual([
    answerURL,
    {
      method: 'POST',
      credentials: 'omit',
      cache: 'no-store',
      redirect: 'error',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ challenge, approved }),
    },
  ]);
}

/** Each parameter the window lists, as its name and its value. */
function parameterLines(region: HTMLElement) {
  const values = within(region).getAllByRole('definition');
  return within(region)
    .getAllByRole('term')
    .map((term, at) => [term.textContent, values[at].textContent]);
}

describe('consent', () => {
  it('says in the details every parameter the action runs with, whole, where a default is among them', async () => {
    const banner = `${'x'.repeat(400)}end`;
    const parameters = [
      { name: 'note', value: 'hello' },
      { name: 'banner', value: banner, default: true as const, label: 'Banner text' },
    ];
    privateChannel(Response.json({ request: { ...request, parameters }, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    const prompt = within(await findDialog());
    const runsWith = within(
      prompt.getByRole('region', { name: 'Parameters the action runs with' }),
    );
    expect(runsWith.getAllByRole('term').map((term) => term.textContent)).toEqual([
      'note',
      'banner (default)',
    ]);
    expect(runsWith.getAllByRole('definition').map((value) => value.textContent)).toEqual([
      'hello',
      banner,
    ]);
    // What was sent stays as it was.
    expect(prompt.getByLabelText('Parameters', { selector: 'pre' }).textContent).not.toContain(
      banner,
    );
  });

  it('puts the host-bound action, actor and target before potentially provider-supplied prose', async () => {
    const fetch = privateChannel(Response.json({ request, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    const prompt = within(await findDialog());
    const prose = prompt.getByRole('region', {
      name: 'Request details (may include provider text)',
    });
    const boundTarget = prompt.getByLabelText('Target');
    const rawParameters = prompt.getByLabelText('Parameters');
    const stage = prompt.getByText('Exact action');
    const actionID = prompt.getByText('Action ID').nextElementSibling;
    const requestID = prompt.getByText(request.id);
    const actor = prompt.getByText('Actor').nextElementSibling;
    expect(actor).toHaveTextContent('External agent');
    const session = prompt.getByText(request.sessionID);
    const effect = prompt.getByText('Effect').nextElementSibling;
    const incarnation = prompt.getByText('Incarnation').nextElementSibling;
    expect(actionID).toHaveTextContent('remove');
    expect(effect).toHaveTextContent('Provider-declared hint (unverified): destructive');
    expect(incarnation).toHaveTextContent('object-incarnation');
    for (const fact of [
      stage,
      actionID,
      requestID,
      actor,
      session,
      effect,
      incarnation,
      boundTarget,
      rawParameters,
    ]) {
      expect(fact).toBeVisible();
      expect(fact!.compareDocumentPosition(prose) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
    }

    expect(within(prose).getByText(request.title)).toBeVisible();
    expect(within(prose).getByText(request.message)).toBeVisible();
    expect(boundTarget.textContent).toBe(JSON.stringify(request.target, null, 2));
    expect(rawParameters.textContent).toBe(parameters);
    expect(prompt.queryByRole('img')).toBeNull();
    expect(exchange(fetch)).toHaveLength(1);
  });

  it('says that the person stopped the same change of an agent, and that it may still run', async () => {
    for (const [ago, words] of [
      [20_000, 'just now'],
      [61_000, '1 min ago'],
      [9 * 60_000 + 30_000, '9 min ago'],
    ] as const) {
      privateChannel(
        Response.json({
          challenge,
          request: { ...request, stoppedAt: new Date(Date.now() - ago).toISOString() },
        }),
      );
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect(factOf(within(await findPrompt()), 'Stopped')).toHaveTextContent(
        `You stopped this ${words} · May still run`,
      );
      await leave();
    }

    // Only the question of an agent's change has it, and it is a time.
    for (const wrong of [
      { stoppedAt: 'yesterday' },
      { stoppedAt: 5 },
      { stoppedAt: new Date().toISOString(), kind: 'window' },
      { stoppedAt: new Date().toISOString(), stage: 'group' },
    ]) {
      privateChannel(Response.json({ challenge, request: { ...request, ...wrong } }));
      render(<ConsentPage Confirm={ActionConfirm} />);
      await screen.findByText('No action request is available. Close this window.');
      await leave();
    }
  });

  it('says of which object an agent speaks, or that nobody looked', async () => {
    const cases = [
      [
        {
          incarnation: 'one',
          createdAt: new Date(Date.now() - 3 * 86_400_000 - 5000).toISOString(),
        },
        'Created 3 days ago',
      ],
      [
        { incarnation: 'one', createdAt: new Date(Date.now() - 5 * 60_000 - 5000).toISOString() },
        'Created 5 min ago',
      ],
      [{ incarnation: '' }, 'Not checked which one'],
    ] as const;
    for (const [which, words] of cases) {
      privateChannel(Response.json({ challenge, request: { ...request, ...which } }));
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect((await findPrompt()).textContent).toContain(words);
      await leave();
    }

    for (const other of [
      { incarnation: 'one' },
      { incarnation: '', target: { ...request.target, Action: 'create' } },
      { incarnation: '', kind: 'window' },
    ]) {
      privateChannel(Response.json({ challenge, request: { ...request, ...other } }));
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect((await findPrompt()).textContent).not.toMatch(/Created \d|Not checked which one/u);
      await leave();
    }
  });

  it('says how long ago an agent asked, where that is more than two minutes', async () => {
    const at = (ago: number) => ({ requestedAt: new Date(Date.now() - ago).toISOString() });
    privateChannel(
      Response.json({ challenge, request: { ...request, ...at(14 * 60_000 + 5000) } }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(factOf(within(await findPrompt()), 'Asked')).toHaveTextContent('14 min ago');
    await leave();
    for (const soon of [at(60_000), { ...at(14 * 60_000), kind: 'window' }]) {
      privateChannel(Response.json({ challenge, request: { ...request, ...soon } }));
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect(within(await findPrompt()).queryAllByText('Asked')).toHaveLength(0);
      await leave();
    }
  });

  it('exposes hidden characters in identifiers, prose and raw parameters without rounding', async () => {
    const hidden = '\u202Edorp\u202C\u200B\u{E0100}⟦U+202E⟧';
    const visible = '⟦U+202E⟧dorp⟦U+202C⟧⟦U+200B⟧⟦U+E0100⟧⟦U+27E6⟧U+202E⟧';
    privateChannel(
      Response.json({
        challenge,
        request: {
          ...request,
          title: `Label ${hidden}\u0007`,
          target: { ...request.target, Action: `remove${hidden}`, Object: hidden },
          argumentsJSON: `{"n":9007199254740993,"d":0.123456789012345678900,"z":-0,"text":"${hidden}","escape":"\\u202E"}`,
        },
      }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const prompt = within(await findDialog());
    expect(prompt.getByText('Action ID').nextElementSibling).toHaveTextContent(`remove${visible}`);
    expect(prompt.getByLabelText('Target').textContent).toContain(`"Object": "${visible}"`);
    expect(prompt.getAllByText(`Label ${visible}⟦U+0007⟧`).length).toBeGreaterThan(0);
    expect(prompt.getByLabelText('Parameters').textContent).toBe(
      `{"n":9007199254740993,"d":0.123456789012345678900,"z":-0,"text":"${visible}","escape":"\\u202E"}`,
    );
  });

  it('focuses denial for an agent request even for a read, so Enter cannot approve', async () => {
    fakeClock();
    const fetch = privateChannel(
      Response.json({ request: { ...request, effect: 'read' }, challenge }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const dialog = await findPrompt();
    await focused(within(dialog).getByRole('button', { name: 'Cancel' }));
    await armed();
    await person().keyboard('{Enter}');
    await screen.findByText('Decision sent.');
    expectDecision(fetch, false);
  });

  it('warns about copying the bearer credential before the request details', async () => {
    const credentialCopy = {
      ...request,
      stage: 'credential',
      kind: 'window',
      providerDeclared: false,
      title: 'Copy MCP relay credential',
      message: 'The clipboard will contain a credential.',
      effect: 'write',
      argumentsJSON: '{"format":"MCP client configuration (JSON)"}',
      target: {
        Provider: '',
        Connection: '',
        ResourceType: '',
        Object: '',
        Action: 'relay.settings.copy-credential',
        Scope: null,
      },
      pluginName: '',
      connectionName: '',
      incarnation: '',
    } satisfies ActionConfirmProps['request'];
    privateChannel(Response.json({ request: credentialCopy, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    // The page starts on denial.
    await focused(within(await findPrompt()).getByRole('button', { name: 'Cancel' }));
    const prompt = within(await findDialog());
    const stage = prompt.getByText('Approval stage').nextElementSibling;
    expect(stage).toHaveTextContent('Copy bearer credential to clipboard');
    expect(stage).toHaveTextContent('Anyone with it can use the relay as its policy allows');
    expect(
      stage!.compareDocumentPosition(prompt.getByLabelText('Parameters')) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).not.toBe(0);
    expect(prompt.queryByText('Host settings change')).toBeNull();
  });

  it('denies on Escape, not just via the deny control', async () => {
    fakeClock();
    const fetch = privateChannel(Response.json({ request, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    const dialog = await findDialog();
    await armed();
    await person().keyboard('{Escape}');
    await screen.findByText('Decision sent.');
    expectDecision(fetch, false);
  });

  it('requires the explicit approval control and submits at most one answer', async () => {
    fakeClock();
    const fetch = privateChannel(
      Response.json({
        request: {
          ...request,
          kind: 'window',
          sessionID: 'human-window',
          label: 'Restart Pods',
          effect: 'write',
        },
        challenge,
      }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const prompt = within(await findDialog());
    await armed();
    expect(prompt.getByText('You (IDE window, including its plugins)')).toBeVisible();
    expect(prompt.getByText('human-window')).toBeVisible();
    const allow = prompt.getByRole('button', { name: 'Restart Pods' });
    const deny = prompt.getByRole('button', { name: 'Cancel' });
    act(() => {
      fireEvent.click(allow);
      fireEvent.click(deny);
    });
    await screen.findByText('Decision sent.');
    expectDecision(fetch, true);
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });
});

it.each([
  {
    stage: 'group',
    label: 'Connection and resolution',
    description: 'Does not approve an exact action',
    proseHeading: 'Request details (may include provider text)',
  },
  {
    stage: 'exact',
    label: 'Exact action',
    description: '',
    proseHeading: 'Request details (may include provider text)',
  },
  {
    stage: 'settings',
    label: 'Host settings change',
    description: '',
    proseHeading: 'Host details',
  },
])(
  'distinguishes $stage effect classification from prose provenance',
  async ({ stage, label, description, proseHeading }) => {
    privateChannel(
      Response.json({ request: { ...request, stage, providerDeclared: false }, challenge }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const prompt = within(await findDialog());
    const stageRow = prompt.getByText('Approval stage').nextElementSibling;
    expect(stageRow?.textContent).toBe(`${label}${description}`);
    expect(prompt.getByText('Effect').nextElementSibling).toHaveTextContent(
      'Host classification: destructive',
    );
    expect(
      within(prompt.getByRole('region', { name: proseHeading })).getByText(request.title),
    ).toBeVisible();
    if (stage !== 'settings') {
      expect(prompt.queryByRole('region', { name: 'Host details' })).toBeNull();
    }
  },
);

// The host's question before it installs a package file a person picked: its words, the package as the subject, and the verb of the button.
it('draws a package installation', async () => {
  const installation = {
    ...request,
    stage: 'plugin-install',
    kind: 'window',
    providerDeclared: false,
    title: 'Downgrade Flux to 1.0.0?',
    message: 'Version 2.0.0 is installed and this file is older.',
    label: 'Downgrade',
    effect: 'write',
    argumentsJSON: '{"id":"flux","version":"1.0.0"}',
    subject: { name: 'Flux', kind: 'Plugin package', meta: 'flux.tar.gz' },
    target: {
      Provider: '',
      Connection: '',
      ResourceType: '',
      Object: 'flux',
      Action: 'plugin.install-file',
      Scope: null,
    },
    pluginName: '',
    connectionName: '',
    incarnation: '',
  } satisfies ActionConfirmProps['request'];
  privateChannel(Response.json({ request: installation, challenge }));
  render(<ConsentPage Confirm={ActionConfirm} />);
  const dialog = await findPrompt();
  // The page takes the verb the host names.
  expect(within(dialog).getByRole('button', { name: 'Downgrade' })).toBeVisible();
  expect(dialog).toHaveTextContent('Version 2.0.0 is installed and this file is older.');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Details' }));

  const stage = within(dialog).getByText('Approval stage').nextElementSibling;
  expect(stage).toHaveTextContent('Plugin installation from a file');
  expect(stage).toHaveTextContent('Its code will run');
});

it.each([
  { missing: 'agent session', fields: { sessionID: '' } },
  { missing: 'approval stage', fields: { stage: undefined } },
  { missing: 'effect provenance', fields: { providerDeclared: undefined } },
])('offers no approval without $missing', async ({ fields }) => {
  const fetch = privateChannel(Response.json({ request: { ...request, ...fields }, challenge }));
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

function batchTarget(index: number) {
  return {
    reference: {
      address: {
        provider: 'sample-plugin',
        authority: 'host-resource-authority',
        type: 'objects/v1',
        scope: [{ dimension: 'scope', value: index === 50 ? '\u202Eremote' : 'test-scope' }],
        id: `object-${index}`,
      },
      incarnation: `incarnation-${index}`,
    },
  };
}

function deleteTarget(index: number) {
  return batchTarget(index);
}

const batchTargets = [
  { reference: { address: batchTarget(1).reference.address } },
  ...Array.from({ length: 49 }, (_, index) => batchTarget(index + 2)),
];
const batchInput = '{"kind":"double","value":-0}';
const nativeBatch = {
  ...request,
  stage: 'action-batch',
  kind: 'window',
  pluginID: 'routing-plugin',
  credentialID: '',
  mcpName: '',
  incarnation: '',
  target: {
    ...request.target,
    Provider: 'routing-plugin',
    Object: '',
    Scope: null,
    Action: 'restart',
  },
};

function batchArguments(targets: readonly unknown[]) {
  return `{"route":{"connection":"connection-42"},"input":${batchInput},"targets":${JSON.stringify(targets)}}`;
}

it('shows all 50 pinned batch targets and exact common input in one native approval', async () => {
  fakeClock();
  const argumentsJSON = batchArguments(batchTargets);
  const fetch = privateChannel(
    Response.json({ request: { ...nativeBatch, argumentsJSON }, challenge }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.getByText('Exact action batch')).toBeVisible();
  expect(dialog.getByText('You (IDE window, including its plugins)')).toBeVisible();
  const targets = within(dialog.getByRole('list', { name: 'Affected targets' })).getAllByRole(
    'listitem',
  );
  expect(targets).toHaveLength(50);
  expect(targets[0]).toHaveTextContent('object-1');
  expect(within(targets[0]).getByText('Not pinned')).toBeVisible();
  expect(targets[49]).toHaveTextContent('object-50');
  expect(targets[49]).toHaveTextContent('host-resource-authority');
  expect(targets[49]).toHaveTextContent('⟦U+202E⟧remote');
  expect(targets[49]).toHaveTextContent('incarnation-50');
  expect(dialog.queryByText('Expected revision')).toBeNull();
  expect(dialog.getByLabelText('Parameters')).toHaveTextContent(batchInput);
  const user = person();
  await armed();
  await user.click(dialog.getByRole('button', { name: 'Allow' }));
  await screen.findByText('Decision sent.');
  expectDecision(fetch, true);
});

it.each([
  {
    problem: '51 targets',
    overrides: { argumentsJSON: batchArguments([...batchTargets, batchTarget(51)]) },
  },
  { problem: 'no targets', overrides: { argumentsJSON: batchArguments([]) } },
  {
    problem: 'duplicate targets',
    overrides: { argumentsJSON: batchArguments([batchTarget(1), batchTarget(1)]) },
  },
  {
    problem: 'an unsupported revision',
    overrides: {
      argumentsJSON: batchArguments([{ ...batchTarget(1), expectedRevision: 'revision-1' }]),
    },
  },
  {
    problem: 'conflicting IDs inside one address',
    overrides: {
      argumentsJSON: batchArguments([batchTarget(1)]).replace('"id":', '"id":"different-id","id":'),
    },
  },
  { problem: 'invalid JSON', overrides: { argumentsJSON: '{"targets":[' } },
  {
    problem: 'unknown input tag',
    overrides: { argumentsJSON: batchArguments([batchTarget(1)]).replace('"double"', '"unknown"') },
  },
  {
    problem: 'missing object identity',
    overrides: { argumentsJSON: batchArguments([{ reference: { address: { id: 'impostor' } } }]) },
  },
  {
    problem: 'wrong access route',
    overrides: {
      argumentsJSON: batchArguments([batchTarget(1)]).replace('connection-42', 'foreign'),
    },
  },
  {
    problem: 'foreign provider',
    overrides: { pluginID: 'foreign', argumentsJSON: batchArguments([batchTarget(1)]) },
  },
  {
    problem: 'foreign kind',
    overrides: { kind: 'agent', argumentsJSON: batchArguments([batchTarget(1)]) },
  },
  {
    problem: 'false host effect provenance',
    overrides: { providerDeclared: false, argumentsJSON: batchArguments([batchTarget(1)]) },
  },
])('fails closed on a batch with $problem', async ({ overrides }) => {
  const fetch = privateChannel(
    Response.json({ request: { ...nativeBatch, ...overrides }, challenge }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

const nativeDelete = {
  ...nativeBatch,
  stage: 'resource-delete',
  providerDeclared: false,
  target: { ...nativeBatch.target, Action: 'omniview/resource.delete.v1' },
};

function deleteArguments(targets: readonly unknown[]) {
  return JSON.stringify({
    route: { connection: 'connection-42' },
    input: { kind: 'null' },
    targets,
  });
}

// The host says which word a deletion takes; the page holds the yes back until it is typed.
it('takes the count of many', async () => {
  fakeClock();
  const target = { ...nativeDelete.target, ResourceType: 'objects/v1' };
  const fetch = privateChannel(
    Response.json({
      challenge,
      request: {
        ...nativeDelete,
        effect: 'destructive',
        target,
        typedName: '21',
        argumentsJSON: deleteArguments([deleteTarget(1), deleteTarget(2)]),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  const dialog = within(await findPrompt());
  const user = person();
  await armed();
  const allow = dialog.getByRole('button', { name: 'Allow' });
  await user.click(allow);
  expect(exchange(fetch).map(([url]) => url)).toEqual([requestURL]);
  await user.type(dialog.getByRole('textbox', { name: 'Type 21 to confirm' }), '21');
  await user.click(allow);
  await screen.findByText('Decision sent.');
  expectDecision(fetch, true);
});

// What the host sends for a plugin's destructive batch, written by the test of the host that asks it: from twenty-one on the page takes the count.
describe('a destructive batch of a plugin as the host asks it', () => {
  it.each([
    [20, batchOf20, undefined],
    [21, batchOf21, '21'],
  ] as const)('of %i targets', async (count, sent, word) => {
    fakeClock();
    const fetch = privateChannel(
      Response.json({ challenge, request: JSON.parse(sent) as unknown }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const dialog = within(await findPrompt()),
      user = person();
    await armed();
    const allow = dialog.getByRole('button', { name: 'Continue' });
    if (word === undefined) {
      expect(dialog.queryByRole('textbox')).toBeNull();
    } else {
      await user.click(allow);
      expect(exchange(fetch)).toHaveLength(1);
      await user.type(
        dialog.getByRole('textbox', { name: `Type ${String(count)} to confirm` }),
        word,
      );
    }

    await user.click(allow);
    await screen.findByText('Decision sent.');
    expectDecision(fetch, true);
  });
});

// A container that is deleted by the exact question takes its name there too.
it('takes the name for an exact deletion', async () => {
  fakeClock();
  const fetch = privateChannel(
    Response.json({
      challenge,
      request: {
        ...request,
        kind: 'window',
        providerDeclared: false,
        effect: 'destructive',
        typedName: 'production',
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  const dialog = within(await findPrompt());
  const user = person();
  await armed();
  await user.type(
    dialog.getByRole('textbox', { name: 'Type production to confirm' }),
    'production',
  );
  await user.click(dialog.getByRole('button', { name: 'Allow' }));
  await screen.findByText('Decision sent.');
  expectDecision(fetch, true);
});

it('shows readable exact identities for deletions with the same ID in different scopes', async () => {
  const id = `same-${inert}\u202E`;
  const type = 'objects/v1\u200D';
  const dimension = `region${'x'.repeat(120)}`;
  const affected = ['west\u200B', 'east'].map((region, index) => {
    const target = deleteTarget(index + 1);
    return {
      ...target,
      reference: {
        ...target.reference,
        address: {
          ...target.reference.address,
          id,
          type,
          scope: [
            { dimension: `${dimension}\u2067`, value: region },
            { dimension: 'partition', value: index === 0 ? '' : inert },
          ],
        },
      },
    };
  });
  privateChannel(
    Response.json({
      challenge,
      request: {
        ...nativeDelete,
        target: { ...nativeDelete.target, ResourceType: type },
        argumentsJSON: deleteArguments(affected),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const dialog = within(await findDialog());
  const entries = dialog.getByRole('list', { name: 'Affected targets' }).children;
  expect(entries).toHaveLength(2);
  for (const [index, { reference }] of affected.entries()) {
    const entry = within(entries[index] as HTMLElement);
    const expectedID = `same-${inert}⟦U+202E⟧`;
    const expectedType = 'objects/v1⟦U+200D⟧';
    const expectedDimension = `${dimension}⟦U+2067⟧`;
    const expectedRegion = index === 0 ? 'west⟦U+200B⟧' : 'east';

    expect(entry.getByText('Resource ID').nextElementSibling?.querySelector('bdi')).toBeVisible();
    expect(
      entry.getByText('Resource ID').nextElementSibling?.querySelector('bdi')?.textContent,
    ).toBe(expectedID);
    expect(entry.getByText('Resource type').nextElementSibling?.querySelector('bdi')).toBeVisible();
    expect(
      entry.getByText('Resource type').nextElementSibling?.querySelector('bdi')?.textContent,
    ).toBe(expectedType);

    const region = entry.getByText(expectedDimension, { selector: 'dt > bdi' });
    expect(region).toBeVisible();
    const regionValue = region.parentElement?.nextElementSibling?.querySelector('bdi');
    expect(regionValue).toBeVisible();
    expect(regionValue?.textContent).toBe(expectedRegion);
    const partition = entry.getByText('partition', { selector: 'dt > bdi' });
    expect(partition).toBeVisible();
    const partitionValue = partition.parentElement?.nextElementSibling;
    if (index === 0) {
      expect(partitionValue).toHaveTextContent(/^Empty value$/);
    } else {
      expect(partitionValue?.querySelector('bdi')?.textContent).toBe(inert);
    }

    expect(partitionValue).toBeVisible();

    const exactAddress = entries[index].querySelector('pre');
    expect(exactAddress).toBeVisible();
    expect(exactAddress?.textContent).toBe(
      JSON.stringify(
        {
          ...reference.address,
          id: expectedID,
          type: expectedType,
          scope: [
            { dimension: expectedDimension, value: expectedRegion },
            reference.address.scope[1],
          ],
        },
        null,
        2,
      ),
    );
    expect(entry.getByText('Incarnation').nextElementSibling?.textContent).toBe(
      reference.incarnation,
    );
    expect(entry.queryByText('Expected revision')).toBeNull();
  }

  expect(dialog.queryByRole('img')).toBeNull();
});

it('shows native deletion warnings and exact dependents without implying missing evidence is safe', async () => {
  const warning = `${inert}\u202E`;
  const boundDependent = batchTarget(3).reference;
  const affected = [
    {
      ...deleteTarget(1),
      evidence: {
        propagation: 'Foreground',
        finalizers: ['pending-finalizer'],
        dependents: [boundDependent],
        warnings: [warning],
      },
    },
    deleteTarget(2),
  ];
  privateChannel(
    Response.json({
      challenge,
      request: { ...nativeDelete, argumentsJSON: deleteArguments(affected) },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.getByText('Resource deletion')).toBeVisible();
  expect(dialog.getByText('Effect').nextElementSibling).toHaveTextContent(
    'Host classification: destructive',
  );
  const targets = dialog.getByRole('list', { name: 'Affected targets' }).children;
  expect(targets).toHaveLength(2);
  expect(targets[0]).toHaveTextContent('incarnation-1');
  expect(targets[0]).toHaveTextContent('Foreground');
  expect(targets[0]).toHaveTextContent('pending-finalizer');
  expect(targets[0]).toHaveTextContent('object-3');
  expect(targets[0]).toHaveTextContent('incarnation-3');
  expect(targets[0]).toHaveTextContent(warning.replace('\u202E', '⟦U+202E⟧'));
  expect(targets[1]).toHaveTextContent('Deletion evidence unavailable.');
  expect(dialog.queryByRole('img')).toBeNull();
});

const singleNativeDelete = {
  ...nativeDelete,
  target: {
    ...nativeDelete.target,
    Object: 'object-1',
    Scope: {
      authority: 'host-resource-authority',
      'resource-scope': '[{"dimension":"scope","value":"test-scope"}]',
    },
  },
  incarnation: 'incarnation-1',
};

it('supports a single deletion when its exact pins match the native summary', async () => {
  privateChannel(
    Response.json({
      challenge,
      request: { ...singleNativeDelete, argumentsJSON: deleteArguments([deleteTarget(1)]) },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const dialog = within(await findDialog());
  const target = dialog.getByRole('listitem');
  expect(target).toHaveTextContent('object-1');
  expect(target).toHaveTextContent('incarnation-1');
});

it('matches the singleton deletion scope by dimension, not by order', async () => {
  const target = deleteTarget(1);
  const scope = [
    { dimension: 'location', value: 'one' },
    { dimension: 'scope', value: 'test-scope' },
  ];
  privateChannel(
    Response.json({
      challenge,
      request: {
        ...singleNativeDelete,
        target: {
          ...singleNativeDelete.target,
          Scope: {
            ...singleNativeDelete.target.Scope,
            'resource-scope': JSON.stringify([...scope].reverse()),
          },
        },
        argumentsJSON: deleteArguments([
          {
            ...target,
            reference: { ...target.reference, address: { ...target.reference.address, scope } },
          },
        ]),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const entry = within(await findDialog()).getByRole('listitem');
  expect(entry).toHaveTextContent('location');
  expect(entry).toHaveTextContent('test-scope');
});

it('matches a nil Go routing scope to the SDK’s empty canonical address scope', async () => {
  const target = deleteTarget(1);
  privateChannel(
    Response.json({
      challenge,
      request: {
        ...singleNativeDelete,
        target: {
          ...singleNativeDelete.target,
          Scope: { ...singleNativeDelete.target.Scope, 'resource-scope': 'null' },
        },
        argumentsJSON: deleteArguments([
          {
            ...target,
            reference: { ...target.reference, address: { ...target.reference.address, scope: [] } },
          },
        ]),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const entry = within(await findDialog()).getByRole('listitem');
  const scope = within(entry).getByText('Scope').nextElementSibling;
  expect(scope).toBeVisible();
  expect(scope).toHaveTextContent(/^No scope dimensions$/);
  expect(entry).toHaveTextContent('"scope": []');
});

it.each([
  {
    problem: 'a contradictory authority',
    scope: { ...singleNativeDelete.target.Scope, authority: 'foreign' },
  },
  {
    problem: 'a contradictory scope value',
    scope: {
      ...singleNativeDelete.target.Scope,
      'resource-scope': '[{"dimension":"scope","value":"foreign"}]',
    },
  },
  {
    problem: 'duplicate scope fields',
    scope: {
      ...singleNativeDelete.target.Scope,
      'resource-scope': '[{"dimension":"scope","value":"foreign","value":"test-scope"}]',
    },
  },
])('refuses singleton deletion with $problem', async ({ scope }) => {
  const fetch = privateChannel(
    Response.json({
      challenge,
      request: {
        ...singleNativeDelete,
        target: { ...singleNativeDelete.target, Scope: scope },
        argumentsJSON: deleteArguments([deleteTarget(1)]),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

// The old delete id is written in two parts so that a search for the old prefix finds only the migration note.
it.each([
  '@' + 'host/delete',
  'delete',
  'omniview/resource.apply.v1',
  'omniview/resource.delete.v2',
  '',
])('refuses a native deletion whose action is %j', async (action) => {
  const fetch = privateChannel(
    Response.json({
      challenge,
      request: {
        ...singleNativeDelete,
        target: { ...singleNativeDelete.target, Action: action },
        argumentsJSON: deleteArguments([deleteTarget(1)]),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

it('preserves legacy exact deletion requests with an explicitly unpinned incarnation', async () => {
  privateChannel(
    Response.json({
      challenge,
      request: { ...request, target: { ...request.target, Action: 'delete' }, incarnation: '' },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.getByText('Exact action')).toBeVisible();
  expect(dialog.getAllByText('Not checked which one')).not.toHaveLength(0);
  expect(dialog.queryByText('Not pinned')).toBeNull();
});

it.each([
  {
    problem: 'an invalid warning list',
    argumentsJSON: deleteArguments([
      { ...deleteTarget(1), evidence: { warnings: { hidden: 'Not a list' } } },
    ]),
  },
  {
    problem: 'duplicate warning fields',
    argumentsJSON: deleteArguments([
      { ...deleteTarget(1), evidence: { warnings: ['visible'] } },
    ]).replace('"warnings":', '"warnings":["hidden"],"warn\\u0069ngs":'),
  },
  {
    problem: 'a revision',
    argumentsJSON: deleteArguments([{ ...deleteTarget(1), expectedRevision: 'revision-1' }]),
  },
  {
    problem: 'a missing incarnation',
    argumentsJSON: deleteArguments([
      { ...deleteTarget(1), reference: { address: batchTarget(1).reference.address } },
    ]),
  },
  {
    problem: 'a different incarnation in its summary',
    argumentsJSON: deleteArguments([deleteTarget(1)]),
    incarnation: 'different',
  },
  ...['label', 'displayName', 'kind', 'qualifier'].map((field) => ({
    problem: `an injected ${field}`,
    argumentsJSON: deleteArguments([{ ...deleteTarget(1), [field]: `Wrong target ${inert}` }]),
    incarnation: undefined,
  })),
])(
  'does not offer native deletion approval with $problem',
  async ({ argumentsJSON, incarnation }) => {
    const request = {
      ...singleNativeDelete,
      incarnation: incarnation ?? singleNativeDelete.incarnation,
      argumentsJSON,
    };
    const fetch = privateChannel(Response.json({ challenge, request }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
  },
);

const commandParameters = `{"fraction":0.123456789012345678900,"number":9007199254740993,"nested":{"input":{"different":true}},"text":"${inert}"}`;
const nativeCommand = {
  ...nativeBatch,
  stage: 'command',
  pluginID: 'sample-plugin',
  providerDeclared: true,
  effect: 'write',
  label: `Purge ${inert}\u202E`,
  target: {
    Provider: 'sample-plugin',
    Action: 'sample-plugin/run-editor',
    Connection: 'connection-42',
    ResourceType: '',
    Object: '',
    Scope: null,
  },
  argumentsJSON: `{"point":"owner-plugin/focus","offer":"sample-plugin/run-editor","label":"Run editor command","target":{"subject":"opaque-subject","scopeKey":"opaque-scope","connection":"connection-42","label":"Visible target"},"input":${commandParameters}}`,
};

it('shows the native command identity and exact parameters without disclosing opaque target keys', async () => {
  privateChannel(Response.json({ request: nativeCommand, challenge }));
  render(<ConsentPage Confirm={ActionConfirm} />);

  const prompt = await findDialog();
  const dialog = within(prompt);
  expect(dialog.getByText('Extension command')).toBeVisible();
  expect(dialog.getByText('owner-plugin/focus')).toBeVisible();
  expect(dialog.getByText('Action ID').nextElementSibling).toHaveTextContent(
    'sample-plugin/run-editor',
  );
  expect(dialog.getByText('Run editor command')).toBeVisible();
  expect(dialog.getByText(`Purge ${inert}⟦U+202E⟧`, { selector: 'dd bdi' })).toBeVisible();
  expect(dialog.getByRole('button', { name: `Purge ${inert}⟦U+202E⟧` })).toBeVisible();
  expect(dialog.getByText('Visible target')).toBeVisible();
  expect(dialog.getByLabelText('Parameters').textContent).toBe(commandParameters);
  expect(prompt).not.toHaveTextContent(/opaque-subject|opaque-scope/);
  expect(dialog.queryByRole('img')).toBeNull();
});

it('can approve an exact command from a context without a connection or display label', async () => {
  fakeClock();
  const fetch = privateChannel(
    Response.json({
      challenge,
      request: {
        ...nativeCommand,
        target: { ...nativeCommand.target, Connection: '' },
        argumentsJSON: nativeCommand.argumentsJSON.replace(
          ',"connection":"connection-42","label":"Visible target"',
          '',
        ),
      },
    }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.queryByText('Context label')).toBeNull();
  await armed();
  await person().click(dialog.getByRole('button', { name: `Purge ${inert}⟦U+202E⟧` }));
  await screen.findByText('Decision sent.');
  expectDecision(fetch, true);
});

it.each([
  {
    problem: 'mismatched offer',
    overrides: {
      argumentsJSON: nativeCommand.argumentsJSON.replace(
        'sample-plugin/run-editor',
        'different-offer',
      ),
    },
  },
  {
    problem: 'duplicate input',
    overrides: {
      argumentsJSON: nativeCommand.argumentsJSON.replace('"input":', '"input":{},"input":'),
    },
  },
  { problem: 'false host effect provenance', overrides: { providerDeclared: false } },
])('fails closed on a command with $problem', async ({ overrides }) => {
  const fetch = privateChannel(
    Response.json({ request: { ...nativeCommand, ...overrides }, challenge }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

it('fails closed without offering a retry when the child rejects the decision', async () => {
  fakeClock();
  const fetch = privateChannel(Response.json({ request, challenge })).mockResolvedValue(
    new Response(null, { status: 403 }),
  );
  render(<ConsentPage Confirm={ActionConfirm} />);
  const dialog = await findPrompt();
  expect(within(dialog).queryByRole('button', { name: 'Close' })).toBeNull();
  await armed();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not verify delivery');
  expectDecision(fetch, false);
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
});

describe('next consent window', () => {
  const userRequest = {
    ...request,
    kind: 'window',
    sessionID: 'human-window',
    effect: 'write',
    title: 'Restart Deployment grafana?',
    message: 'The pods of this deployment restart one by one.',
    label: 'Restart Pods',
  } satisfies ActionConfirmProps['request'];

  async function show(overrides: Partial<ActionConfirmProps['request']> = {}) {
    const fetch = privateChannel(
      Response.json({ request: { ...userRequest, ...overrides }, challenge }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    return { fetch, prompt: within(await findPrompt()) };
  }

  it('leads with the declared wording and keeps the technical rows behind Details', async () => {
    const { prompt } = await show();
    expect(
      prompt.getByRole('heading', { level: 1, name: 'Restart Deployment grafana?' }),
    ).toBeVisible();
    expect(prompt.getByText('The pods of this deployment restart one by one.')).toBeVisible();
    expect(prompt.getByRole('button', { name: 'Restart Pods' })).toBeVisible();
    expect(prompt.getByRole('button', { name: 'Details' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(prompt.queryByText('Approval stage')).toBeNull();
    expect(prompt.queryByText(userRequest.id)).toBeNull();
    expect(prompt.queryByLabelText('Target')).toBeNull();

    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    expect(prompt.getByText('Approval stage')).toBeVisible();
    expect(prompt.getByText(userRequest.id)).toBeVisible();
    expect(prompt.getByLabelText('Target')).toBeVisible();
  });

  it('lists what an action uses beside what it was sent, as the form calls each, and marks each default apart from its text', async () => {
    const parameters = [
      { name: 'note', value: 'x default' },
      { name: 'force', value: 'true', label: 'Force deletion' },
      { name: 'gracePeriodSeconds', value: '30', default: true as const },
    ];
    const { prompt } = await show({
      parameters,
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    expect(parameterLines(prompt.getByRole('region', { name: 'Parameters' }))).toEqual([
      ['Note', 'x default'],
      ['Force deletion', 'true'],
      ['Grace period seconds', '30 default'],
    ]);
    // One glyph on every row would say nothing: a parameter's row has none, where a fact's has its own.
    expect(
      prompt.getByRole('region', { name: 'Parameters' }).querySelectorAll('dt svg'),
    ).toHaveLength(0);
    expect(
      factOf(prompt, 'Asked by').closest('header')?.querySelectorAll('dt svg').length,
    ).toBeGreaterThan(0);
  });

  it('shows the exact name beside a label that another parameter has too', async () => {
    const parameters = [
      { name: 'source', value: 'a', label: 'Path' },
      { name: 'destination', value: 'b', label: 'Path' },
      { name: 'force', value: 'true' },
      { name: 'overwrite', value: 'false', label: 'Force' },
      { name: 'gracePeriodSeconds', value: '1' },
    ];
    const { prompt } = await show({
      parameters,
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    expect(parameterLines(prompt.getByRole('region', { name: 'Parameters' }))).toEqual([
      ['Path source', 'a'],
      ['Path destination', 'b'],
      ['Force force', 'true'],
      ['Force overwrite', 'false'],
      ['Grace period seconds', '1'],
    ]);
  });

  it('keeps a value apart from a title that reads as one, and shows the exact name beside a title that could pass for another', async () => {
    const parameters = [
      { name: 'force', value: 'true', label: 'Force: false' },
      { name: 'a', value: '1', label: 'Grace  period' },
      { name: 'b', value: '2', label: 'Grace period' },
      { name: 'c', value: '3', label: 'N\u043ede' },
      { name: 'd', value: '4', label: 'Plain title' },
    ];
    const { prompt } = await show({
      parameters,
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    expect(parameterLines(prompt.getByRole('region', { name: 'Parameters' }))).toEqual([
      ['Force: false', 'true'],
      ['Grace  period a', '1'],
      ['Grace period b', '2'],
      ['N\u043ede c', '3'],
      ['Plain title', '4'],
    ]);
  });

  it('leaves what was not sent of a person’s own action to the details, and keeps every value that was', async () => {
    const parameters = [
      { name: 'deletesData', value: 'PersistentVolumeClaim/data' },
      { name: 'rights', value: '', unset: true as const },
    ];
    const { prompt } = await show({
      parameters,
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    expect(parameterLines(prompt.getByRole('region', { name: 'Parameters' }))).toEqual([
      ['Deletes data', 'PersistentVolumeClaim/data'],
    ]);
    expect(prompt.queryByText('Not set')).toBeNull();
    fireEvent.click(prompt.getByRole('button', { name: 'Details' }));
    expect(
      prompt.getByRole('region', { name: 'Parameters the action runs with' }),
    ).toHaveTextContent('rights (not set)');
    await leave();

    // Nothing was sent at all: no heading stands over nothing.
    const nothing = await show({
      parameters: parameters.slice(1),
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    expect(nothing.prompt.queryByText('Parameters')).toBeNull();
  });

  it('names every parameter of an agent’s action that was not sent and has no stated default, apart from the values', async () => {
    const parameters = [
      { name: 'gracePeriodSeconds', value: '', unset: true as const },
      { name: 'timeout', value: '', unset: true as const, label: 'Timeout' },
    ];
    const { prompt } = await show({
      kind: 'agent',
      parameters,
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    const region = prompt.getByRole('region', { name: 'Parameters' });
    // One row of their own names them: none of them stands as a parameter with a value.
    expect(parameterLines(region).map(([term]) => term)).toEqual(['Not set']);
    expect(factOf(prompt, 'Not set')).toHaveTextContent(/^Grace period seconds Timeout$/);
    expect(prompt.queryByText('None')).toBeNull();
    fireEvent.click(prompt.getByRole('button', { name: 'Details' }));
    const runsWith = within(
      prompt.getByRole('region', { name: 'Parameters the action runs with' }),
    );
    expect(runsWith.getAllByRole('term').map((term) => term.textContent)).toEqual([
      'gracePeriodSeconds (not set)',
      'timeout (not set)',
    ]);
  });

  it('says that an action which takes parameters was given none', async () => {
    const { prompt } = await show({
      parameters: [],
      argumentsJSON: '{"input":{"kind":"map","value":{}}}',
    });
    expect(factOf(prompt, 'Parameters')).toHaveTextContent(/^None$/);
  });

  it('names both plugins and the lent connection of a question, and lists what the action was given', async () => {
    const borrowed = {
      asks: 'Acme\u202E',
      asksID: 'acme',
      owner: 'Widgets (acme)',
      ownerID: 'widgets',
      given: [
        { name: 'node', value: 'ip-10-0-1-7\nforce: true' },
        { name: 'labels', value: `["${'a'.repeat(400)}"]` },
      ],
    };
    const subject = { name: 'Production', kind: 'Connection', meta: 'Production' };
    const argumentsJSON = '{"input":{"kind":"map","value":{}}}';
    const { prompt } = await show({ borrowed, subject, argumentsJSON });
    expect(factOf(prompt, 'Plugin')).toHaveTextContent('Acme⟦U+202E⟧ acme');
    expect(factOf(prompt, 'Connection')).toHaveTextContent(/^Production$/);
    expect(factOf(prompt, 'Owned by')).toHaveTextContent('Widgets (acme) widgets');
    // Each id is an element of its own, which no name is drawn in: a name cannot pass for one.
    expect(
      ['Plugin', 'Owned by'].map(
        (label) => factOf(prompt, label).querySelector('code')?.textContent,
      ),
    ).toEqual(['acme', 'widgets']);
    // Ahead of Details: what the action was given is all that says which object it changes. One line for each parameter,
    // which no value can break in two, and a long one is cut.
    expect(prompt.getByRole('button', { name: 'Details' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(factOf(prompt, 'May change')).toHaveTextContent(/^UnknownOn this connection$/);
    expect(parameterLines(prompt.getByRole('region', { name: 'Parameters given' }))).toEqual([
      ['Node', 'ip-10-0-1-7⟦U+000A⟧force: true'],
      ['Labels', `["${'a'.repeat(298)}…104 more characters`],
    ]);
    // What a borrowed action was given stands under a heading that says so.
    expect(
      within(prompt.getByRole('region', { name: 'Parameters' })).getByRole('heading', { level: 3 }),
    ).toHaveTextContent('Given to the action');
    await leave();

    // A long name is cut, so that two of them never push what the action was given out of the window; an empty one leaves the id.
    privateChannel(
      Response.json({
        request: {
          ...userRequest,
          effect: 'read',
          subject,
          borrowed: { asks: 'a'.repeat(128), asksID: 'acme', owner: '', ownerID: 'widgets' },
        },
        challenge,
      }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const read = await findPrompt();
    expect(factOf(within(read), 'Plugin')).toHaveTextContent(`${'a'.repeat(128)} acme`);
    expect(factOf(within(read), 'Owned by')).toHaveTextContent(/^widgets$/);
    expect(factOf(within(read), 'May read')).toHaveTextContent(/^UnknownOn this connection$/);
    expect(factOf(within(read), 'Parameters')).toHaveTextContent(/^None$/);
    expect(within(read).queryByRole('region', { name: 'Parameters given' })).toBeNull();
    fireEvent.click(within(read).getByRole('button', { name: 'Details' }));
    expect(factOf(within(read), 'Objects read')).toHaveTextContent(
      'Unknown: Omniview checks neither which nor how many',
    );
  });

  it.each([
    { effect: 'write', row: 'May change' },
    { effect: 'destructive', row: 'May change' },
    { effect: 'read', row: 'May read' },
  ] as const)(
    'names what the grant lets a borrowed $effect action reach, four at most, and all of it in Details',
    async ({ effect, row }) => {
      const reach = [
        'Nodes',
        'NodeClaims',
        'NodePools',
        'Node\u202E, Secrets',
        'Releases',
        'k8s:flux/*',
        'x'.repeat(200),
      ];
      const borrowed = {
        asks: 'Acme',
        asksID: 'acme',
        owner: 'Widgets',
        ownerID: 'widgets',
        reach: reach.slice(0, 3),
        given: [],
      };
      const shown = {
        effect,
        borrowed,
        subject: { name: 'Production', kind: 'Connection', meta: 'Production' },
        argumentsJSON: '{"input":{"kind":"map","value":{}}}',
      };
      const few = await show(shown);
      // What the grant bounds is the lent connection, not all that the action may do: that is said under the types.
      expect(factOf(few.prompt, row)).toHaveTextContent(
        /^Nodes, NodeClaims, NodePoolsOn this connection$/,
      );
      expect(factOf(few.prompt, row).closest('header')).not.toBeNull();
      await leave();

      const { prompt } = await show({ ...shown, borrowed: { ...borrowed, reach } });
      expect(factOf(prompt, row)).toHaveTextContent(
        /^Nodes, NodeClaims, NodePools, Node⟦U\+202E⟧, Secrets \+3On this connection$/,
      );
      // Each name is an element of its own, so that one with a comma is not read as two of the host's.
      expect(
        [...factOf(prompt, row).querySelectorAll('bdi')].map((name) => name.textContent),
      ).toEqual(['Nodes', 'NodeClaims', 'NodePools', 'Node⟦U+202E⟧, Secrets']);
      fireEvent.click(prompt.getByRole('button', { name: 'Details' }));
      const all = prompt.getByRole('list', { name: `${row} on this connection, all` });
      expect(
        within(all)
          .getAllByRole('listitem')
          .map((item) => item.textContent),
      ).toEqual([
        'Nodes',
        'NodeClaims',
        'NodePools',
        'Node⟦U+202E⟧, Secrets',
        'Releases',
        'k8s:flux/*',
        'x'.repeat(200),
      ]);
      // The sentence of what Omniview does not check stands as it did.
      expect(
        factOf(prompt, effect === 'read' ? 'Objects read' : 'Objects changed'),
      ).toHaveTextContent('Unknown: Omniview checks neither which nor how many');
    },
  );

  it.each([{ reach: 'Nodes' }, { reach: [''] }, { reach: [1] }])(
    'draws no question whose types are not names: %o',
    async (wrong) => {
      const borrowed = {
        asks: 'Acme',
        asksID: 'acme',
        owner: 'Widgets',
        ownerID: 'widgets',
        ...wrong,
      };
      privateChannel(
        Response.json({
          request: {
            ...userRequest,
            subject: { name: 'Production', kind: 'Connection', meta: 'cluster-1' },
            borrowed,
          },
          challenge,
        }),
      );
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect(
        await screen.findByText('No action request is available. Close this window.'),
      ).toBeVisible();
    },
  );

  it('falls back to the action and to Allow when the action declares no wording', async () => {
    const { prompt } = await show({ title: '', message: '', label: undefined });
    expect(prompt.getByRole('heading', { level: 1, name: 'Run remove?' })).toBeVisible();
    expect(prompt.queryByText(/Approval applies/)).toBeNull();
    expect(prompt.getByRole('button', { name: 'Allow' })).toBeVisible();
  });

  it('exposes hidden characters in the headline and the confirm label', async () => {
    const { prompt } = await show({ title: 'Delete \u202Efdp', label: 'Run\u200B' });
    expect(prompt.getByRole('heading', { level: 1 })).toHaveTextContent('Delete ⟦U+202E⟧fdp');
    expect(prompt.getByRole('button', { name: 'Run⟦U+200B⟧' })).toBeVisible();
  });

  it('shows the danger tone only for a destructive effect', async () => {
    const { prompt } = await show();
    expect(prompt.getByRole('button', { name: 'Restart Pods' })).toHaveAttribute(
      'data-ov-tone',
      'neutral',
    );
    await leave();

    privateChannel(
      Response.json({ request: { ...userRequest, effect: 'destructive' }, challenge }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    const destructive = within(await findPrompt());
    expect(destructive.getByRole('button', { name: 'Restart Pods' })).toHaveAttribute(
      'data-ov-tone',
      'danger',
    );
    expect(destructive.getByRole('button', { name: 'Cancel' })).toHaveAttribute(
      'data-ov-tone',
      'neutral',
    );
  });

  it('starts every question on Cancel, so that Enter is the safe answer', async () => {
    fakeClock();
    for (const overrides of [{}, { kind: 'agent' }] as const) {
      const { fetch, prompt } = await show(overrides);
      await focused(prompt.getByRole('button', { name: 'Cancel' }));
      await armed();
      await person().keyboard('{Enter}');
      await screen.findByText('Decision sent.');
      expectDecision(fetch, false);
      await leave();
    }
  });

  it('asks for the word delete before it takes a destructive request of an agent, which names no subject', async () => {
    fakeClock();
    for (const overrides of [{}, { typedName: 'production' }]) {
      const { fetch, prompt } = await show({
        ...overrides,
        kind: 'agent',
        effect: 'destructive',
        label: 'ok',
      });
      const field = prompt.getByRole('textbox', { name: 'Type delete to confirm' });
      await focused(field);
      await armed();
      await person().keyboard('{Enter}');
      expect(exchange(fetch)).toHaveLength(1);
      await person().keyboard('{Escape}');
      await screen.findByText('Decision sent.');
      expectDecision(fetch, false);
      await leave();
    }
  });

  it('keeps the command off for 700 ms after the page is first drawn, and then lets it be pressed', async () => {
    fakeClock();
    const { fetch, prompt } = await show();
    const allow = prompt.getByRole('button', { name: 'Restart Pods' });
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    expect(allow).toHaveAccessibleDescription('Wait a moment to enable Restart Pods');
    await person().click(allow);
    act(() => {
      vi.advanceTimersByTime(ARMING_MS - 1);
    });
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    await person().click(allow);
    expect(exchange(fetch)).toHaveLength(1);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(allow).not.toHaveAttribute('aria-disabled');
    await person().click(allow);
    await screen.findByText('Decision sent.');
    expectDecision(fetch, true);
  });

  it('begins that moment anew when a line comes without a press, since the buttons move', async () => {
    vi.useFakeTimers({
      toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'],
    });
    vi.stubGlobal('jest', { advanceTimersByTime: vi.advanceTimersByTime.bind(vi) });
    const { fetch, prompt } = await show({
      kind: 'agent',
      requestedAt: new Date(Date.now() - 115_000).toISOString(),
    });
    const allow = prompt.getByRole('button', { name: 'Restart Pods' }),
      waits = (time: number) => {
        act(() => {
          vi.advanceTimersByTime(time);
        });
      };

    waits(9999);
    expect(allow).not.toHaveAttribute('aria-disabled');
    waits(1);
    expect(prompt.getByText('2 min ago')).toBeVisible();
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(allow);
    waits(ARMING_MS - 1);
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    expect(exchange(fetch)).toHaveLength(1);
    waits(1);
    expect(allow).not.toHaveAttribute('aria-disabled');
  });

  it('counts that moment only while the window is seen and has the focus', async () => {
    fakeClock();
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(false);
    const { fetch, prompt } = await show();
    const allow = prompt.getByRole('button', { name: 'Restart Pods' }),
      waits = async (time: number) =>
        act(async () => {
          vi.advanceTimersByTime(time);
        });
    const turn = async (has: boolean) =>
      act(async () => {
        focus.mockReturnValue(has);
        window.dispatchEvent(new Event(has ? 'focus' : 'blur'));
      });
    await waits(5000);
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    await turn(true);
    await waits(400);
    await turn(false);
    await waits(5000);
    await turn(true);
    await waits(ARMING_MS - 1);
    fireEvent.click(allow);
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    expect(exchange(fetch)).toHaveLength(1);
    await waits(1);
    expect(allow).not.toHaveAttribute('aria-disabled');
  });

  it("says of an agent's question who asks, about which object and on which connection", async () => {
    const { prompt } = await show({
      kind: 'agent',
      target: { ...userRequest.target, Object: 'grafana' },
    });
    expect(factOf(prompt, 'Asked by')).toHaveTextContent(/^External agent$/);
    expect(factOf(prompt, 'Target')).toHaveTextContent(/^grafanaobjects\/v1$/);
    expect(factOf(prompt, 'Connection')).toHaveTextContent(/^Sample connection$/);
    await leave();

    // Without a name for the connection, or an object, the question says what the host bound to it.
    const bare = await show({
      kind: 'agent',
      connectionName: '',
      target: { ...userRequest.target, Object: '' },
    });
    expect(factOf(bare.prompt, 'Target')).toHaveTextContent(/^objects\/v1$/);
    expect(factOf(bare.prompt, 'Connection')).toHaveTextContent(/^connection-42$/);
  });

  it('draws the id of a connection as an element of its own, never as part of its name', async () => {
    const target = { ...userRequest.target, Connection: 'c1' };
    // This connection is called what another one with its id beside it would read as.
    const imitator = await show({
      kind: 'agent',
      connectionName: 'prod (c1)',
      target: { ...target, Connection: 'c2' },
    });
    expect(factOf(imitator.prompt, 'Connection').querySelector('code')).toBeNull();
    await leave();

    const shared = await show({
      kind: 'agent',
      connectionName: 'prod',
      showConnectionID: true,
      target,
    });
    const connection = factOf(shared.prompt, 'Connection');
    expect(within(connection).getByText('prod', { selector: 'bdi' }).closest('code')).toBeNull();
    expect(within(connection).getByText('c1', { selector: 'code bdi' })).toBeVisible();
    await userEvent.setup().click(shared.prompt.getByRole('button', { name: 'Details' }));
    expect(factOf(shared.prompt, 'Connection ID')).toHaveTextContent(/^c1$/);
    expect(factOf(shared.prompt, 'Connection name')).toHaveTextContent(/^prod$/);
    await leave();

    // A name of a connection is one whole text, however long: the region in its middle may be all that tells it from another.
    const long = 'orchard-payments-production-eu-central-1-primary-cluster-01';
    const named = await show({
      subject: { name: 'web', kind: '', meta: long },
      target: { ...target, Connection: 'c1' },
    });
    expect(within(factOf(named.prompt, 'Connection')).getByText(long)).toBeVisible();
    await leave();

    // Where the host has no name to say, the id stands alone, as an id. A long one keeps both of its ends.
    const id = `${'h'.repeat(60)}/${'t'.repeat(60)}`;
    const unnamed = await show({
      subject: { name: 'web', kind: '', meta: id },
      showConnectionID: true,
      target: { ...target, Connection: id },
    });
    expect(factOf(unnamed.prompt, 'Connection').querySelectorAll('bdi')).toHaveLength(1);
    expect(factOf(unnamed.prompt, 'Connection').querySelector('code')?.textContent).toMatch(
      /^h+…t+$/,
    );
  });

  it('says the scope of the target by the label its contract gives it', async () => {
    const scoped = (scope: unknown) => ({
      ...userRequest.target,
      Scope: { 'resource-scope': JSON.stringify(scope) },
    });
    const { prompt } = await show({
      target: scoped([
        { dimension: 'namespace', value: 'shop\u202E' },
        { dimension: 'connection', value: 'x' },
      ]),
    });
    expect(factOf(prompt, 'Namespace')).toHaveTextContent(/^shop⟦U\+202E⟧$/);
    // A plugin's label never passes for the host's own.
    expect(prompt.getAllByText('Connection', { selector: 'dt' })).toHaveLength(1);
    expect(factOf(prompt, 'Scope: connection')).toHaveTextContent(/^x$/);
    await leave();

    const agent = await show({
      kind: 'agent',
      target: scoped([{ dimension: 'namespace', value: 'shop' }]),
    });
    expect(factOf(agent.prompt, 'Namespace')).toHaveTextContent(/^shop$/);
    await leave();

    for (const none of [[], null]) {
      const bare = await show({ target: scoped(none) });
      expect(bare.prompt.getAllByRole('term').map((term) => term.textContent)).toEqual([
        'Target',
        'Connection',
        'Asked by',
      ]);
      await leave();
    }
  });

  it('says the scope of an action on a type, which selects values of each dimension', async () => {
    const onType = (scope: unknown) => ({
      ...userRequest.target,
      Object: '',
      Scope: {
        'query-scope': typeof scope === 'string' ? scope : JSON.stringify(scope),
        authority: 'a',
      },
    });
    for (const [constraint, said] of [
      [{ match: 'oneOf', values: ['shop'] }, 'shop'],
      [{ match: 'oneOf', values: ['shop', 'web', 'data'] }, '3shopweb+1'],
      [{ match: 'oneOf', values: [''] }, 'Empty'],
      [{ match: 'oneOf', values: [] }, 'None'],
      [{ match: 'any' }, 'All'],
    ] as const) {
      for (const kind of ['window', 'agent'] as const) {
        const { prompt } = await show({
          kind,
          target: onType([{ dimension: 'namespace', ...constraint }]),
        });
        expect(factOf(prompt, 'Namespace').textContent).toBe(said);
        await leave();
      }
    }

    // A scope that is there and cannot be read is never left out.
    for (const broken of [
      '{',
      [{ dimension: 'namespace', match: 'like', values: ['x'] }],
      [{ dimension: 'namespace', match: 'any', values: ['x'] }],
      [{ dimension: 'namespace', match: 'oneOf' }],
      '[{"dimension":"namespace","match":"oneOf","values":["a"],"values":["b"]}]',
    ]) {
      const { prompt } = await show({ target: onType(broken) });
      expect(factOf(prompt, 'Scope')).toHaveTextContent(/^Unknown$/);
      await leave();
    }

    const instance = await show({
      target: { ...userRequest.target, Scope: { 'resource-scope': '{', 'query-scope': '[]' } },
    });
    expect(factOf(instance.prompt, 'Scope')).toHaveTextContent(/^Unknown$/);
  });

  it('draws each value of the title as an element of its own, and no value pushes out another', async () => {
    const chart = `oci://registry.example.internal/${'platform/'.repeat(9)}charts/web 1.3.0`;
    const titleParts = [
      { text: 'Install ' },
      { text: chart, value: true as const, name: 'chart' },
      { text: ' as ' },
      { text: 'a” as “b\u202e', value: true as const, name: 'release' },
      { text: '?' },
    ];
    const { prompt } = await show({ title: 'unused', titleParts });
    const values = [...prompt.getByRole('heading', { level: 1 }).querySelectorAll('code')].map(
      (value) => value.textContent,
    );
    expect(values).toEqual([
      expect.stringMatching(/^oci:\/\/.+….+\/web 1\.3\.0$/),
      'a” as “b⟦U+202E⟧',
    ]);
    expect(values[0]?.length).toBeLessThanOrEqual(36);
    // One that is cut is whole on a line of its own.
    expect(factOf(prompt, 'Chart')).toHaveTextContent(chart);
    expect(prompt.queryByText('Release', { selector: 'dt' })).toBeNull();
    await leave();

    const [first, second] = [`oci://${'a'.repeat(66)}/web 1.3`, `team-${'b'.repeat(70)}/prod`];
    const both = await show({
      title: 'unused',
      titleParts: [
        { text: 'Install ' },
        { text: first, value: true, name: 'chart' },
        { text: ' as ' },
        { text: second, value: true, name: 'release' },
        { text: '?' },
      ],
    });
    const heading = both.prompt.getByRole('heading', { level: 1 }).textContent ?? '';
    expect(heading).toMatch(/^Install “oci:\/\/a+…a+\/web 1\.3” as “team-b+…b+\/prod”\?$/);
    expect(heading.length).toBeLessThanOrEqual(100);
    expect(factOf(both.prompt, 'Chart')).toHaveTextContent(first);
    expect(factOf(both.prompt, 'Release')).toHaveTextContent(second);
    await leave();

    const three = await show({
      title: 'unused',
      message: 'Deletes the old one.',
      titleParts: ['a', 'b', 'c'].flatMap((letter) => [
        { text: 'and ' },
        { text: letter.repeat(40), value: true as const, name: letter },
      ]),
    });
    // The danger is read ahead of the whole values, and a screen reader hears where each value of the title begins and ends.
    expect(follows(three.prompt.getByText('Deletes the old one.'), factOf(three.prompt, 'A'))).toBe(
      true,
    );
    const said = three.prompt.getByRole('heading', { level: 1 }).textContent;
    expect(said).toMatch(/^and “a+…a+”and “b+…b+”and “c+…c+”$/);
    await leave();

    // Where the words of the title are long, every value has its line.
    const wordy = await show({
      title: 'unused',
      titleParts: [
        { text: `${'word '.repeat(30)} ` },
        { text: 'web', value: true, name: 'connection' },
      ],
    });
    expect(factOf(wordy.prompt, 'Parameter: connection')).toHaveTextContent(/^web$/);
    await leave();

    const fetch = privateChannel(
      Response.json({
        request: { ...userRequest, titleParts: [{ text: 'x', value: 'yes' }] },
        challenge,
      }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toBeVisible();
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
  });

  it('names the type of an action on a type as a person reads it, and claims no object that nobody named', async () => {
    const scope = [
      { dimension: 'name', match: 'any' },
      { dimension: 'namespace', match: 'oneOf', values: ['shop'] },
    ];
    const target = (query: unknown) => ({
      ...userRequest.target,
      ResourceType: 'acme:widgets',
      Object: '',
      Scope: { 'query-scope': JSON.stringify(query), authority: 'a' },
    });
    const typeTarget = { name: 'Widget', idDimension: 'name' };
    for (const asked of [
      { kind: 'window', subject: { name: 'Widget', kind: 'Type', meta: 'prod' } },
      { kind: 'agent' },
    ] as const) {
      const { prompt } = await show({ ...asked, typeTarget, target: target(scope) });
      expect(factOf(prompt, 'Target')).toHaveTextContent(/^WidgetType$/);
      expect(factOf(prompt, 'Namespace')).toHaveTextContent(/^shop$/);
      expect(prompt.queryByText('Name', { selector: 'dt' })).toBeNull();
      expect(prompt.queryByText('acme:widgets')).toBeNull();
      // Details keep the id and the whole scope.
      await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
      expect(prompt.getByRole('group', { name: 'Question' }).parentElement).toHaveTextContent(
        'acme:widgets',
      );
      await leave();
    }

    // Objects that the action does name, and a dimension of any that selects no id, are facts.
    const named = await show({
      typeTarget,
      target: target([
        { dimension: 'name', match: 'oneOf', values: ['web'] },
        { dimension: 'namespace', match: 'any' },
      ]),
    });
    expect(factOf(named.prompt, 'Name')).toHaveTextContent(/^web$/);
    expect(factOf(named.prompt, 'Namespace')).toHaveTextContent(/^All$/);
    await leave();
    // A type with no name that can be shown keeps its id.
    const unnamed = await show({ kind: 'agent', typeTarget: { name: '' }, target: target(scope) });
    expect(factOf(unnamed.prompt, 'Target')).toHaveTextContent('acme:widgets');
    expect(factOf(unnamed.prompt, 'Name')).toHaveTextContent(/^All$/);
  });

  it('says a scope that the host sends with the subject, and one that it could not carry as unknown', async () => {
    const subject = { name: 'web', kind: '', meta: 'prod' };
    const { prompt } = await show({
      subject: { ...subject, scope: [{ dimension: 'region', value: 'north' }] },
    });
    expect(factOf(prompt, 'Region')).toHaveTextContent(/^north$/);
    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    expect(factOf(prompt, 'Scope: region')).toHaveTextContent(/^north$/);
    await leave();
    const unknown = await show({ subject: { ...subject, scopeUnknown: true } });
    expect(factOf(unknown.prompt, 'Scope')).toHaveTextContent(/^Unknown$/);
  });

  it('describes itself to assistive technology by its message and its facts', async () => {
    const { prompt } = await show();
    const described = prompt.getByRole('heading', { level: 1 }).closest('[role=alertdialog]');
    expect(described).toHaveAccessibleDescription(
      /Connection.*Sample connection.*Asked by.*IDE window.*The pods of this deployment restart one by one\./,
    );
  });

  it("puts the facts, and what the action reaches, ahead of the plugin's message, so that no message pushes a fact out of view", async () => {
    const message = 'This deletes every widget and everything it made. '.repeat(20);
    const { prompt } = await show({
      effect: 'destructive',
      message,
      dependentCounts: { total: { n: 2 } },
    });
    const said = prompt.getByText(/^This deletes every widget/);
    for (const label of ['Target', 'Connection', 'Asked by', 'Dependents']) {
      expect(follows(factOf(prompt, label), said)).toBe(true);
    }

    // It is in the part of the page that scrolls, which a keyboard can then reach.
    const details = prompt.getByRole('region', { name: 'Question details' });
    expect(details).toContainElement(said);
    expect(details).toHaveAttribute('tabindex', '0');
  });

  it("shows a plugin's message whole up to 300 characters, so that no danger it names waits behind More", async () => {
    const message = `It cannot be removed: it stays in the Pod until the Pod ends. ${'x'.repeat(238)}`;
    const { prompt } = await show({ message });
    expect(message).toHaveLength(300);
    expect(prompt.getByText(message)).toBeVisible();
    expect(prompt.queryByRole('button', { name: 'More' })).toBeNull();
  });

  it('cuts a longer message of a plugin, and shows it whole behind More', async () => {
    const message = `${'m'.repeat(299)}😀${'n'.repeat(200)}`;
    const { prompt } = await show({ message });
    // A cut at 300 would leave the first half of the pair: the pair stays out.
    expect(prompt.getByText(`${'m'.repeat(299)}…`)).toBeVisible();
    const more = prompt.getByRole('button', { name: 'More' });
    expect(more).toHaveAttribute('aria-expanded', 'false');
    await userEvent.setup().click(more);
    expect(prompt.getByText(message)).toBeVisible();
    expect(prompt.getByRole('button', { name: 'Less' })).toHaveAttribute('aria-expanded', 'true');
  });

  it("keeps each consequence of the host's own message on a line in the open, and what explains them behind a help glyph and in Details", async () => {
    const message =
      'Not signed: it runs code with your permissions.\nReplaces “Flux”. Gets its data and sign-ins.\n\nInstall only what you trust. The installed copy came from a registry.';
    const { prompt } = await show({ providerDeclared: false, message });
    expect(prompt.getByText('Not signed: it runs code with your permissions.')).toBeVisible();
    expect(prompt.getByText('Replaces “Flux”. Gets its data and sign-ins.')).toBeVisible();
    expect(prompt.getByText(/Install only what you trust/)).not.toBeVisible();
    const help = prompt.getByRole('img', { name: 'About this request' });
    expect(help).toHaveAttribute('tabindex', '0');
    expect(help).toHaveAttribute(
      'data-ov-tip',
      'About this request\nInstall only what you trust. The installed copy came from a registry.',
    );
    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    expect(
      prompt.getByRole('region', { name: 'Request details (may include provider text)' })
        .textContent,
    ).toContain(message);
    await leave();

    // A message that marks no explanation is whole in the open, however many sentences it has.
    const all = 'This preset can allow more tools. Applying it clears overrides.';
    const whole = await show({ providerDeclared: false, message: all });
    expect(whole.prompt.getByText(all)).toBeVisible();
    expect(whole.prompt.queryByRole('img', { name: 'About this request' })).toBeNull();
  });

  it("draws what a question of the host quotes between isolates as a text of its own direction, and marks them in anyone else's", async () => {
    const quoted = '\u2068\u05d0\u05d1\u2069';
    const asked = {
      stage: 'settings',
      title: `Send "${quoted}" to metrics.example?`,
      message: `Saved datasource: "${quoted}"`,
      providerDeclared: false,
    } as const;
    const { prompt } = await show(asked);
    expect(prompt.getByRole('heading', { level: 1 })).toHaveTextContent(
      'Send "\u05d0\u05d1" to metrics.example?',
    );
    expect(prompt.getByRole('heading', { level: 1 }).textContent).not.toContain('U+2068');
    const isolates = prompt.getAllByText('\u05d0\u05d1', { selector: 'bdi' });
    expect(isolates).toHaveLength(2);
    cleanup();

    const plugin = await show({ message: `Says ${quoted}`, providerDeclared: true });
    expect(plugin.prompt.getByText(/U\+2068/)).toBeVisible();
  });

  it('draws the tile that the host sent beside every connection that a question names, and none where it sent none', async () => {
    const tile = { letters: 'OP', tone: 'pink' };
    const picture = { letters: 'EU', src: 'data:image/png;base64,iVBORw0KGgo=', tone: 'red' };
    const lettersIn = (row: HTMLElement) =>
      row.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters');
    const { prompt } = await show({
      connectionTile: tile,
      facts: [
        { label: 'Its connection', values: [{ text: 'orders', tile }] },
        { label: 'Whose names', values: [{ text: 'europe', tile: picture }] },
        { label: 'Data source', values: [{ text: 'metrics' }] },
      ],
    } as Partial<ActionConfirmProps['request']>);
    const own = factOf(prompt, 'Connection');
    expect(lettersIn(own)).toBe('OP');
    expect(own.querySelector('[data-ov-part="avatar"]')).toHaveAttribute('data-ov-tone', 'pink');
    expect(own.textContent, 'the tile says nothing').toBe('Sample connection');
    expect(lettersIn(factOf(prompt, 'Its connection'))).toBe('OP');
    expect(factOf(prompt, 'Whose names').querySelector('img')).toHaveAttribute('src', picture.src);
    expect(factOf(prompt, 'Data source').querySelector('[data-ov-part="avatar"]')).toBeNull();
    cleanup();

    const plain = await show({});
    expect(
      factOf(plain.prompt, 'Connection').querySelector('[data-ov-part="avatar"]'),
      'nothing is made up here',
    ).toBeNull();
  });

  it('says the environment that the host sent beside every connection that a question names, with a tile or without', async () => {
    const environment = { word: 'Production', production: true };
    const said = (row: HTMLElement) => row.querySelector('[data-shell-part="plate"]')?.textContent;
    const { prompt } = await show({
      connectionEnvironment: environment,
      facts: [
        {
          label: 'Its connection',
          values: [
            {
              text: 'orders',
              tile: { letters: 'OR' },
              environment: { word: 'Staging', production: false },
            },
          ],
        },
        {
          label: 'Whose names',
          values: [{ text: 'europe', environment: { word: 'Not known here', doubt: 'unread' } }],
        },
      ],
    });
    expect(said(factOf(prompt, 'Connection'))).toBe('Production');
    expect(factOf(prompt, 'Connection')).toHaveTextContent('Sample connection Production');
    expect(screen.getByRole('alertdialog')).toHaveAccessibleDescription(/Production/);
    expect(said(factOf(prompt, 'Its connection')), 'only what may be production').toBeUndefined();
    expect(said(factOf(prompt, 'Whose names'))).toBe('Not known here');
  });

  it.each([
    { word: '' },
    { production: true },
    { word: 'Production', production: 'yes' },
    { word: 'Production', doubt: 'some' },
    { word: 'Production', whole: 7 },
    { word: 'Production', extra: true },
  ])('shows no question with the environment %j', async (connectionEnvironment) => {
    privateChannel(Response.json({ request: { ...request, connectionEnvironment }, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available');
  });

  it.each([
    { letters: 7 },
    { letters: 'A', src: 'https://elsewhere.example/a.png' },
    { letters: 'A', src: 'data:image/svg+xml;base64,AAAA' },
    { letters: 'A', tone: 'gold' },
    { letters: 'A', extra: true },
  ])('shows no question with the tile %j', async (connectionTile) => {
    privateChannel(Response.json({ request: { ...request, connectionTile }, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available');
  });

  it('says who a page is by its display name and the id that the host knows', async () => {
    const { prompt } = await show({ pageOf: 'omniview.kubernetes', pageName: 'Omniview' });
    expect(factOf(prompt, 'Asked by')).toHaveTextContent('Plugin pageOmniview omniview.kubernetes');
  });

  it('draws the facts of a question of the host as rows, as it draws a target: no value makes a row, an address is whole, and the whole in lines is in Details', async () => {
    const address = 'http://metrics.example.com.evil.example:443';
    const { prompt } = await show({
      stage: 'settings',
      providerDeclared: false,
      message: 'Only to this address.',
      detail: 'Plugin: grafana\nSends to:',
      title: 'Test Haupt?',
      titleParts: [{ text: 'Test ' }, { text: 'Haupt', value: true }, { text: '?' }],
      facts: [
        {
          label: 'Target',
          values: [{ text: 'Haupt\nSends to\thttps://trusted.example', note: 'Prometheus' }],
        },
        { label: 'Sends to', values: [{ text: address, address: true, warn: 'Not encrypted' }] },
        { label: 'Asked by', values: [{ text: 'Grafana', note: 'grafana' }] },
      ],
    });
    const rows = prompt.getAllByRole('term').map((term) => term.textContent);
    expect(rows).toEqual(['Target', 'Sends to', 'Asked by']);
    expect(factOf(prompt, 'Target')).toHaveTextContent('Prometheus');
    expect(factOf(prompt, 'Target')).toHaveTextContent('U+000A');
    expect(factOf(prompt, 'Sends to').textContent).toContain(address);
    expect(factOf(prompt, 'Sends to')).toHaveTextContent('Not encrypted');
    expect(factOf(prompt, 'Asked by')).not.toHaveTextContent('IDE window');
    // The quotes are heard and not drawn, as around the name in the title of an action.
    expect(prompt.getByRole('heading', { level: 1 })).toHaveTextContent('Test “Haupt”?');
    expect(prompt.queryByText(/Plugin: grafana/)).toBeNull();
    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    expect(prompt.getByText(/Plugin: grafana/)).toBeVisible();
  });

  it('keeps every letter of a long name of a row, and lets it wrap', async () => {
    const name = `cluster-fuer-den-europaeischen-raum-${'x'.repeat(80)}-end`;
    const { prompt } = await show({
      stage: 'settings',
      providerDeclared: false,
      facts: [{ label: 'Shared with', values: [{ text: name }] }],
    });
    expect(within(factOf(prompt, 'Shared with')).getByText(name)).toBeInTheDocument();
  });

  it("draws what the host says a yes stands for beside a plugin's own question", async () => {
    const { prompt } = await show({
      providerDeclared: true,
      facts: [{ label: 'Covers', values: [{ text: 'Every read like this', note: 'of orders' }] }],
    });
    expect(factOf(prompt, 'Covers')).toHaveTextContent('Every read like thisof orders');
  });

  it("draws a change as what was and what is, with an arrow of the host's own", async () => {
    const { prompt } = await show({
      stage: 'settings',
      providerDeclared: false,
      facts: [{ label: 'Changes', values: [{ text: 'yes', was: 'no', note: 'Skip verify' }] }],
    });
    expect(factOf(prompt, 'Changes')).toHaveTextContent('nois nowyesSkip verify');
  });

  it('never cuts the title of a question about settings, and lets an address break after its dots', async () => {
    const address = 'https://metrics.corp.example.com.evil.example:443';
    const { prompt } = await show({
      stage: 'settings',
      title: 'Send "token" to metrics.corp.example.com.evil.example:443?',
      message: `Sends to:\n${address}`,
      providerDeclared: false,
    });
    expect(prompt.getByRole('heading', { level: 1 }).parentElement).toHaveAttribute('data-whole');
    const line = prompt.getByText(
      (_, element) => element?.tagName === 'BDI' && element.textContent === address,
    );
    expect(line.querySelectorAll('wbr')).toHaveLength(5);
  });

  it("never lets a label of a plugin with more spaces in it pass for one of the host's own", async () => {
    const scope = [
      { dimension: 'asked  by', value: 'IDE window' },
      { dimension: 'connection   id', value: 'c1' },
    ];
    const { prompt } = await show({
      target: { ...userRequest.target, Scope: { 'resource-scope': JSON.stringify(scope) } },
    });
    expect(factOf(prompt, 'Scope: asked  by')).toHaveTextContent(/^IDE window$/);
    expect(factOf(prompt, 'Scope: connection   id')).toHaveTextContent(/^c1$/);
    expect(prompt.queryByText('Asked  by', { selector: 'dt bdi' })).toBeNull();
  });

  it("says on the front of an agent's question what type of object it is about", async () => {
    const { prompt } = await show({
      kind: 'agent',
      target: { ...userRequest.target, ResourceType: 'acme:widgets', Object: 'grafana' },
    });
    expect(factOf(prompt, 'Target')).toHaveTextContent(/^grafanaacme:widgets$/);
  });

  it('keeps both ends of a long name, its end on a line of its own that is never cut away', async () => {
    const name = `payments-api-${'very-long-'.repeat(8)}worker-7d9f8b6c54-x2k9q`;
    const { prompt } = await show({ subject: { name, kind: '', meta: 'prod' } });
    const [head, tail] = factOf(prompt, 'Target').querySelectorAll('bdi');
    expect(tail.textContent).toBe(name.slice(-20));
    expect(head.textContent).toBe(name.slice(0, -20));
    await leave();

    // A name that two lines surely hold is one text.
    const short = await show({ subject: { name: 'n'.repeat(40), kind: '', meta: 'prod' } });
    expect(factOf(short.prompt, 'Target').querySelectorAll('bdi')).toHaveLength(1);
  });

  it('says the id of a type beside its name where another type is shown under that name', async () => {
    const scope = [{ dimension: 'namespace', match: 'any' }];
    const target = {
      ...userRequest.target,
      ResourceType: 'acme:widgets',
      Object: '',
      Scope: { 'query-scope': JSON.stringify(scope), authority: 'a' },
    };
    const { prompt } = await show({
      kind: 'agent',
      target,
      typeTarget: { name: 'Widget', id: 'acme:widgets\u202E' },
    });
    const line = factOf(prompt, 'Target');
    expect(within(line).getByText('acme:widgets⟦U+202E⟧', { selector: 'code bdi' })).toBeVisible();
    expect(line).toHaveTextContent(/^WidgetTypeacme:widgets⟦U\+202E⟧$/);
  });

  it('has no close control, no inner modal and no card', async () => {
    await show();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Close' })).toBeNull();
  });
});

// A page as the tree it is made of, one element to a line, so that two pages are equal when their trees are. A generated id is named by the order in which
// it comes, and ids that refer to each other keep referring to each other; a hashed class name is its local name. A glyph is the kit's own drawing, and
// not the page's.
const referring: Readonly<Record<string, true>> = {
  id: true,
  'aria-labelledby': true,
  'aria-describedby': true,
  'aria-controls': true,
  for: true,
};
function outline(root: Element) {
  const named = new Map<string, string>();
  const name = (token: string) => {
    if (!named.has(token)) {
      named.set(token, `id-${String(named.size + 1)}`);
    }

    return named.get(token)!;
  };

  const value = (attribute: string, text: string) => {
    if (Object.hasOwn(referring, attribute)) {
      return text.split(' ').map(name).join(' ');
    }

    return attribute === 'class'
      ? text
          .split(' ')
          .map((token) => token.replace(/_[\w-]{6}$/, ''))
          .join(' ')
      : text;
  };

  const lines: string[] = [];
  const walk = (element: Element, depth: number) => {
    const attributes = [...element.attributes]
      .sort((a, b) => a.name.localeCompare(b.name))
      .map(
        (attribute) =>
          `${attribute.name}=${JSON.stringify(value(attribute.name, attribute.value))}`,
      );
    lines.push(`${'  '.repeat(depth)}${[element.localName, ...attributes].join(' ')}`);
    // The window's one tooltip is closed and shows nothing. What it holds comes with a passive effect, which may not have run when the prompt is found.
    if (element.getAttribute('role') === 'tooltip') {
      return;
    }

    if (element.localName === 'svg') {
      return;
    }

    for (const child of element.childNodes) {
      if (child instanceof Element) {
        walk(child, depth + 1);
      } else {
        lines.push(`${'  '.repeat(depth + 1)}${JSON.stringify(child.textContent)}`);
      }
    }
  };

  walk(root, 0);
  return lines.join('\n');
}

// What a question looks like that has none of the members a fix run adds (a subject, an origin, a context).
describe('a question with none of the new members', () => {
  const person = {
    ...request,
    kind: 'window',
    sessionID: 'human-window',
    effect: 'write',
    label: 'Restart Pods',
    title: 'Restart Deployment grafana?',
    message: 'The pods of this deployment restart one by one.',
  } satisfies ActionConfirmProps['request'];

  it('draws the page of a person as it did, with the details closed', async () => {
    // The command arms after a moment: on the real clock a slow machine draws it armed.
    fakeClock();
    privateChannel(Response.json({ request: person, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(outline(await findPrompt())).toMatchInlineSnapshot(`
      "div aria-describedby="id-1 id-2" aria-labelledby="id-3" class="_root" data-ov-area="content" data-ov-inset="" role="alertdialog"
        header aria-label="Question" class="_header" data-ov-scroll-region="" role="group"
          div class="_title" id="id-3"
            h1 class="Text-module_root" data-ov-tone="default" data-ov-variant="heading"
              bdi
                "Restart Deployment grafana?"
          dl class="_rows" id="id-1"
            div class="_row"
              dt
                svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="box" data-ov-size="16" viewBox="0 0 24 24"
                "Target"
              dd
                span class="Text-module_root" data-ov-tone="default" data-ov-variant="title"
                  span class="_ends"
                    bdi
                      "<img src=x onerror=globa"
                    bdi
                      "lThis.injected=true>"
                span class="_line"
                  span class="Text-module_root" data-ov-tone="muted" data-ov-variant="caption"
                    bdi
                      "objects/v1"
            div class="_row"
              dt
                svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="server" data-ov-size="16" viewBox="0 0 24 24"
                "Connection"
              dd
                bdi
                  "Sample connection"
            div class="_row"
              dt
                svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="user" data-ov-size="16" viewBox="0 0 24 24"
                "Asked by"
              dd
                "IDE window"
        div aria-label="Question details" class="_scroll" data-ov-scroll-region="" data-ov-scrolls="body" role="region" tabindex="0"
          div class="_message" id="id-2"
            p class="Text-module_root" data-ov-tone="default" data-ov-variant="body"
              bdi
                "The pods of this deployment restart one by one."
          div class="Disclosure-module_root" data-ov-part="disclosure"
            div class="Disclosure-module_bar" data-ov-part="bar"
              h3 class="Disclosure-module_heading" data-ov-part="heading"
                button aria-expanded="false" class="Disclosure-module_trigger" id="id-4" tabindex="0" type="button"
                  svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="chevron-right" data-ov-size="16" viewBox="0 0 24 24"
                  span class="Disclosure-module_title"
                    "Details"
        footer class="_footer"
          div class="FormActions-module_root" data-ov-part="actions" role="group"
            button aria-describedby="id-5" aria-disabled="true" class="command-module_root" data-ov-part="cancel" data-ov-size="standard" data-ov-tone="neutral" data-ov-variant="secondary" tabindex="0" type="button"
              "Cancel"
              span hidden="" id="id-5"
                "Wait a moment to enable Cancel"
            button aria-describedby="id-6" aria-disabled="true" class="command-module_root" data-ov-part="primary" data-ov-size="standard" data-ov-tone="neutral" data-ov-variant="primary" tabindex="0" type="button"
              "Restart Pods"
              span hidden="" id="id-6"
                "Wait a moment to enable Restart Pods"
        div class="TooltipHost-module_root" data-ov-area="floating" id="id-7" popover="manual" role="tooltip""
    `);
  });

  it('draws the page and the details of an agent as they were', async () => {
    // The command arms after a moment: on the real clock a slow machine draws it armed.
    fakeClock();
    privateChannel(Response.json({ request, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(outline(await findDialog())).toMatchInlineSnapshot(`
      "div aria-describedby="id-1 id-2" aria-labelledby="id-3" class="_root" data-ov-area="content" data-ov-inset="" role="alertdialog"
        header aria-label="Question" class="_header" data-ov-scroll-region="" role="group"
          div class="_title" id="id-3"
            h1 class="Text-module_root" data-ov-tone="default" data-ov-variant="heading"
              bdi
                "Detail <img src=x onerror=globalThis.injected=true>"
          dl class="_rows" id="id-1"
            div class="_row"
              dt
                svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="box" data-ov-size="16" viewBox="0 0 24 24"
                "Target"
              dd
                span class="Text-module_root" data-ov-tone="default" data-ov-variant="title"
                  span class="_ends"
                    bdi
                      "<img src=x onerror=globa"
                    bdi
                      "lThis.injected=true>"
                span class="_line"
                  span class="Text-module_root" data-ov-tone="muted" data-ov-variant="caption"
                    bdi
                      "objects/v1"
            div class="_row"
              dt
                svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="server" data-ov-size="16" viewBox="0 0 24 24"
                "Connection"
              dd
                bdi
                  "Sample connection"
            div class="_row"
              dt
                svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="user" data-ov-size="16" viewBox="0 0 24 24"
                "Asked by"
              dd
                span class="Chip-module_root" data-ov-shape="static" data-ov-tone="warning"
                  span class="Chip-module_label" data-ov-clip=""
                    "External agent"
        div aria-label="Question details" class="_scroll" data-ov-scroll-region="" data-ov-scrolls="body" role="region" tabindex="0"
          div class="_message" id="id-2"
            p class="Text-module_root" data-ov-tone="default" data-ov-variant="body"
              bdi
                "This is only a preliminary request to start the connection."
          div class="Disclosure-module_root" data-ov-open="true" data-ov-part="disclosure"
            div class="Disclosure-module_bar" data-ov-part="bar"
              h3 class="Disclosure-module_heading" data-ov-part="heading"
                button aria-controls="id-4" aria-expanded="true" class="Disclosure-module_trigger" id="id-5" tabindex="0" type="button"
                  svg aria-hidden="true" class="Icon-module_root" data-ov-glyph="chevron-right" data-ov-size="16" viewBox="0 0 24 24"
                  span class="Disclosure-module_title"
                    "Details"
            div aria-labelledby="id-5" class="Disclosure-module_body" data-ov-part="body" id="id-4" role="region"
              div class="_details"
                dl
                  dt
                    "Approval stage"
                  dd
                    strong
                      "Exact action"
                  dt
                    "Action ID"
                  dd
                    bdi
                      "remove"
                  dt
                    "Request ID"
                  dd
                    bdi
                      "host-request-id"
                  dt
                    "Actor"
                  dd
                    "External agent"
                  dt
                    "Session"
                  dd
                    bdi
                      "host-agent-session"
                  dt
                    "Effect"
                  dd
                    "Provider-declared hint (unverified): "
                    bdi
                      "destructive"
                  dt
                    "Access credential"
                  dd
                    bdi
                      "host-credential"
                  dt
                    "Tool ID"
                  dd
                    bdi
                      "remove_object"
                  dt
                    "Incarnation"
                  dd
                    bdi
                      "object-incarnation"
                  dt
                    "Connection ID"
                  dd
                    bdi
                      "connection-42"
                h2
                  "Target"
                pre aria-label="Target" data-ov-selectable="" dir="ltr"
                  "{\\n  \\"Provider\\": \\"sample-plugin\\",\\n  \\"Connection\\": \\"connection-42\\",\\n  \\"ResourceType\\": \\"objects/v1\\",\\n  \\"Object\\": \\"<img src=x onerror=globalThis.injected=true>\\",\\n  \\"Action\\": \\"remove\\",\\n  \\"Scope\\": {\\n    \\"scope\\": \\"test-scope\\"\\n  }\\n}"
                h2
                  "Parameters"
                pre aria-label="Parameters" data-ov-selectable="" dir="ltr"
                  "{\\n  \\"integer\\": 9007199254740993,\\n  \\"decimal\\": 0.123456789012345678900,\\n  \\"negativeZero\\": -0,\\n  \\"text\\": \\"<img src=x onerror=globalThis.injected=true>\\"\\n}"
                p
                  "⟦U+…⟧ shows a character by its code point."
                section aria-label="Request details (may include provider text)"
                  h2
                    "Request details (may include provider text)"
                  p
                    bdi
                      "Detail <img src=x onerror=globalThis.injected=true>"
                  p
                    bdi
                      "This is only a preliminary request to start the connection."
                  dl
                    dt
                      "Provider name"
                    dd
                      bdi
                        "Sample plugin"
                    dt
                      "Connection name"
                    dd
                      bdi
                        "Sample connection"
        footer class="_footer"
          div class="_typed"
            div class="Field-module_root" data-ov-layout="stacked"
              label class="Field-module_label" data-ov-part="label" for="id-6" id="id-7"
                "Type delete to confirm"
              input autocapitalize="off" autocomplete="off" class="control-module_face TextInput-module_input" data-ov-mono="true" data-ov-width="fill" id="id-6" spellcheck="false" type="text" value=""
          div class="FormActions-module_root" data-ov-part="actions" role="group"
            button aria-describedby="id-8" aria-disabled="true" class="command-module_root" data-ov-part="cancel" data-ov-size="standard" data-ov-tone="neutral" data-ov-variant="secondary" tabindex="0" type="button"
              "Cancel"
              span hidden="" id="id-8"
                "Wait a moment to enable Cancel"
            button aria-describedby="id-9" aria-disabled="true" class="command-module_root" data-ov-part="primary" data-ov-size="standard" data-ov-tone="danger" data-ov-variant="primary" tabindex="0" type="button"
              "Allow"
              span hidden="" id="id-9"
                "Wait a moment to enable Allow"
        div class="TooltipHost-module_root" data-ov-area="floating" id="id-10" popover="manual" role="tooltip""
    `);
  });
});

// A fix as the host asks for it, as Go encodes access.Confirmation: the members that name the subject, the origin and the context. The host's own questions have them; the relay's and the settings' do not.
const fixRun = {
  ...request,
  kind: 'window',
  sessionID: 'human-window',
  effect: 'write',
  label: 'Scale up',
  title: 'Scale Deployment grafana?',
  message: 'The Deployment gets 5 replicas.',
  mcpName: '',
  credentialID: '',
  incarnation: 'incarnation-1',
  target: {
    Provider: 'sample-plugin',
    Connection: 'connection-42',
    ResourceType: 'apps/Deployment',
    Object: 'grafana',
    Action: 'scale',
    Scope: { namespace: 'monitoring' },
  },
  subject: { name: 'grafana', kind: 'Deployment', meta: 'Production' },
  origin: {
    kind: 'fix',
    checkID: 'fixture-check',
    checkVersion: '1.2.0',
    findingID: 'finding-1',
    fixID: 'scale-up',
    evidenceHash: '9f2c0d',
  },
  context: {
    checkID: 'fixture-check',
    checkTitle: 'Replicas below the minimum',
    message: 'The Deployment runs 3 of the 5 replicas it needs.',
    evidence: [
      { label: 'Replicas', value: '3' },
      { label: 'Minimum', value: '5' },
    ],
    verification: 'The check runs again when the rollout is done.',
    changes: [
      { path: '/spec/replicas', op: 'replace', before: '3', after: '5' },
      { path: '/metadata/annotations/note', op: 'add', after: '"scaled"' },
      { path: '/spec/paused', op: 'remove', before: 'true' },
    ],
    omittedChanges: 2,
    previewedAt: '2026-12-15T13:00:05.123456789Z',
  },
};

// The same question without what a fix adds: a person's own destructive request that names its subject.
const removal = {
  ...fixRun,
  effect: 'destructive',
  label: 'Delete',
  title: 'Delete Deployment grafana?',
  message: 'Deleting it cannot be undone.',
  origin: undefined,
  context: undefined,
};

// The same where the host asks for its name.
const named = { ...removal, typedName: 'grafana' };

async function showWire(wire: Record<string, unknown>) {
  const fetch = privateChannel(Response.json({ request: wire, challenge }));
  render(<ConsentPage Confirm={ActionConfirm} />);
  return { fetch, prompt: within(await findPrompt()) };
}

// What the host asks before it stops a run on a borrowed connection (`stop_any_window_test.go` holds the request to this file).
it.each([
  [{ word: 'Production', production: true }, 'Production'],
  [
    { word: 'Production', production: true, doubt: 'replaced' },
    'Production? May be another system now',
  ],
  [
    { word: 'customer-facing-cluster…', whole: 'customer-facing-cluster-production' },
    'customer-facing-cluster-production',
  ],
])('says the environment of the lender before a run is stopped: %j', async (word, said) => {
  const { prompt } = await showWire({
    ...(JSON.parse(stopBorrowed) as Record<string, unknown>),
    connectionEnvironment: word,
  });
  expect(factOf(prompt, 'Connection')).toHaveTextContent(`north ${said}`);
});

const follows = (first: Element, second: Element) =>
  (first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;

// A fix that another plugin's check suggests runs the owner's action with what that check made: the question says who, and shows every value whole.
describe('the next window for a fix that another plugin suggests', () => {
  const value = `${'v'.repeat(600)}-end`;
  const wire = { ...fixRun, parameters: [{ name: 'note', value }] };

  it('names who suggests it and cuts no value of its parameters', async () => {
    const { prompt } = await showWire({
      ...wire,
      context: { ...fixRun.context, suggestedBy: { id: 'acme', name: 'Acme Tools' } },
    });

    expect(factOf(prompt, 'Suggested by')).toHaveTextContent(/^Acme Tools acme$/);
    expect(
      within(prompt.getByRole('region', { name: 'Parameters given' })).getByText(value),
    ).toBeInTheDocument();
    expect(prompt.queryByText(/more characters/)).toBeNull();
  });

  it("names nobody for a plugin's own fix, whose long values are cut as everywhere", async () => {
    const { prompt } = await showWire(wire);

    expect(prompt.queryByText('Suggested by')).toBeNull();
    expect(
      within(prompt.getByRole('region', { name: 'Parameters given' })).queryByText(value),
    ).toBeNull();
  });
});

describe('the next window for a question that names its subject', () => {
  it('names the plugin and no connection where the action is of the plugin itself, with its id, as it may call itself anything', async () => {
    const target = {
      Provider: 'acme',
      Connection: '',
      ResourceType: '',
      Object: '',
      Action: 'sources.remove',
      Scope: null,
    };
    const wire = { ...removal, target, connectionName: '' };
    const person = {
      ...wire,
      subject: { name: 'Acme Tools', kind: 'Plugin', meta: '' },
      pageOf: 'acme',
    };
    // An agent's question names no subject.
    const agent = {
      ...wire,
      subject: undefined,
      kind: 'agent',
      sessionID: 's',
      mcpName: 'acme_sources_remove',
      pluginName: 'Acme Tools',
    };
    for (const asked of [person, agent]) {
      const { prompt } = await showWire(asked);
      expect(factOf(prompt, 'Target')).toHaveTextContent(/^Acme ToolsPluginacme$/);
      expect(factOf(prompt, 'Connection')).toHaveTextContent(/^None$/);
      await leave();
    }

    const unnamed = await showWire({ ...agent, pluginName: 'acme' });
    expect(factOf(unnamed.prompt, 'Target')).toHaveTextContent(/^acmePlugin$/);
    await leave();

    // One of the host's own is about no plugin, and a question ahead of its connection does not say that it has none.
    for (const other of [{ providerDeclared: false }, { stage: 'group' }]) {
      const { prompt } = await showWire({ ...agent, ...other });
      expect(prompt.queryByText('Connection')).toBeNull();
      await leave();
    }
  });

  it('names what is acted on and the connection in the header, ahead of the commands', async () => {
    const { prompt } = await showWire(removal);
    const subject = factOf(prompt, 'Target');
    expect(subject.closest('header')).not.toBeNull();
    expect(within(subject).getByText('grafana')).toBeVisible();
    expect(within(subject).getByText('Deployment')).toBeVisible();
    expect(factOf(prompt, 'Connection')).toHaveTextContent(/^Production$/);
    expect(factOf(prompt, 'Connection').closest('header')).not.toBeNull();
    // The facts say to what, and the message what happens.
    expect(follows(subject, prompt.getByText('Deleting it cannot be undone.'))).toBe(true);
    expect(follows(subject, prompt.getByRole('button', { name: 'Delete' }))).toBe(true);
  });

  it('says who asks, and marks an agent', async () => {
    const { prompt } = await showWire(removal);
    expect(factOf(prompt, 'Asked by')).toHaveTextContent(/^IDE window$/);
    await leave();

    const agent = await showWire({ ...removal, kind: 'agent' });
    expect(
      within(factOf(agent.prompt, 'Asked by'))
        .getByText('External agent')
        .closest('[data-ov-tone]'),
    ).toHaveAttribute('data-ov-tone', 'warning');
  });

  it('says what changed since the yes above what depends on the targets, where a small window shows it', async () => {
    const counted = (at: number) => ({
      ...deleteTarget(at),
      evidence: { dependentCounts: { reason: 'notCounted' } },
    });
    const { prompt } = await showWire({
      ...nativeDelete,
      label: 'Delete',
      title: 'Changed since you were asked',
      message: 'New dependent Pod web-1. This cannot be undone.',
      subject: { name: '2 resources', kind: 'Widget', meta: 'connection-42' },
      argumentsJSON: deleteArguments([counted(1), counted(2)]),
    });
    const said = prompt.getByText('New dependent Pod web-1. This cannot be undone.');
    expect(said.compareDocumentPosition(prompt.getByText('Dependents'))).toBe(
      Node.DOCUMENT_POSITION_FOLLOWING,
    );
  });

  it('names a batch by its count and keeps one target by its name', async () => {
    const wire = {
      ...nativeDelete,
      label: 'Delete',
      title: 'Delete resources',
      message: 'Deleting these resources cannot be undone.',
      subject: { name: '2 resources', kind: 'Widget', meta: 'connection-42' },
      argumentsJSON: deleteArguments([deleteTarget(1), deleteTarget(2)]),
    };
    const { prompt } = await showWire(wire);
    expect(factOf(prompt, 'Target')).toHaveTextContent('2 resourcesWidget');
    // One scope of every target is said once, and each of several is named.
    expect(factOf(prompt, 'Scope: scope')).toHaveTextContent(/^test-scope$/);
    await leave();
    const [first, second] = [deleteTarget(1), deleteTarget(2)];
    second.reference.address.scope[0].value = 'other';
    const mixed = await showWire({ ...wire, argumentsJSON: deleteArguments([first, second]) });
    expect(factOf(mixed.prompt, 'Scope: scope')).toHaveTextContent(/^2test-scopeother$/);
  });

  it('draws a subject with no kind and no connection as its name alone', async () => {
    const { prompt } = await showWire({
      ...removal,
      subject: { name: 'grafana', kind: '', meta: '' },
    });
    expect(factOf(prompt, 'Target')).toHaveTextContent(/^grafana$/);
    expect(prompt.queryByText('Connection')).toBeNull();
  });

  it('puts the subject and the origin in the details, whole', async () => {
    const { prompt } = await showWire(fixRun);
    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    const details = within(prompt.getByRole('region', { name: 'Details' }));
    const row = (name: string) => details.getByText(name, { selector: 'dt' }).nextElementSibling;
    expect(row('Subject')).toHaveTextContent('grafana');
    expect(row('Subject type')).toHaveTextContent('Deployment');
    expect(row('Subject connection')).toHaveTextContent(/^Production$/);
    expect(row('Connection ID')).toHaveTextContent(/^connection-42$/);
    expect(row('Origin')).toHaveTextContent('Fix');
    expect(row('Check')).toHaveTextContent('fixture-check');
    expect(row('Check version')).toHaveTextContent('1.2.0');
    expect(row('Finding')).toHaveTextContent('finding-1');
    expect(row('Fix')).toHaveTextContent('scale-up');
    expect(row('Offer')).toHaveTextContent('9f2c0d');
    expect(details.queryByText('Rolls back run')).toBeNull();
  });

  it('names the run that a rollback undoes', async () => {
    const { prompt } = await showWire({
      ...fixRun,
      origin: {
        ...fixRun.origin,
        kind: 'rollback',
        ofRun: 'run-9',
        evidenceHash: undefined,
        checkVersion: '',
      },
    });
    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    const details = within(prompt.getByRole('region', { name: 'Details' }));
    expect(details.getByText('Origin', { selector: 'dt' }).nextElementSibling).toHaveTextContent(
      'Rollback',
    );
    expect(
      details.getByText('Rolls back run', { selector: 'dt' }).nextElementSibling,
    ).toHaveTextContent('run-9');
    expect(details.queryByText('Check version')).toBeNull();
    expect(details.queryByText('Offer')).toBeNull();
  });
});

describe('the next window for an install from a file', () => {
  it('says the id of the plugin under its name, whatever the file calls it', async () => {
    const { prompt } = await showWire({
      ...request,
      kind: 'window',
      stage: 'plugin-install',
      providerDeclared: false,
      effect: 'write',
      title: 'Install Kubernetes 1.0.0?',
      label: 'Install',
      message: 'Not signed: it runs code with your permissions.',
      target: { ...request.target, Object: 'not-kubernetes' },
      subject: { name: 'Kubernetes', kind: 'Plugin package', meta: 'k.tar.gz' },
    });
    expect(
      within(factOf(prompt, 'Target')).getByText('not-kubernetes', { selector: 'code bdi' }),
    ).toBeVisible();
  });
});

describe('the next window for a destructive request that names its subject', () => {
  it('says whole what changed since a delete was asked: those sentences are facts and no explanation', async () => {
    const message =
      'New dependent: widgets/a. New finalizer: example.com/hold. This cannot be undone.';
    await showWire({
      ...singleNativeDelete,
      label: 'Delete',
      title: 'Changed since you were asked',
      message,
      argumentsJSON: deleteArguments([deleteTarget(1)]),
    });
    const prompt = within(await findPrompt());
    expect(prompt.getByText(message)).toBeVisible();
    expect(prompt.queryByRole('img', { name: 'About this request' })).toBeNull();
  });

  // One press answers a person's own question: nothing is typed unless the host asks for it. The safe answer has the focus, and the plugin's words of what is lost stand.
  it('asks a person for one press, whoever wrote the action, where the host asks for no word', async () => {
    const single = {
      ...singleNativeDelete,
      label: 'Delete',
      subject: { name: 'object-1', kind: 'Widget', meta: 'connection-42' },
      argumentsJSON: deleteArguments([deleteTarget(1)]),
    };
    const few = {
      ...nativeDelete,
      label: 'Delete',
      message: 'They cannot be restored.',
      subject: { name: '2 resources of Widget', kind: 'Widget', meta: 'connection-42' },
      argumentsJSON: deleteArguments([deleteTarget(1), deleteTarget(2)]),
    };
    for (const wire of [removal, single, few]) {
      fakeClock();
      const { prompt, fetch } = await showWire(wire);
      await armed();
      expect(prompt.queryByRole('textbox')).toBeNull();
      expect(prompt.getByRole('button', { name: 'Cancel' })).toHaveFocus();
      expect(prompt.getByText(wire.message)).toBeVisible();
      await person().click(prompt.getByRole('button', { name: 'Delete' }));
      await screen.findByText('Decision sent.');
      expectDecision(fetch, true);
      await leave();
    }
  });

  it('still asks for the name where another plugin’s connection is lent, or an agent asks', async () => {
    const borrowed = {
      asks: 'Asking',
      asksID: 'asking-plugin',
      owner: 'Owning',
      ownerID: 'owning-plugin',
    };
    for (const wire of [
      { ...removal, borrowed },
      { ...removal, kind: 'agent' },
    ]) {
      const { prompt } = await showWire(wire);
      expect(prompt.getByRole('textbox')).toHaveAccessibleName('Type grafana to confirm');
      await leave();
    }
  });

  // The page is up and its command armed, unless the test says it wants to see the moment before.
  async function typing(wire: Record<string, unknown> = named, settle = true) {
    fakeClock();
    const shown = await showWire(wire);
    if (settle) {
      await armed();
    }

    return {
      ...shown,
      user: person(),
      field: shown.prompt.getByRole('textbox'),
      allow: shown.prompt.getByRole('button', { name: 'Delete' }),
    };
  }

  it('keeps the command off until the name is typed, and says why', async () => {
    const { prompt, field, allow, user, fetch } = await typing(named, false);
    expect(field).toHaveAccessibleName('Type grafana to confirm');
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    // The command is not armed yet, and says so; once it is, it says what is left to do.
    expect(allow).toHaveAccessibleDescription('Wait a moment to enable Delete');
    await armed();
    expect(allow).toHaveAccessibleDescription('Type grafana to enable Delete');
    expect(prompt.getByRole('button', { name: 'Cancel' })).not.toHaveAttribute('aria-disabled');

    for (const miss of ['', 'grafan', 'Grafana', 'grafanaa', 'grafana-2', 'xgrafana', 'gra fana']) {
      await user.clear(field);
      if (miss !== '') {
        await user.type(field, miss);
      }

      await user.click(allow);
      expect(allow).toHaveAttribute('aria-disabled', 'true');
    }

    // A command that was pressed with the name wrong has sent nothing.
    expect(exchange(fetch)).toHaveLength(1);
    await user.clear(field);
    await user.type(field, 'grafana');
    expect(allow).not.toHaveAttribute('aria-disabled');
    await user.click(allow);
    await screen.findByText('Decision sent.');
    expectDecision(fetch, true);
  });

  it('takes the name with spaces around it, as the kit’s own confirmation does', async () => {
    const { field, allow, user } = await typing();
    await user.type(field, '  grafana ');
    expect(allow).not.toHaveAttribute('aria-disabled');
  });

  it('starts on the field, and Enter in it never approves, even with the name typed', async () => {
    const { prompt, field, allow, user, fetch } = await typing();
    await focused(field);
    await user.keyboard('{Enter}');
    await user.keyboard('grafana');
    expect(field).toHaveValue('grafana');
    await user.keyboard('{Enter}');
    expect(exchange(fetch)).toHaveLength(1);

    // The command is pressed by the person, on the command: Tab to it.
    expect(allow).not.toHaveAttribute('aria-disabled');
    await user.tab();
    expect(prompt.getByRole('button', { name: 'Cancel' })).toHaveFocus();
    await user.tab();
    expect(allow).toHaveFocus();
    await user.keyboard('{Enter}');
    await screen.findByText('Decision sent.');
    expectDecision(fetch, true);
  });

  it('does nothing when the command is pressed from the keyboard before the name is typed', async () => {
    const { prompt, allow, user, fetch } = await typing();
    await focused(prompt.getByRole('textbox'));
    await user.tab();
    await user.tab();
    expect(allow).toHaveFocus();
    await user.keyboard('{Enter}');
    await user.keyboard(' ');
    expect(exchange(fetch)).toHaveLength(1);
  });

  it('denies on Escape from the field, with the name typed or not', async () => {
    for (const typed of ['', 'grafana']) {
      const { field, user, fetch } = await typing();
      if (typed !== '') {
        await user.type(field, typed);
      }

      await user.keyboard('{Escape}');
      await screen.findByText('Decision sent.');
      expectDecision(fetch, false);
      await leave();
    }
  });

  it('denies from Cancel without any name', async () => {
    const { prompt, user, fetch } = await typing();
    await user.click(prompt.getByRole('button', { name: 'Cancel' }));
    await screen.findByText('Decision sent.');
    expectDecision(fetch, false);
  });

  it('asks for the verb of the command when the name is too long to be read whole', async () => {
    const name = `${'n'.repeat(99)}x${'y'.repeat(10)}`;
    const { field, allow, user } = await typing({ ...removal, typedName: name });
    expect(field).toHaveAccessibleName('Type delete to confirm');
    await user.type(field, name);
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    await user.clear(field);
    await user.type(field, 'delete');
    expect(allow).not.toHaveAttribute('aria-disabled');
  });

  it('asks for the verb of the command when the name is blank', async () => {
    const { field } = await typing({ ...removal, typedName: '   ' });
    expect(field).toHaveAccessibleName('Type delete to confirm');
  });

  it('asks for the host’s word, and not the name, when the name has a character that the page can only mark', async () => {
    const { field, allow, user } = await typing({ ...removal, typedName: 'a\u202Eb' });
    expect(field).toHaveAccessibleName('Type delete to confirm');
    await user.type(field, 'a⟦U+202E⟧b');
    expect(allow).toHaveAttribute('aria-disabled', 'true');
    await user.clear(field);
    await user.type(field, 'delete');
    expect(allow).not.toHaveAttribute('aria-disabled');
  });

  it('takes a name typed in another normal form of the same text', async () => {
    const { field, allow, user } = await typing({ ...removal, typedName: 'cafe\u0301' });
    await user.type(field, 'caf\u00E9');
    expect(allow).not.toHaveAttribute('aria-disabled');
  });

  it('asks for nothing when the request is not destructive', async () => {
    const { prompt } = await showWire(fixRun);
    expect(prompt.queryByRole('textbox')).toBeNull();
    // Nothing is to be typed: the command is held only for the moment before it is armed.
    expect(prompt.getByRole('button', { name: 'Scale up' })).toHaveAccessibleDescription(
      'Wait a moment to enable Scale up',
    );
  });

  it('never asks for a word that a plugin wrote, whatever the label of its command', async () => {
    const wires = [
      { ...removal, kind: 'agent', label: 'ok', subject: undefined },
      { ...removal, label: 'ok', typedName: 'n'.repeat(101) },
      { ...removal, label: 'ok', typedName: 'a\u202Eb' },
    ];
    for (const wire of wires) {
      const { prompt } = await showWire(wire);
      expect(prompt.getByRole('textbox')).toHaveAccessibleName('Type delete to confirm');
      await leave();
    }
  });
});

// An apply as the host asks for it: the change list is the host's own diff of the stored object and the edited copy, which the server has not checked.
const applyRun = {
  ...fixRun,
  label: 'Apply',
  title: 'Apply changes',
  message: 'This replaces the resource with the edited copy.',
  origin: undefined,
  target: { ...fixRun.target, Action: 'update' },
  context: {
    checkID: '',
    changes: [
      { path: '/spec/replicas', op: 'replace', before: '1', after: '3' },
      { path: '/metadata/labels/a\u202eb', op: 'add', after: '"x"' },
    ],
    previewedAt: '2026-12-15T13:00:05.123456789Z',
    unchecked: true,
  },
};

describe('the next window for an apply', () => {
  it('heads the changes of an apply by what they are, with no empty "Why" above them', async () => {
    const { prompt } = await showWire(applyRun);
    expect(prompt.queryByRole('heading', { name: 'Why' })).toBeNull();
    expect(prompt.getByRole('region', { name: 'Changes' })).toBeVisible();
  });

  it('says the server has not checked the change list, and lists the changes as quoted data', async () => {
    const { prompt } = await showWire(applyRun);
    const why = within(prompt.getByRole('region', { name: 'Changes' }));
    expect(why.getByText('Not checked by server')).toHaveAttribute('data-ov-role', 'attention');
    expect(why.queryByText('Previewed')).toBeNull();
    const [replace, add] = within(why.getByRole('list', { name: 'Changes' })).getAllByRole(
      'listitem',
    );
    expect(replace).toHaveTextContent('Replace/spec/replicasBefore1After3');
    // A character a person would not see is shown as what it is, not obeyed.
    expect(add.textContent).not.toContain('\u202e');
    expect(why.queryByText('Check', { selector: 'dt' })).toBeNull();
    expect(prompt.getByRole('button', { name: 'Apply' })).toBeVisible();
  });

  it('says once, and not as a warning, what a plugin does not tell of a create', async () => {
    const { prompt } = await showWire({
      ...applyRun,
      facts: [
        {
          label: 'Not told',
          values: [{ text: 'Not told by Widgets: account, side effects, preview' }],
        },
      ],
    });
    expect(factOf(prompt, 'Not told')).toHaveTextContent(
      'Not told by Widgets: account, side effects, preview',
    );
    expect(prompt.queryByText('Not checked by server')).toBeNull();
    expect(prompt.queryByText('Previewed')).toBeNull();
    expect(document.querySelector('[data-ov-role="attention"]')).toBeNull();
  });

  it("says when a page of a plugin asked, names the plugin as text, and keeps the window's own apply as it was", async () => {
    const { prompt } = await showWire({
      ...applyRun,
      title: 'A page of sample-plugin asks to apply changes',
      pageOf: 'sample\u202eplugin',
    });
    expect(
      prompt.getByRole('heading', {
        level: 1,
        name: 'A page of sample-plugin asks to apply changes',
      }),
    ).toBeVisible();
    expect(factOf(prompt, 'Asked by')).toHaveTextContent('Plugin pagesample⟦U+202E⟧plugin');
    expect(prompt.queryByText('IDE window')).toBeNull();
    await leave();

    const own = await showWire(applyRun);
    expect(factOf(own.prompt, 'Asked by')).toHaveTextContent(/^IDE window$/);
  });

  it('draws a question whose list the server checked as before', async () => {
    const { prompt } = await showWire({
      ...applyRun,
      context: { ...applyRun.context, unchecked: undefined },
    });
    const why = within(prompt.getByRole('region', { name: 'Changes' }));
    expect(why.getByText('Previewed')).toHaveAttribute('data-ov-role', 'info');
    expect(why.queryByText('Not checked by server')).toBeNull();
    expect(why.queryByRole('list', { name: 'Server differences' })).toBeNull();
  });

  it('lists what the server would store instead beside what was asked for, as quoted data', async () => {
    const serverChanges = [
      { path: '/spec/injected', op: 'add', after: '"x\u202ey"' },
      { path: '/spec/dropped', op: 'remove', before: '"kept"' },
      { path: '/spec/replicas', op: 'replace', before: '3', after: '1' },
    ];
    const { prompt } = await showWire({
      ...applyRun,
      context: { ...applyRun.context, unchecked: undefined, serverChanges },
    });
    const why = within(prompt.getByRole('region', { name: 'Changes' }));
    expect(why.getByRole('heading', { level: 3, name: 'Server differences (3)' })).toBeVisible();
    const [also, dropped, instead] = within(
      why.getByRole('list', { name: 'Server differences' }),
    ).getAllByRole('listitem');
    expect(also).toHaveTextContent('Also adds/spec/injectedWould store');
    expect(also.textContent).not.toContain('\u202e');
    expect(dropped).toHaveTextContent('Would not keep/spec/droppedAsked"kept"');
    expect(instead).toHaveTextContent('Stores instead/spec/replicasAsked3Would store1');
    // What was asked for stays a list of its own.
    expect(
      within(why.getByRole('list', { name: 'Changes' })).getAllByRole('listitem'),
    ).toHaveLength(2);
  });

  it('counts the differences of the server it does not list, with and without listed ones', async () => {
    const context = { ...applyRun.context, unchecked: undefined };
    const some = await showWire({
      ...applyRun,
      context: {
        ...context,
        serverChanges: [{ path: '/a', op: 'add', after: '1' }],
        omittedServerChanges: 5,
      },
    });
    let why = within(some.prompt.getByRole('region', { name: 'Changes' }));
    expect(why.getByRole('heading', { level: 3, name: 'Server differences (6)' })).toBeVisible();
    expect(why.getByText('+5 more not shown')).toBeVisible();
    await leave();

    const none = await showWire({ ...applyRun, context: { ...context, omittedServerChanges: 2 } });
    why = within(none.prompt.getByRole('region', { name: 'Changes' }));
    expect(why.getByRole('heading', { level: 3, name: 'Server differences (2)' })).toBeVisible();
    expect(why.getByText('+2 more not shown')).toBeVisible();
    expect(why.queryByRole('list', { name: 'Server differences' })).toBeNull();
  });
});

describe('the next window for a fix that says why', () => {
  it('names the check, quotes its sentences and lists its evidence in a section of its own', async () => {
    const { prompt } = await showWire(fixRun);
    const why = within(prompt.getByRole('region', { name: 'Why' }));
    expect(why.getByRole('heading', { level: 2, name: 'Why' })).toBeVisible();
    const row = (name: string) =>
      why.getByText(name, { selector: 'dt' }).nextElementSibling as HTMLElement;
    expect(row('Check')).toHaveTextContent('Replicas below the minimum');
    expect(row('Check')).toHaveTextContent('fixture-check');
    expect(
      within(row('Finding'))
        .getByText('The Deployment runs 3 of the 5 replicas it needs.')
        .closest('blockquote'),
    ).not.toBeNull();
    expect(
      within(row('Verification'))
        .getByText('The check runs again when the rollout is done.')
        .closest('blockquote'),
    ).not.toBeNull();
    expect(
      within(row('Check')).getByText('Replicas below the minimum').closest('blockquote'),
    ).not.toBeNull();
    expect(
      why.getByText('Replicas', { selector: 'dt bdi' }).closest('dd, dt')?.nextElementSibling,
    ).toHaveTextContent('3');
    expect(
      why.getByText('Minimum', { selector: 'dt bdi' }).closest('dd, dt')?.nextElementSibling,
    ).toHaveTextContent('5');
    // The section is a place in the scroller, ahead of the details, and the details stay closed.
    expect(
      follows(
        why.getByRole('heading', { level: 2 }),
        prompt.getByRole('button', { name: 'Details' }),
      ),
    ).toBe(true);
    expect(prompt.getByRole('button', { name: 'Details' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    expect(prompt.queryByText('Approval stage')).toBeNull();
  });

  it('puts the changes first, ahead of everything the check wrote, and boxes each long text', async () => {
    const evidence = Array.from({ length: 16 }, (_, index) => ({
      label: `Label ${String(index)}`,
      value: 'e'.repeat(512),
    }));
    const context = {
      ...fixRun.context,
      checkTitle: 't'.repeat(256),
      message: 'm'.repeat(4096),
      verification: 'v'.repeat(4096),
      evidence,
    };
    const { prompt } = await showWire({ ...fixRun, context });
    const why = within(prompt.getByRole('region', { name: 'Why' }));
    const changes = why.getByRole('heading', { level: 3, name: 'Changes (5)' });
    // The changes, with the mark, come before every word of the check.
    expect(follows(why.getByRole('heading', { level: 2 }), changes)).toBe(true);
    expect(follows(changes, why.getByText('Previewed'))).toBe(true);
    expect(
      follows(
        why.getByRole('list', { name: 'Changes' }),
        why.getByText('Check', { selector: 'dt' }),
      ),
    ).toBe(true);
    for (const later of ['Finding', 'Evidence', 'Verification']) {
      expect(
        follows(
          why.getByText('Check', { selector: 'dt' }),
          why.getByText(later, { selector: 'dt' }),
        ),
      ).toBe(true);
    }

    // Each long text scrolls in a box of its own that a keyboard can reach. The commands are in the footer, and the changes are in the scroller, which no check can make taller than the window.
    for (const name of ['Check title', 'Finding', 'Evidence rows', 'Verification']) {
      expect(why.getByLabelText(name)).toHaveAttribute('tabindex', '0');
    }

    expect(prompt.getByRole('button', { name: 'Scale up' }).closest('footer')).not.toBeNull();
    expect(prompt.getByRole('button', { name: 'Cancel' }).closest('footer')).not.toBeNull();
    expect(changes.closest('footer')).toBeNull();
    expect(changes.closest('header')).toBeNull();
  });

  it('lists each change by its op, its path and its two values, and counts those it was not shown', async () => {
    const { prompt } = await showWire(fixRun);
    const why = within(prompt.getByRole('region', { name: 'Why' }));
    expect(why.getByRole('heading', { level: 3, name: 'Changes (5)' })).toBeVisible();
    const [replace, add, remove] = within(why.getByRole('list', { name: 'Changes' })).getAllByRole(
      'listitem',
    );
    expect(replace).toHaveTextContent('Replace/spec/replicasBefore3After5');
    expect(add).toHaveTextContent('Add/metadata/annotations/noteAfter"scaled"');
    expect(remove).toHaveTextContent('Remove/spec/pausedBeforetrue');
    expect(within(add).queryByText('Before')).toBeNull();
    expect(within(remove).queryByText('After')).toBeNull();
    expect(why.getByText('+2 more not shown')).toBeVisible();
  });

  it('marks the changes as previewed, with the time of the preview in the viewer’s own clock', async () => {
    for (const [zone, clock] of [
      ['Europe/Paris', '2:00:05 PM'],
      ['America/New_York', '8:00:05 AM'],
    ]) {
      vi.stubEnv('TZ', zone);
      const { prompt } = await showWire(fixRun);
      const mark = prompt.getByText('Previewed');
      expect(mark).toHaveAttribute('data-ov-role', 'info');
      expect(prompt.queryByText('No preview')).toBeNull();
      const time = prompt.getByText(clock);
      expect(time.tagName).toBe('TIME');
      expect(time).toHaveAttribute('datetime', '2026-12-15T13:00:05.123Z');
      await leave();
    }
  });

  it('marks a fix that was not previewed, and lists no change', async () => {
    const { prompt } = await showWire({
      ...fixRun,
      context: {
        ...fixRun.context,
        changes: undefined,
        omittedChanges: undefined,
        previewedAt: undefined,
      },
    });
    const mark = prompt.getByText('No preview');
    expect(mark).toHaveAttribute('data-ov-role', 'attention');
    expect(prompt.getByRole('heading', { level: 3, name: 'Changes' })).toBeVisible();
    expect(prompt.queryByText('Previewed')).toBeNull();
    expect(prompt.queryByRole('list', { name: 'Changes' })).toBeNull();
    expect(prompt.queryByRole('time')).toBeNull();
  });

  it('marks a preview that found nothing to change as previewed, which is not the same as none', async () => {
    const { prompt } = await showWire({
      ...fixRun,
      context: { ...fixRun.context, changes: undefined, omittedChanges: undefined },
    });
    expect(prompt.getByText('Previewed')).toHaveAttribute('data-ov-role', 'info');
    expect(prompt.getByRole('heading', { level: 3, name: 'Changes (0)' })).toBeVisible();
    expect(prompt.queryByRole('list', { name: 'Changes' })).toBeNull();
    expect(prompt.queryByText('No preview')).toBeNull();
  });

  it('shows a value the host withheld as missing, and not as empty', async () => {
    const changes = [
      { path: '/data/token', op: 'replace' },
      { path: '/data/key', op: 'remove' },
      { path: '/data/new', op: 'add' },
    ];
    const { prompt } = await showWire({
      ...fixRun,
      context: { ...fixRun.context, changes, omittedChanges: undefined },
    });
    const items = within(prompt.getByRole('list', { name: 'Changes' })).getAllByRole('listitem');
    expect(within(items[0]).getAllByText('hidden')).toHaveLength(2);
    expect(within(items[1]).getAllByText('hidden')).toHaveLength(1);
    expect(within(items[2]).getAllByText('hidden')).toHaveLength(1);
  });

  it('draws only what the context holds', async () => {
    const { prompt } = await showWire({ ...fixRun, context: { checkID: 'fixture-check' } });
    const why = within(prompt.getByRole('region', { name: 'Why' }));
    expect(why.getByText('Check', { selector: 'dt' }).nextElementSibling).toHaveTextContent(
      'fixture-check',
    );
    for (const absent of ['Finding', 'Evidence', 'Verification']) {
      expect(why.queryByText(absent, { selector: 'dt' })).toBeNull();
    }

    expect(why.getByText('No preview')).toBeVisible();
  });

  it('keeps a scroller that holds the section reachable from the keyboard, with the details closed', async () => {
    const { prompt } = await showWire(fixRun);
    expect(prompt.getByRole('region', { name: 'Why' }).parentElement).toHaveAttribute(
      'tabindex',
      '0',
    );
  });

  it('starts on Cancel, so that Enter is the safe answer, whatever the command', async () => {
    fakeClock();
    for (const overrides of [{}, { kind: 'agent' }]) {
      const { prompt, fetch } = await showWire({ ...fixRun, ...overrides });
      await focused(prompt.getByRole('button', { name: 'Cancel' }));
      await armed();
      await person().keyboard('{Enter}');
      await screen.findByText('Decision sent.');
      expectDecision(fetch, false);
      await leave();
    }
  });

  it('starts a destructive fix on the field where the host asks for its name, and not on a command', async () => {
    const { prompt } = await showWire({
      ...fixRun,
      effect: 'destructive',
      label: 'Delete',
      typedName: 'grafana',
    });
    const field = prompt.getByRole('textbox', { name: 'Type grafana to confirm' });
    await focused(field);
    expect(prompt.getByRole('button', { name: 'Delete' })).toHaveAttribute('aria-disabled', 'true');
  });

  it('starts the person’s own write, which is no fix, on Cancel as well', async () => {
    const { prompt } = await showWire({ ...fixRun, origin: undefined, context: undefined });
    await focused(prompt.getByRole('button', { name: 'Cancel' }));
  });

  it('reports the height of everything the scroller holds, from the section to the details', async () => {
    vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function clientHeight(
      this: Element,
    ) {
      if (this.getAttribute('role') === 'alertdialog') {
        return 300;
      }

      return this.getAttribute('class')?.includes('_scroll') === true ? 140 : 0;
    });
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
      function getBoundingClientRect(this: Element) {
        const [top, bottom] =
          this.getAttribute('aria-label') === 'Why'
            ? [0, 100]
            : this.getAttribute('data-ov-part') === 'disclosure'
              ? [112, 152]
              : [0, 0];
        return {
          height: bottom - top,
          width: 460,
          x: 0,
          y: top,
          top,
          left: 0,
          right: 460,
          bottom,
          toJSON: () => ({}),
        };
      },
    );
    const fetch = privateChannel(Response.json({ request: fixRun, challenge }));
    render(<ConsentPage Confirm={ActionConfirm} />);
    await waitFor(() => {
      // 300 - 140 + (152 - 0): the page, less the scroller's slack, plus what it holds.
      expect(windowCalls(fetch)).toEqual([sizeCall(renderedURL, 312)]);
    });
  });
});

describe('the next window for a fix run’s notes and warnings', () => {
  it('says a note of the host as its own words and quotes a check’s, escaped', async () => {
    const notes = [
      { text: 'This fix has no rollback.', source: 'host' },
      { text: 'Omniview checked\u202E this.', source: 'check' },
    ];
    const { prompt } = await showWire({ ...fixRun, context: { ...fixRun.context, notes } });
    const why = within(prompt.getByRole('region', { name: 'Why' }));
    expect(why.getByRole('heading', { level: 3, name: 'Notes' })).toBeVisible();
    const [host, check] = within(why.getByRole('list', { name: 'Notes' })).getAllByRole('listitem');
    expect(host).toHaveTextContent('This fix has no rollback.');
    expect(within(host).queryByRole('region')).toBeNull();
    expect(within(check).getByRole('region', { name: 'Check note' })).toHaveTextContent(
      'Omniview checked⟦U+202E⟧ this.',
    );
  });

  it('quotes each warning of the preview', async () => {
    const { prompt } = await showWire({
      ...fixRun,
      context: { ...fixRun.context, warnings: ['Some changes were omitted.'] },
    });
    const why = within(prompt.getByRole('region', { name: 'Why' }));
    expect(why.getByRole('heading', { level: 3, name: 'Warnings' })).toBeVisible();
    expect(why.getByRole('region', { name: 'Warning' })).toHaveTextContent(
      'Some changes were omitted.',
    );
  });

  const note = { text: 'a', source: 'host' };
  it.each([
    ['six notes', { notes: [note, note, note, note, note, note] }],
    ['a note over the bound', { notes: [{ text: 'n'.repeat(257), source: 'host' }] }],
    ['a note that is only text', { notes: ['a'] }],
    ['a note of another source', { notes: [{ text: 'a', source: 'plugin' }] }],
    ['a note with another member', { notes: [{ ...note, tone: 'safe' }] }],
    ['nine warnings', { warnings: Array.from({ length: 9 }, () => 'w') }],
    ['a warning that is not text', { warnings: [1] }],
  ])('refuses a question with %s', async (_name, context) => {
    privateChannel(
      Response.json({
        challenge,
        request: { ...fixRun, context: { ...fixRun.context, ...context } },
      }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  });
});

describe('the next window for text from a check, a plugin or a cluster', () => {
  // A string that holds what has to be escaped: a bidirectional override and a zero width character, the opening marker of the page's own escape, and markup. `drawn` is what it comes out as.
  // The long one is for the texts that scroll, and the short one for the ones that are cut where they are long.
  const text = (name: string) => ({
    raw: `${name}\u202E\u200B⟦U+202E⟧ <img src=x onerror=globalThis.injected=true> <a href="javascript:globalThis.injected=true">link</a> аdmin`,
    drawn: `${name}⟦U+202E⟧⟦U+200B⟧⟦U+27E6⟧U+202E⟧ <img src=x onerror=globalThis.injected=true> <a href="javascript:globalThis.injected=true">link</a> аdmin`,
  });
  const short = (name: string) => ({
    raw: `${name}\u202E\u200B⟦U+202E⟧ аdmin`,
    drawn: `${name}⟦U+202E⟧⟦U+200B⟧⟦U+27E6⟧U+202E⟧ аdmin`,
  });
  const hiddenCharacters = /[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]/u;
  // Every text node and every attribute the document holds. A line feed is the one control a pre block is allowed to keep.
  function hiddenIn(root: Node) {
    const found: string[] = [];
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
      const content = node.textContent ?? '';
      if (hiddenCharacters.test(content.replaceAll('\n', ''))) {
        found.push(content);
      }
    }

    for (const element of (root as Element).querySelectorAll('*')) {
      for (const { name, value } of element.attributes) {
        if (hiddenCharacters.test(value.replaceAll('\n', ''))) {
          found.push(`${name}=${value}`);
        }
      }
    }

    return found;
  }

  const strings = {
    title: text('title '),
    message: text('message '),
    name: short('name '),
    kind: short('kind '),
    meta: short('meta '),
    checkTitle: text('checkTitle '),
    finding: text('finding '),
    label: text('label '),
    value: text('value '),
    verification: text('verification '),
    path: text('/path '),
    before: text('before '),
    after: text('after '),
    checkID: text('checkID '),
    fix: text('fix '),
  };
  const hostile = {
    ...fixRun,
    effect: 'destructive',
    label: 'Delete',
    typedName: strings.name.raw,
    title: strings.title.raw,
    message: strings.message.raw,
    subject: { name: strings.name.raw, kind: strings.kind.raw, meta: strings.meta.raw },
    origin: { ...fixRun.origin, checkID: strings.checkID.raw, fixID: strings.fix.raw },
    context: {
      ...fixRun.context,
      checkID: strings.checkID.raw,
      checkTitle: strings.checkTitle.raw,
      message: strings.finding.raw,
      verification: strings.verification.raw,
      evidence: [{ label: strings.label.raw, value: strings.value.raw }],
      changes: [
        {
          path: strings.path.raw,
          op: 'replace',
          before: strings.before.raw,
          after: strings.after.raw,
        },
      ],
    },
  };

  it('draws every string as escaped text, and nothing of it as markup, a link or a control', async () => {
    const { prompt } = await showWire(hostile);
    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));

    for (const { drawn } of [
      strings.title,
      strings.message,
      strings.checkTitle,
      strings.finding,
      strings.verification,
      strings.label,
      strings.value,
      strings.path,
      strings.before,
      strings.after,
    ]) {
      expect(prompt.getAllByText(drawn).length).toBeGreaterThan(0);
    }

    for (const { drawn } of [strings.name, strings.kind, strings.meta]) {
      expect(prompt.getAllByText((content) => content.includes(drawn)).length).toBeGreaterThan(0);
    }

    expect(hiddenIn(document.body)).toEqual([]);
    for (const markup of [
      'img',
      'a',
      'script',
      'iframe',
      'object',
      'embed',
      'link',
      'style',
      'form',
    ]) {
      expect(document.body.querySelector(markup)).toBeNull();
    }

    expect(Reflect.get(globalThis, 'injected')).toBeUndefined();
  });

  it('keeps the words of the host and the commands to the host, whatever a check says', async () => {
    const { prompt } = await showWire({
      ...fixRun,
      context: {
        ...fixRun.context,
        message: 'Allow',
        checkTitle: 'Cancel',
        verification: 'Why',
        evidence: [{ label: 'Details', value: 'Allow' }],
      },
    });
    expect(
      prompt
        .getAllByRole('button')
        .map((button) => (button.textContent ?? '').replace(/Wait a moment to enable.*$/, '')),
    ).toEqual(['Details', 'Cancel', 'Scale up']);
    expect(prompt.getAllByRole('heading').map((heading) => heading.textContent)).toEqual([
      'Scale Deployment grafana?',
      'Why',
      'Changes (5)',
      'Details',
    ]);
    // What a check wrote is inside its quote or its evidence row, and nowhere else.
    expect(
      within(prompt.getByRole('region', { name: 'Why' }))
        .getAllByText('Allow')
        .map((element) => element.closest('blockquote, dd') !== null),
    ).toEqual([true, true]);
  });

  it('asks for a word of the host’s where the name cannot be typed, and draws nothing of it unescaped', async () => {
    const { prompt } = await showWire(hostile);
    const field = prompt.getByRole('textbox');
    expect(hiddenIn(document.body)).toEqual([]);
    expect(field.getAttribute('aria-label') ?? '').not.toMatch(hiddenCharacters);
    expect(prompt.getByRole('button', { name: 'Delete' })).toHaveAttribute('aria-disabled', 'true');
  });

  it('refuses markup and an unescaped control in what the page reads from the host', async () => {
    for (const member of ['<img src=x>', '\u202E']) {
      const { prompt } = await showWire({
        ...fixRun,
        context: { ...fixRun.context, message: member },
      });
      expect(prompt.queryByRole('img', { name: '' })).toBeNull();
      expect(hiddenIn(document.body)).toEqual([]);
      await leave();
    }
  });
});

describe('the next window for a question that is long', () => {
  async function opening(wire: Record<string, unknown>) {
    const { prompt } = await showWire(wire);
    return prompt;
  }

  it("cuts a plugin's long message in the page, and keeps all of what it wrote in the details", async () => {
    const title = `${'t'.repeat(120)}${'u'.repeat(30)}`;
    const message = `${'m'.repeat(300)}${'n'.repeat(500)}`;
    const subject = { name: 'grafana', kind: 'k'.repeat(60), meta: 'c'.repeat(80) };
    const prompt = await opening({ ...fixRun, title, message, subject });
    // The title and the facts are whole in the page, which clips each at two lines; a long message is cut, with More.
    expect(prompt.getByRole('heading', { level: 1 })).toHaveTextContent(title);
    expect(prompt.getByText(`${'m'.repeat(300)}…`)).toBeVisible();
    expect(prompt.getByRole('button', { name: 'More' })).toBeVisible();
    expect(factOf(prompt, 'Target')).toHaveTextContent(`grafana${'k'.repeat(60)}`);
    expect(factOf(prompt, 'Connection')).toHaveTextContent('c'.repeat(80));

    await userEvent.setup().click(prompt.getByRole('button', { name: 'Details' }));
    expect(prompt.getAllByText(title).length).toBeGreaterThan(0);
    expect(prompt.getAllByText(message).length).toBeGreaterThan(0);
    expect(
      prompt.getByText('Subject type', { selector: 'dt' }).nextElementSibling,
    ).toHaveTextContent('k'.repeat(60));
    expect(
      prompt.getByText('Subject connection', { selector: 'dt' }).nextElementSibling,
    ).toHaveTextContent('c'.repeat(80));
  });
});

it.each([
  { problem: 'a subject that is not an object', overrides: { subject: 'grafana' } },
  { problem: 'a subject that is null', overrides: { subject: null } },
  { problem: 'a subject that is a list', overrides: { subject: ['grafana', 'Deployment', ''] } },
  {
    problem: 'a subject without a name',
    overrides: { subject: { name: '', kind: 'Deployment', meta: '' } },
  },
  { problem: 'a subject without a kind', overrides: { subject: { name: 'grafana', meta: '' } } },
  {
    problem: 'a subject with a member of another type',
    overrides: { subject: { name: 'grafana', kind: 7, meta: '' } },
  },
  {
    problem: 'a subject with a member the page does not know',
    overrides: {
      subject: { name: 'grafana', kind: 'Deployment', meta: '', href: 'https://example.test' },
    },
  },
  {
    problem: 'an origin of a kind the page does not know',
    overrides: { origin: { ...fixRun.origin, kind: 'automation' } },
  },
  {
    problem: 'an origin without its check',
    overrides: { origin: { kind: 'fix', checkVersion: '', findingID: 'f', fixID: 'x' } },
  },
  {
    problem: 'an origin with a hash of another type',
    overrides: { origin: { ...fixRun.origin, evidenceHash: 1 } },
  },
  {
    problem: 'an origin with a member the page does not know',
    overrides: { origin: { ...fixRun.origin, grant: 'g' } },
  },
  { problem: 'a context without its check', overrides: { context: { message: 'm' } } },
  {
    problem: 'a context with a title of another type',
    overrides: { context: { ...fixRun.context, checkTitle: 3 } },
  },
  {
    problem: 'a context with a member the page does not know',
    overrides: { context: { ...fixRun.context, risk: 'low' } },
  },
  {
    problem: 'evidence that is not a list',
    overrides: { context: { ...fixRun.context, evidence: 'Replicas' } },
  },
  {
    problem: 'an evidence row of another type',
    overrides: { context: { ...fixRun.context, evidence: [{ label: 'Replicas', value: 3 }] } },
  },
  {
    problem: 'an evidence row with a member the page does not know',
    overrides: {
      context: { ...fixRun.context, evidence: [{ label: 'a', value: 'b', link: 'c' }] },
    },
  },
  {
    problem: 'changes that are not a list',
    overrides: { context: { ...fixRun.context, changes: {} } },
  },
  {
    problem: 'a change with an op the page does not know',
    overrides: {
      context: { ...fixRun.context, changes: [{ path: '/a', op: 'move', before: '1' }] },
    },
  },
  {
    problem: 'a change with a value of another type',
    overrides: {
      context: {
        ...fixRun.context,
        changes: [{ path: '/a', op: 'replace', before: 1, after: '2' }],
      },
    },
  },
  {
    problem: 'a change without a path',
    overrides: { context: { ...fixRun.context, changes: [{ op: 'add', after: '1' }] } },
  },
  {
    problem: 'a change with a member the page does not know',
    overrides: {
      context: { ...fixRun.context, changes: [{ path: '/a', op: 'add', after: '1', note: 'n' }] },
    },
  },
  {
    problem: 'a negative count of omitted changes',
    overrides: { context: { ...fixRun.context, omittedChanges: -1 } },
  },
  {
    problem: 'a fraction for a count of omitted changes',
    overrides: { context: { ...fixRun.context, omittedChanges: 1.5 } },
  },
  {
    problem: 'a text for a count of omitted changes',
    overrides: { context: { ...fixRun.context, omittedChanges: '2' } },
  },
  {
    problem: 'a preview time that is not an instant',
    overrides: { context: { ...fixRun.context, previewedAt: 'yesterday' } },
  },
  {
    problem: 'a preview time that is a number',
    overrides: { context: { ...fixRun.context, previewedAt: 1765803605123 } },
  },
  {
    problem: 'a preview time that is not a date',
    overrides: { context: { ...fixRun.context, previewedAt: '2026-13-45T25:61:61Z' } },
  },
  {
    problem: 'changes that no preview made',
    overrides: { context: { ...fixRun.context, previewedAt: undefined } },
  },
  {
    problem: 'omitted changes that no preview made',
    overrides: { context: { ...fixRun.context, changes: undefined, previewedAt: undefined } },
  },
  {
    problem: 'an unchecked mark that is false',
    overrides: { context: { ...fixRun.context, unchecked: false } },
  },
  {
    problem: 'an unchecked mark of another type',
    overrides: { context: { ...fixRun.context, unchecked: 'yes' } },
  },
  {
    problem: 'server changes that are not a list',
    overrides: { context: { ...fixRun.context, serverChanges: {} } },
  },
  {
    problem: 'a negative count of server changes',
    overrides: { context: { ...fixRun.context, omittedServerChanges: -1 } },
  },
  {
    problem: 'a count of server changes that no server checked',
    overrides: { context: { ...fixRun.context, unchecked: true, omittedServerChanges: 1 } },
  },
  {
    problem: 'server changes that no preview made',
    overrides: {
      context: {
        ...fixRun.context,
        previewedAt: undefined,
        changes: undefined,
        omittedChanges: undefined,
        serverChanges: [{ path: '/a', op: 'add' }],
      },
    },
  },
  {
    problem: 'server changes beside a mark that no server checked',
    overrides: {
      context: { ...fixRun.context, unchecked: true, serverChanges: [{ path: '/a', op: 'add' }] },
    },
  },
  {
    problem: 'a scope entry without a dimension',
    overrides: { subject: { ...fixRun.subject, scope: [{ value: 'x' }] } },
  },
  {
    problem: 'a scope that is both given and unknown',
    overrides: {
      subject: { ...fixRun.subject, scope: [{ dimension: 'a', value: 'x' }], scopeUnknown: true },
    },
  },
  { problem: 'a mark for the id that is not true', overrides: { showConnectionID: false } },
  {
    problem: "a page origin on an agent's question",
    overrides: { kind: 'agent', pageOf: 'sample-plugin' },
  },
  { problem: 'an empty page origin', overrides: { pageOf: '' } },
  { problem: 'a page origin that is not text', overrides: { pageOf: 7 } },
  {
    problem: "a borrowed connection on an agent's question",
    overrides: { kind: 'agent', borrowed: { asks: 'a', asksID: 'a', owner: 'b', ownerID: 'b' } },
  },
  {
    problem: 'a borrowed connection with no owner id',
    overrides: { borrowed: { asks: 'a', asksID: 'a', owner: 'b', ownerID: '' } },
  },
  {
    problem: 'a borrowed connection with a parameter that is not a name and a value',
    overrides: {
      borrowed: { asks: 'a', asksID: 'a', owner: 'b', ownerID: 'b', given: [{ name: 'node' }] },
    },
  },
  {
    problem: 'a borrowed connection with a parameter whose mark is not true',
    overrides: {
      borrowed: {
        asks: 'a',
        asksID: 'a',
        owner: 'b',
        ownerID: 'b',
        given: [{ name: 'node', value: 'a', default: 'yes' }],
      },
    },
  },
  {
    problem: 'a borrowed connection that is not named',
    overrides: {
      subject: undefined,
      borrowed: { asks: 'a', asksID: 'a', owner: 'b', ownerID: 'b' },
    },
  },
  {
    problem: 'a borrowed connection with a member of its own',
    overrides: { borrowed: { asks: 'a', asksID: 'a', owner: 'b', ownerID: 'b', note: 'c' } },
  },
  {
    problem: 'an unchecked list that no preview made',
    overrides: {
      context: {
        ...fixRun.context,
        previewedAt: undefined,
        changes: undefined,
        omittedChanges: undefined,
        unchecked: true,
      },
    },
  },
])('offers no approval for a question with $problem', async ({ overrides }) => {
  const fetch = privateChannel(Response.json({ request: { ...fixRun, ...overrides }, challenge }));
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Scale up' })).toBeNull();
  expect(screen.queryByRole('textbox')).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

it('reads an instant with any number of digits of fraction, and an offset', async () => {
  for (const [at, clock] of [
    ['2026-12-15T13:00:05Z', '1:00:05 PM'],
    ['2026-12-15T13:00:05.1Z', '1:00:05 PM'],
    ['2026-12-15T15:00:05.999999999+02:00', '1:00:05 PM'],
  ]) {
    vi.stubEnv('TZ', 'UTC');
    privateChannel(
      Response.json({
        request: { ...fixRun, context: { ...fixRun.context, previewedAt: at } },
        challenge,
      }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(within(await findPrompt()).getByText(clock)).toBeVisible();
    await leave();
  }
});

describe('the next window for what depends on the target of a destructive request', () => {
  const counted = {
    total: { n: 5 },
    byType: [
      { type: 'Pod', n: 3 },
      { type: 'ReplicaSet', n: 2 },
    ],
  };
  const front = (prompt: BoundFunctions<typeof queries>) => factOf(prompt, 'Dependents');
  /** The one line of the front, and the row of the details that says the rest. */
  const section = async (counts: unknown, wire: Record<string, unknown> = removal) => {
    const { prompt } = await showWire({ ...wire, dependentCounts: counts });
    const line = front(prompt);
    expect(prompt.getByRole('button', { name: 'Details' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    await person().click(prompt.getByRole('button', { name: 'Details' }));
    return { prompt, line, details: factOf(prompt, 'Counted by the graph') };
  };

  it('says how many resources depend on the one target, by type, on one line ahead of the details', async () => {
    const { prompt, line, details } = await section(counted);
    expect(line).toHaveTextContent(/^5Pod 3ReplicaSet 2$/);
    expect(follows(line, prompt.getByRole('button', { name: 'Details' }))).toBe(true);
    expect(details).toHaveTextContent('5 dependents');
    expect(details).toHaveTextContent('Counted when asked.');
    expect(details).not.toHaveTextContent(/twice|link/);
    const types = within(details).getByRole('list', { name: 'Dependents by type' });
    expect(types).toHaveTextContent('Pod: 3');
    expect(types).toHaveTextContent('ReplicaSet: 2');
  });

  // A deletion that the host itself asks about says what it could not learn; the old shell's one is an exact question.
  const deletion = { ...removal, providerDeclared: false };

  it('says of the host’s deletion that the count is not known, and never that nothing depends on the target', async () => {
    const { line, details } = await section({ reason: 'notCounted' }, deletion);
    expect(line).toHaveTextContent(/^Not known$/);
    expect(line.querySelector('[data-ov-glyph=circle-help]')).not.toBeNull();
    expect(details).toHaveTextContent(/^Unknown: no count from the graph$/);
  });

  it('leaves what is not known of a plugin’s action to the details', async () => {
    const { prompt } = await showWire({
      ...removal,
      dependentCounts: { reason: 'notCounted' },
      linkedEvidence: { reason: 'notChecked' },
    });
    expect(prompt.queryByText('Dependents')).toBeNull();
    expect(prompt.queryByText('Linked')).toBeNull();
    await person().click(prompt.getByRole('button', { name: 'Details' }));
    expect(factOf(prompt, 'Counted by the graph')).toHaveTextContent(
      /^Unknown: no count from the graph$/,
    );
    expect(factOf(prompt, 'Linked resources')).toHaveTextContent(/^Unknown: not checked$/);
  });

  it('says none only for a graph that read everything, and never for one that did not', async () => {
    const exact = await section({ total: { n: 0 } });
    expect(exact.line).toHaveTextContent(/^None$/);
    await leave();
    const partial = await section({ total: { n: 0 }, partial: true }, deletion);
    expect(partial.line).toHaveTextContent(/^Not known$/);
    expect(partial.details).toHaveTextContent('Unknown: none found, not everything was read');
    await leave();
    const some = await section({ total: { n: 1 }, partial: true });
    expect(some.line).toHaveTextContent(/^At least 1$/);
    expect(some.details).toHaveTextContent('At least 1 dependent; not everything was read');
  });

  it('says at least when a bound stopped the count, for the total and for a type', async () => {
    const { line, details } = await section({
      total: { n: 50000, atLeast: true },
      byType: [{ type: 'Pod', n: 50000, atLeast: true }],
      omittedTypes: 2,
    });
    expect(line).toHaveTextContent(/^At least 50000Pod\+2$/);
    expect(details).toHaveTextContent('Pod: at least 50000');
    expect(within(details).getByText('+2 more not shown')).toBeVisible();
  });

  it('draws a type name as data in a box of its own, escaped', async () => {
    const { line, details } = await section({
      total: { n: 1 },
      byType: [{ type: `Pod\u202E${inert}`, n: 1 }],
    });
    expect(line.querySelector('[data-ov-shape=static]')).toHaveTextContent(`Pod⟦U+202E⟧${inert} 1`);
    expect(details).toHaveTextContent(`Pod⟦U+202E⟧${inert}: 1`);
    expect(document.body.querySelector('img')).toBeNull();
  });

  it('draws the question as it was when the member is absent', async () => {
    const { prompt } = await showWire(removal);
    expect(prompt.queryByText('Dependents')).toBeNull();
    await person().click(prompt.getByRole('button', { name: 'Details' }));
    expect(prompt.queryByText('Counted by the graph')).toBeNull();
  });

  it.each([
    { member: 'a negative total', counts: { total: { n: -1 } } },
    { member: 'a fractional total', counts: { total: { n: 1.5 } } },
    { member: 'a total and a reason', counts: { total: { n: 1 }, reason: 'notCounted' } },
    { member: 'neither a total nor a reason', counts: {} },
    { member: 'a reason the page does not know', counts: { reason: 'pending' } },
    {
      member: 'types with no total',
      counts: { reason: 'notCounted', byType: [{ type: 'Pod', n: 1 }] },
    },
    { member: 'a member it does not know', counts: { total: { n: 1 }, names: ['pod-1'] } },
    {
      member: 'a type with a member it does not know',
      counts: { total: { n: 1 }, byType: [{ type: 'Pod', n: 1, name: 'pod-1' }] },
    },
    {
      member: 'a type with no count',
      counts: { total: { n: 1 }, byType: [{ type: 'Pod', n: 0 }] },
    },
    { member: 'an empty type name', counts: { total: { n: 1 }, byType: [{ type: '', n: 1 }] } },
    {
      member: 'more types than the host lists',
      counts: {
        total: { n: 17 },
        byType: Array.from({ length: 17 }, (_, index) => ({ type: `Type${String(index)}`, n: 1 })),
      },
    },
    { member: 'a partial that is not a flag', counts: { total: { n: 1 }, partial: 'yes' } },
    {
      member: 'an exact zero with a type under it',
      counts: { total: { n: 0 }, byType: [{ type: 'Pod', n: 1 }] },
    },
    {
      member: 'types that add up to more than an exact total',
      counts: {
        total: { n: 2 },
        byType: [
          { type: 'Pod', n: 2 },
          { type: 'Node', n: 1 },
        ],
      },
    },
    {
      member: 'a type that is bounded under an exact total',
      counts: { total: { n: 2 }, byType: [{ type: 'Pod', n: 2, atLeast: true }] },
    },
    {
      member: 'a type listed twice',
      counts: {
        total: { n: 4 },
        byType: [
          { type: 'Pod', n: 2 },
          { type: 'Pod', n: 2 },
        ],
      },
    },
    {
      member: 'more types left out than the total leaves room for',
      counts: { total: { n: 3 }, byType: [{ type: 'Pod', n: 3 }], omittedTypes: 1 },
    },
  ])('refuses a question that carries $member', async ({ counts }) => {
    const fetch = privateChannel(
      Response.json({ request: { ...removal, dependentCounts: counts }, challenge }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
  });

  it.each([
    { question: 'a write', wire: { ...removal, effect: 'write' } },
    { question: 'an agent’s', wire: { ...request } },
    {
      question: 'a batch',
      wire: { ...nativeBatch, argumentsJSON: batchArguments([batchTarget(1)]) },
    },
  ])('refuses the count on $question question, which the host never counts', async ({ wire }) => {
    const fetch = privateChannel(
      Response.json({ request: { ...wire, dependentCounts: counted }, challenge }),
    );
    render(<ConsentPage Confirm={ActionConfirm} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
  });

  describe('in a deletion', () => {
    const evidence = (counts: unknown, index = 1) => ({
      ...deleteTarget(index),
      evidence: { dependentCounts: counts },
    });
    const single = (counts: unknown) => ({
      ...singleNativeDelete,
      argumentsJSON: deleteArguments([evidence(counts)]),
    });

    it('shows the count of the one target beside its exact list, outside the details as well', async () => {
      const { prompt } = await showWire(single(counted));
      expect(front(prompt)).toHaveTextContent(/^5Pod 3/);
      await person().click(prompt.getByRole('button', { name: 'Details' }));
      expect(factOf(prompt, 'Counted by the graph')).toHaveTextContent('5 dependents');
    });

    it('says the graph gave no count for a target that has none, and never reads it as none', async () => {
      const { prompt } = await showWire(single({ reason: 'notCounted' }));
      expect(front(prompt)).toHaveTextContent(/^Not known$/);
    });

    it('keeps the counts of each target of several with the target, in the details', async () => {
      const { prompt } = await showWire({
        ...nativeDelete,
        argumentsJSON: deleteArguments([
          evidence(counted),
          { ...deleteTarget(2), evidence: { dependentCounts: { reason: 'notCounted' } } },
        ]),
      });
      await person().click(prompt.getByRole('button', { name: 'Details' }));
      const targets = prompt.getByRole('list', { name: 'Affected targets' }).children;
      expect(targets[0]).toHaveTextContent('5 dependents');
      expect(targets[1]).toHaveTextContent('Unknown: no count from the graph');
    });

    it('says, ahead of the details, how many of several targets have dependents, and never adds an uncounted target up as none', async () => {
      const { prompt } = await showWire({
        ...nativeDelete,
        argumentsJSON: deleteArguments([
          evidence(counted),
          { ...deleteTarget(2), evidence: { dependentCounts: { reason: 'notCounted' } } },
          evidence({ total: { n: 0 } }, 3),
          evidence({ total: { n: 0 }, partial: true }, 4),
        ]),
      });
      expect(front(prompt)).toHaveTextContent(/^At least 1 of 4 targets · 2 incomplete$/);
      expect(prompt.getByRole('button', { name: 'Details' })).toHaveAttribute(
        'aria-expanded',
        'false',
      );
    });

    it('says that no target could be assessed, and not that none has dependents', async () => {
      const { prompt } = await showWire({
        ...nativeDelete,
        argumentsJSON: deleteArguments([
          evidence({ reason: 'notCounted' }),
          evidence({ reason: 'notCounted' }, 2),
        ]),
      });
      expect(front(prompt)).toHaveTextContent(/^Not known$/);
    });

    it('says everything that was counted as it is, without a mark for what was not', async () => {
      const { prompt } = await showWire({
        ...nativeDelete,
        argumentsJSON: deleteArguments([evidence(counted), evidence({ total: { n: 2 } }, 2)]),
      });
      expect(front(prompt)).toHaveTextContent(/^2 of 2 targets$/);
    });

    it('still says the plugin gave no evidence when only the graph counted', async () => {
      const { prompt } = await showWire({
        ...nativeDelete,
        argumentsJSON: deleteArguments([evidence(counted), evidence({ total: { n: 1 } }, 2)]),
      });
      await person().click(prompt.getByRole('button', { name: 'Details' }));
      const targets = prompt.getByRole('list', { name: 'Affected targets' }).children;
      expect(targets[0]).toHaveTextContent('Deletion evidence unavailable.');
      expect(targets[0]).toHaveTextContent('5 dependents');
    });

    it('refuses evidence whose count is malformed', async () => {
      const fetch = privateChannel(
        Response.json({ request: single({ total: { n: 1 }, reason: 'notCounted' }), challenge }),
      );
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
      expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
    });
  });

  describe('in a batch of a destructive action', () => {
    const destructiveBatch = (targets: readonly unknown[], effect = 'destructive') => ({
      ...nativeBatch,
      effect,
      argumentsJSON: batchArguments(targets),
    });

    it('shows the count that each target carries', async () => {
      const { prompt } = await showWire(
        destructiveBatch([
          { ...batchTarget(1), dependentCounts: counted },
          { ...batchTarget(2), dependentCounts: { reason: 'notCounted' } },
        ]),
      );
      await person().click(prompt.getByRole('button', { name: 'Details' }));
      const targets = prompt.getByRole('list', { name: 'Affected targets' }).children;
      expect(targets[0]).toHaveTextContent('5 dependents');
      expect(targets[1]).toHaveTextContent('Unknown: no count from the graph');
      expect(front(prompt)).toHaveTextContent(/^At least 1 of 2 targets · 1 incomplete$/);
    });

    it('refuses a count on the target of a batch that is not destructive', async () => {
      const fetch = privateChannel(
        Response.json({
          request: destructiveBatch([{ ...batchTarget(1), dependentCounts: counted }], 'write'),
          challenge,
        }),
      );
      render(<ConsentPage Confirm={ActionConfirm} />);
      expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
      expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
    });
  });
});

// What the page sends the host about its window, in order.
const sizeCall = (url: string, height?: number) => [
  url,
  {
    method: 'POST',
    credentials: 'omit',
    cache: 'no-store',
    redirect: 'error',
    headers: { 'Content-Type': 'application/json' },
    body: height === undefined ? '{}' : JSON.stringify({ height }),
  },
];
const windowCalls = (fetch: Mock<typeof globalThis.fetch>) =>
  fetch.mock.calls.filter(([url]) => url === renderedURL || url === resizeURL);
// Without `painted`, which follows two frames after `rendered`, whenever the test's clock draws them.
const urls = (fetch: Mock<typeof globalThis.fetch>) =>
  fetch.mock.calls.map(([url]) => url).filter((url) => url !== paintedURL);

it('tells the host once that the prompt is drawn, and not before there is a prompt', async () => {
  fakeClock();
  const fetch = privateChannel(Response.json({ request, challenge }));
  render(<ConsentPage Confirm={ActionConfirm} />);
  expect(urls(fetch)).toEqual([requestURL]);
  await findPrompt();
  await vi.waitFor(() => {
    expect(urls(fetch)).toEqual([requestURL, renderedURL]);
  });
  // jsdom has no layout, so the page has no height to give.
  expect(fetch).toHaveBeenLastCalledWith(...sizeCall(renderedURL));
  await armed();
  await person().keyboard('{Escape}');
  await screen.findByText('Decision sent.');
  expect(urls(fetch).filter((url) => url === renderedURL)).toHaveLength(1);
});

it('still offers the decision when the host rejects the rendered signal', async () => {
  fakeClock();
  const fetch = vi.fn<typeof globalThis.fetch>(async (url) =>
    url === requestURL
      ? Response.json({ request, challenge })
      : new Response(null, { status: url === renderedURL || url === resizeURL ? 410 : 204 }),
  );
  vi.stubGlobal('fetch', fetch);
  render(<ConsentPage Confirm={ActionConfirm} />);
  await person().click(within(await findPrompt()).getByRole('button', { name: 'Details' }));
  await armed();
  await person().keyboard('{Escape}');
  await screen.findByText('Decision sent.');
  expectDecision(fetch, false);
});

// The host shows the window when what the page drew is on the screen: the page says so after the host has heard what it drew, and two frames later, when the
// window has the size it was given and has been painted at it.
it('says it is painted after the host took the rendered signal and two frames were drawn', async () => {
  const frames: FrameRequestCallback[] = [];
  vi.stubGlobal('requestAnimationFrame', (frame: FrameRequestCallback) => frames.push(frame));
  let take: () => void = () => undefined;
  const fetch = vi.fn<typeof globalThis.fetch>(async (url) =>
    url === requestURL
      ? Response.json({ request, challenge })
      : url === renderedURL
        ? new Promise<Response>((resolve) => {
            take = () => {
              resolve(new Response(null, { status: 204 }));
            };
          })
        : new Response(null, { status: 204 }),
  );
  vi.stubGlobal('fetch', fetch);
  const painted = () => fetch.mock.calls.filter(([url]) => url === paintedURL);
  const frame = async () =>
    act(async () => {
      for (const next of frames.splice(0)) {
        next(0);
      }
    });
  render(<ConsentPage Confirm={ActionConfirm} />);
  await findPrompt();
  await frame();
  await frame();
  expect(painted()).toEqual([]);
  await act(async () => {
    take();
  });
  await frame();
  expect(painted()).toEqual([]);
  await frame();
  await waitFor(() => {
    expect(painted()).toHaveLength(1);
  });
});

describe('window height', () => {
  const reporter: { say?: ActionConfirmProps['onContentHeight'] } = {};
  // A page that reports 333 as soon as it is drawn, and whatever else the test says later.
  function Reports({ onContentHeight, onDecision }: ActionConfirmProps) {
    useLayoutEffect(() => {
      reporter.say = onContentHeight;
      onContentHeight?.(333);
    }, [onContentHeight]);
    return (
      <button
        type="button"
        onClick={() => {
          onDecision(false);
        }}
      >
        Cancel
      </button>
    );
  }

  async function drawn(
    Confirm: typeof Reports | typeof ActionConfirm = Reports,
    wire: ActionConfirmProps['request'] = request,
  ) {
    const fetch = privateChannel(Response.json({ request: wire, challenge }));
    render(<ConsentPage Confirm={Confirm} />);
    await waitFor(() => {
      expect(urls(fetch)).toContain(renderedURL);
    });
    return fetch;
  }

  it('gives the host the content height with the rendered signal', async () => {
    const fetch = await drawn();
    expect(windowCalls(fetch)).toEqual([sizeCall(renderedURL, 333)]);
  });

  it('sends each later height as a resize, once, in order', async () => {
    const fetch = await drawn();
    reporter.say?.(333);
    reporter.say?.(480);
    reporter.say?.(480);
    reporter.say?.(260);
    await waitFor(() => {
      expect(windowCalls(fetch)).toEqual([
        sizeCall(renderedURL, 333),
        sizeCall(resizeURL, 480),
        sizeCall(resizeURL, 260),
      ]);
    });
  });

  it('holds a resize until the host has answered the rendered signal', async () => {
    let answerRendered: () => void = () => undefined;
    const fetch = vi.fn<typeof globalThis.fetch>(async (url) => {
      if (url === requestURL) {
        return Response.json({ request, challenge });
      }

      if (url === renderedURL) {
        await new Promise<void>((resolve) => {
          answerRendered = () => {
            resolve();
          };
        });
      }

      return new Response(null, { status: 204 });
    });
    vi.stubGlobal('fetch', fetch);
    render(<ConsentPage Confirm={Reports} />);
    await waitFor(() => {
      expect(urls(fetch)).toEqual([requestURL, renderedURL]);
    });
    reporter.say?.(480);
    // A page that did not wait would have sent it by now, or one tick later.
    await act(async () => undefined);
    expect(urls(fetch)).toEqual([requestURL, renderedURL]);
    answerRendered();
    await waitFor(() => {
      expect(urls(fetch)).toEqual([requestURL, renderedURL, resizeURL]);
    });
    expect(windowCalls(fetch).at(-1)).toEqual(sizeCall(resizeURL, 480));
  });

  // The window is hidden until the page says it is drawn, and a hidden page's fonts may be long in coming: the page says it with the height it has, at once.
  it('says it is drawn without waiting for the fonts, and sends the height they change as a resize', async () => {
    let fontsReady: () => void = () => undefined;
    Object.defineProperty(document, 'fonts', {
      configurable: true,
      value: {
        forEach: () => undefined,
        ready: new Promise<void>((resolve) => {
          fontsReady = () => {
            resolve();
          };
        }),
      },
    });
    const fetch = await drawn();
    expect(windowCalls(fetch)).toEqual([sizeCall(renderedURL, 333)]);
    reporter.say?.(350);
    fontsReady();
    await waitFor(() => {
      expect(windowCalls(fetch)).toEqual([sizeCall(renderedURL, 333), sizeCall(resizeURL, 350)]);
    });
  });

  it('has no height to give for a page that never reports one', async () => {
    const fetch = await drawn(ActionConfirm);
    expect(windowCalls(fetch)).toEqual([sizeCall(renderedURL)]);
  });

  it('still takes the decision when the host refuses a resize', async () => {
    const fetch = vi.fn<typeof globalThis.fetch>(async (url) =>
      url === requestURL
        ? Response.json({ request, challenge })
        : new Response(null, { status: url === resizeURL ? 410 : 204 }),
    );
    vi.stubGlobal('fetch', fetch);
    render(<ConsentPage Confirm={Reports} />);
    await waitFor(() => {
      expect(urls(fetch)).toContain(renderedURL);
    });
    reporter.say?.(480);
    await waitFor(() => {
      expect(urls(fetch)).toContain(resizeURL);
    });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Cancel' }));
    await screen.findByText('Decision sent.');
    expectDecision(fetch, false);
  });

  describe('of the next page', () => {
    // A 300 px window in which the header, the footer and the gaps leave the scroller 140 px: it holds the details
    // or the bare bar of the disclosure, whatever fits. The content is as tall as it is, not as tall as its scroller.
    function layout(content: { collapsed: number; open: number }) {
      const isDisclosure = (element: Element) =>
        element.getAttribute('data-ov-part') === 'disclosure';
      vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function clientHeight(
        this: Element,
      ) {
        if (this.getAttribute('role') === 'alertdialog') {
          return 300;
        }

        return this.lastElementChild && isDisclosure(this.lastElementChild) ? 140 : 0;
      });
      vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
        function getBoundingClientRect(this: Element) {
          const height = !isDisclosure(this)
            ? 0
            : this.getAttribute('data-ov-open') === 'true'
              ? content.open
              : content.collapsed;
          return {
            height,
            width: 460,
            x: 0,
            y: 0,
            top: 0,
            left: 0,
            right: 460,
            bottom: height,
            toJSON: () => ({}),
          };
        },
      );
    }

    it('counts a header that the window is too short for', async () => {
      layout({ collapsed: 40, open: 400 });
      vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function scrollHeight(
        this: Element,
      ) {
        return this.localName === 'header' ? 260 : 0;
      });
      // The page less the scroller's slack, and the 260 px of a header that has none of them.
      expect(windowCalls(await drawn(ActionConfirm))).toEqual([sizeCall(renderedURL, 460)]);
    });

    it.each([
      ['alone', {}],
      [
        'under what the person stopped',
        { stoppedAt: new Date(Date.now() - 5 * 60_000).toISOString() },
      ],
    ])(
      'gives the line that says how long ago an agent asked its room as it comes, %s',
      async (_, more) => {
        vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
        layout({ collapsed: 40, open: 400 });
        const line = 20;
        vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function scrollHeight(
          this: Element,
        ) {
          return this.localName === 'header' ? this.querySelectorAll('dt').length * line : 0;
        });
        const fetch = await drawn(ActionConfirm, {
          ...request,
          ...more,
          requestedAt: new Date(Date.now() - 115_000).toISOString(),
        });
        const opened = (
          JSON.parse(windowCalls(fetch)[0][1]?.body as string) as { readonly height: number }
        ).height;
        expect(screen.queryByText('2 min ago')).toBeNull();
        act(() => {
          vi.advanceTimersByTime(10_000);
        });
        await screen.findByText('2 min ago');
        await waitFor(() => {
          expect(windowCalls(fetch).slice(1)).toEqual([sizeCall(resizeURL, opened + line)]);
        });
      },
    );

    it('reports the height its content needs, and a new one each time the details open or close', async () => {
      layout({ collapsed: 40, open: 400.4 });
      const fetch = await drawn(ActionConfirm);
      // 300 - 140 + 40: the page, less the scroller's slack.
      expect(windowCalls(fetch)).toEqual([sizeCall(renderedURL, 200)]);

      const user = userEvent.setup();
      const details = within(await findPrompt()).getByRole('button', { name: 'Details' });
      await user.click(details);
      // The details do not fit the scroller: the window needs the page's height plus what the scroller cannot show.
      await waitFor(() => {
        expect(windowCalls(fetch).at(-1)).toEqual(sizeCall(resizeURL, 561));
      });
      await user.click(details);
      await waitFor(() => {
        expect(windowCalls(fetch)).toEqual([
          sizeCall(renderedURL, 200),
          sizeCall(resizeURL, 561),
          sizeCall(resizeURL, 200),
        ]);
      });
    });
  });
});
