import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi, type Mock } from 'vitest';
import { ActionConfirm as CurrentActionConfirm } from '../ui/consent/ActionConfirm';
import { ActionConfirm as NextActionConfirm } from '../ui-next/consent/ActionConfirm';
import { ConsentPage, type ActionConfirmProps } from './ConsentPage';

// jsdom has no modal top layer. Keep its open state so the real controls can receive focus.
HTMLDialogElement.prototype.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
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
  origin: 'external-agent',
  sessionID: 'host-agent-session',
  credentialID: 'host-credential',
  mcpName: 'remove_object',
  pluginName: 'Sample plugin',
  connectionName: 'Sample connection',
  argumentsJSON: parameters,
  target: {
    Provider: 'sample-plugin', Connection: 'connection-42', ResourceType: 'objects/v1',
    Object: inert, Action: 'remove', Scope: { scope: 'test-scope' },
  },
};

function privateChannel(response: Response) {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(response)
    .mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

const requestURL = '/__omniview_consent/request';
const answerURL = '/__omniview_consent/answer';
const findDialog = async () => screen.findByRole('dialog', { name: 'Allow action request?' });

function expectDecision(fetch: Mock<typeof globalThis.fetch>, approved: boolean) {
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL, answerURL]);
  expect(fetch).toHaveBeenNthCalledWith(1, requestURL, expect.objectContaining({ credentials: 'omit', cache: 'no-store', redirect: 'error' }));
  expect(fetch).toHaveBeenNthCalledWith(2, answerURL, {
    method: 'POST', credentials: 'omit', cache: 'no-store', redirect: 'error',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ challenge, approved }),
  });
}

for (const { flavour, Confirm, denyLabel } of [
  { flavour: 'current', Confirm: CurrentActionConfirm, denyLabel: 'Deny' },
  { flavour: 'next', Confirm: NextActionConfirm, denyLabel: 'Cancel' },
]) {
  describe(`${flavour} consent`, () => {
    it('puts the host-bound action, actor and target before potentially provider-supplied prose', async () => {
      const fetch = privateChannel(Response.json({ request, challenge }));
      render(<ConsentPage Confirm={Confirm} />);
      const prompt = within(await findDialog());
      const prose = prompt.getByRole('region', { name: 'Request details (may include provider text)' });
      const boundTarget = prompt.getByLabelText('Target');
      const rawParameters = prompt.getByLabelText('Parameters');
      const stage = prompt.getByText('Exact action');
      const actionID = prompt.getByText('Action ID').nextElementSibling;
      const requestID = prompt.getByText(request.id);
      const actor = prompt.getByText('External agent');
      const session = prompt.getByText(request.sessionID);
      const effect = prompt.getByText('Effect').nextElementSibling;
      const incarnation = prompt.getByText('Incarnation').nextElementSibling;
      expect(actionID).toHaveTextContent('remove');
      expect(effect).toHaveTextContent('Provider-declared hint (unverified): destructive');
      expect(incarnation).toHaveTextContent('object-incarnation');
      for (const fact of [stage, actionID, requestID, actor, session, effect, incarnation, boundTarget, rawParameters]) {
        expect(fact).toBeVisible();
        expect(fact!.compareDocumentPosition(prose) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
      }

      expect(within(prose).getByText(request.title)).toBeVisible();
      expect(within(prose).getByText(request.message)).toBeVisible();
      expect(boundTarget.textContent).toBe(JSON.stringify(request.target, null, 2));
      expect(rawParameters.textContent).toBe(parameters);
      expect(prompt.queryByRole('img')).toBeNull();
      expect(fetch).toHaveBeenCalledTimes(1);
    });

    it('exposes hidden characters in identifiers, prose and raw parameters without rounding', async () => {
      const hidden = '\u202Edorp\u202C\u200B\u{E0100}⟦U+202E⟧';
      const visible = '⟦U+202E⟧dorp⟦U+202C⟧⟦U+200B⟧⟦U+E0100⟧⟦U+27E6⟧U+202E⟧';
      privateChannel(Response.json({
        challenge,
        request: {
          ...request,
          title: `Label ${hidden}\u0007`,
          target: { ...request.target, Action: `remove${hidden}`, Object: hidden },
          argumentsJSON: `{"n":9007199254740993,"d":0.123456789012345678900,"z":-0,"text":"${hidden}","escape":"\\u202E"}`,
        },
      }));
      render(<ConsentPage Confirm={Confirm} />);
      const prompt = within(await findDialog());
      expect(prompt.getByText('Action ID').nextElementSibling).toHaveTextContent(`remove${visible}`);
      expect(prompt.getByLabelText('Target').textContent).toContain(`"Object": "${visible}"`);
      expect(prompt.getByText(`Label ${visible}⟦U+0007⟧`)).toBeVisible();
      expect(prompt.getByLabelText('Parameters').textContent).toBe(
        `{"n":9007199254740993,"d":0.123456789012345678900,"z":-0,"text":"${visible}","escape":"\\u202E"}`,
      );
    });

    it('focuses denial even for a read, so Enter cannot approve', async () => {
      const fetch = privateChannel(Response.json({ request: { ...request, effect: 'read' }, challenge }));
      render(<ConsentPage Confirm={Confirm} />);
      const dialog = await findDialog();
      expect(within(dialog).getByRole('button', { name: denyLabel })).toHaveFocus();
      await userEvent.setup().keyboard('{Enter}');
      await screen.findByText('Decision sent.');
      expectDecision(fetch, false);
    });

    it('warns about copying the bearer credential before the request details', async () => {
      const credentialCopy = {
        ...request,
        stage: 'credential',
        origin: 'trusted-ui',
        providerDeclared: false,
        title: 'Copy MCP relay credential',
        message: 'The clipboard will contain a credential.',
        effect: 'write',
        argumentsJSON: '{"format":"MCP client configuration (JSON)"}',
        target: { Provider: '', Connection: '', ResourceType: '', Object: '', Action: 'relay.settings.copy-credential', Scope: null },
        pluginName: '',
        connectionName: '',
        incarnation: '',
      } satisfies ActionConfirmProps['request'];
      privateChannel(Response.json({ request: credentialCopy, challenge }));
      render(<ConsentPage Confirm={Confirm} />);
      const prompt = within(await findDialog());
      const stage = prompt.getByText('Approval stage').nextElementSibling;
      expect(stage).toHaveTextContent('Copy bearer credential to clipboard');
      expect(stage).toHaveTextContent('Anyone with the copied credential can use the relay as allowed by its policy.');
      expect(stage!.compareDocumentPosition(prompt.getByLabelText('Parameters')) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
      expect(prompt.queryByText('Host settings change')).toBeNull();
      expect(prompt.getByRole('button', { name: denyLabel })).toHaveFocus();
    });

    it('denies on Escape, not just via the deny control', async () => {
      const fetch = privateChannel(Response.json({ request, challenge }));
      render(<ConsentPage Confirm={Confirm} />);
      const dialog = await findDialog();
      fireEvent(dialog, new Event('cancel', { cancelable: true }));
      await screen.findByText('Decision sent.');
      expectDecision(fetch, false);
    });

    it('requires the explicit approval control and submits at most one answer', async () => {
      const fetch = privateChannel(Response.json({
        request: { ...request, origin: 'trusted-ui', sessionID: 'human-window', label: denyLabel },
        challenge,
      }));
      render(<ConsentPage Confirm={Confirm} />);
      const prompt = within(await findDialog());
      expect(prompt.getByText('You (IDE window, including its plugins)')).toBeVisible();
      expect(prompt.getByText('human-window')).toBeVisible();
      const allow = prompt.getByRole('button', { name: 'Allow' });
      const deny = prompt.getByRole('button', { name: denyLabel });
      act(() => {
        fireEvent.click(allow);
        fireEvent.click(deny);
      });
      await screen.findByText('Decision sent.');
      expectDecision(fetch, true);
      expect(screen.queryByRole('dialog')).toBeNull();
    });
  });
}

it.each([
  { stage: 'group', label: 'Connection and resolution', description: 'It does not approve an exact action.', proseHeading: 'Request details (may include provider text)' },
  { stage: 'exact', label: 'Exact action', description: 'Allows the requested action on the target shown below.', proseHeading: 'Request details (may include provider text)' },
  { stage: 'settings', label: 'Host settings change', description: 'Allows the specified change to host settings.', proseHeading: 'Host details' },
])('distinguishes $stage effect classification from prose provenance', async ({ stage, label, description, proseHeading }) => {
  privateChannel(Response.json({ request: { ...request, stage, providerDeclared: false }, challenge }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
  const prompt = within(await findDialog());
  const stageRow = prompt.getByText('Approval stage').nextElementSibling;
  expect(stageRow).toHaveTextContent(label);
  expect(stageRow).toHaveTextContent(description);
  expect(prompt.getByText('Effect').nextElementSibling).toHaveTextContent('Host classification: destructive');
  expect(within(prompt.getByRole('region', { name: proseHeading })).getByText(request.title)).toBeVisible();
  if (stage !== 'settings') {
    expect(prompt.queryByRole('region', { name: 'Host details' })).toBeNull();
  }
});

it.each([
  { missing: 'agent session', fields: { sessionID: '' } },
  { missing: 'approval stage', fields: { stage: undefined } },
  { missing: 'effect provenance', fields: { providerDeclared: undefined } },
])('offers no approval without $missing', async ({ fields }) => {
  const fetch = privateChannel(Response.json({ request: { ...request, ...fields }, challenge }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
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
  return { ...batchTarget(index), expectedRevision: `revision-${index}` };
}

const batchTargets = [
  { reference: { address: batchTarget(1).reference.address } },
  ...Array.from({ length: 49 }, (_, index) => batchTarget(index + 2)),
];
const batchInput = '{"kind":"double","value":-0}';
const nativeBatch = {
  ...request,
  stage: 'action-batch',
  origin: 'trusted-ui',
  pluginID: 'routing-plugin',
  credentialID: '',
  mcpName: '',
  incarnation: '',
  target: { ...request.target, Provider: 'routing-plugin', Object: '', Scope: null, Action: 'restart' },
};

function batchArguments(targets: readonly unknown[]) {
  return `{"route":{"connection":"connection-42"},"input":${batchInput},"targets":${JSON.stringify(targets)}}`;
}

it('shows all 50 pinned batch targets and exact common input in one native approval', async () => {
  const argumentsJSON = batchArguments(batchTargets);
  const fetch = privateChannel(Response.json({ request: { ...nativeBatch, argumentsJSON }, challenge }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.getByText('Exact action batch')).toBeVisible();
  expect(dialog.getByText('You (IDE window, including its plugins)')).toBeVisible();
  const targets = within(dialog.getByRole('list', { name: 'Affected targets' })).getAllByRole('listitem');
  expect(targets).toHaveLength(50);
  expect(targets[0]).toHaveTextContent('object-1');
  expect(within(targets[0]).getByText('Not pinned')).toBeVisible();
  expect(targets[49]).toHaveTextContent('object-50');
  expect(targets[49]).toHaveTextContent('host-resource-authority');
  expect(targets[49]).toHaveTextContent('⟦U+202E⟧remote');
  expect(targets[49]).toHaveTextContent('incarnation-50');
  expect(dialog.queryByText('Expected revision')).toBeNull();
  expect(dialog.getByLabelText('Parameters')).toHaveTextContent(batchInput);
  await userEvent.setup().click(dialog.getByRole('button', { name: 'Allow' }));
  await screen.findByText('Decision sent.');
  expectDecision(fetch, true);
});

it.each([
  { problem: '51 targets', overrides: { argumentsJSON: batchArguments([...batchTargets, batchTarget(51)]) } },
  { problem: 'no targets', overrides: { argumentsJSON: batchArguments([]) } },
  { problem: 'duplicate targets', overrides: { argumentsJSON: batchArguments([batchTarget(1), batchTarget(1)]) } },
  { problem: 'an unsupported revision', overrides: { argumentsJSON: batchArguments([deleteTarget(1)]) } },
  { problem: 'conflicting IDs inside one address', overrides: { argumentsJSON: batchArguments([batchTarget(1)]).replace('"id":', '"id":"different-id","id":') } },
  { problem: 'invalid JSON', overrides: { argumentsJSON: '{"targets":[' } },
  { problem: 'unknown input tag', overrides: { argumentsJSON: batchArguments([batchTarget(1)]).replace('"double"', '"unknown"') } },
  { problem: 'missing object identity', overrides: { argumentsJSON: batchArguments([{ reference: { address: { id: 'impostor' } } }]) } },
  { problem: 'wrong access route', overrides: { argumentsJSON: batchArguments([batchTarget(1)]).replace('connection-42', 'foreign') } },
  { problem: 'foreign provider', overrides: { pluginID: 'foreign', argumentsJSON: batchArguments([batchTarget(1)]) } },
  { problem: 'foreign origin', overrides: { origin: 'external-agent', argumentsJSON: batchArguments([batchTarget(1)]) } },
  { problem: 'false host effect provenance', overrides: { providerDeclared: false, argumentsJSON: batchArguments([batchTarget(1)]) } },
])('fails closed on a batch with $problem', async ({ overrides }) => {
  const fetch = privateChannel(Response.json({ request: { ...nativeBatch, ...overrides }, challenge }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

const nativeDelete = {
  ...nativeBatch,
  stage: 'resource-delete',
  providerDeclared: false,
  target: { ...nativeBatch.target, Action: '@host/delete' },
};

function deleteArguments(targets: readonly unknown[]) {
  return JSON.stringify({ route: { connection: 'connection-42' }, input: { kind: 'null' }, targets });
}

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
          ...target.reference.address, id, type,
          scope: [
            { dimension: `${dimension}\u2067`, value: region },
            { dimension: 'partition', value: index === 0 ? '' : inert },
          ],
        },
      },
    };
  });
  privateChannel(Response.json({
    challenge,
    request: {
      ...nativeDelete,
      target: { ...nativeDelete.target, ResourceType: type },
      argumentsJSON: deleteArguments(affected),
    },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const dialog = within(await findDialog());
  const entries = dialog.getByRole('list', { name: 'Affected targets' }).children;
  expect(entries).toHaveLength(2);
  for (const [index, { reference, expectedRevision }] of affected.entries()) {
    const entry = within(entries[index] as HTMLElement);
    const expectedID = `same-${inert}⟦U+202E⟧`;
    const expectedType = 'objects/v1⟦U+200D⟧';
    const expectedDimension = `${dimension}⟦U+2067⟧`;
    const expectedRegion = index === 0 ? 'west⟦U+200B⟧' : 'east';

    expect(entry.getByText('Resource ID').nextElementSibling?.querySelector('bdi')).toBeVisible();
    expect(entry.getByText('Resource ID').nextElementSibling?.querySelector('bdi')?.textContent).toBe(expectedID);
    expect(entry.getByText('Resource type').nextElementSibling?.querySelector('bdi')).toBeVisible();
    expect(entry.getByText('Resource type').nextElementSibling?.querySelector('bdi')?.textContent).toBe(expectedType);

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
    expect(exactAddress?.textContent).toBe(JSON.stringify({
      ...reference.address,
      id: expectedID,
      type: expectedType,
      scope: [
        { dimension: expectedDimension, value: expectedRegion },
        reference.address.scope[1],
      ],
    }, null, 2));
    expect(entry.getByText('Incarnation').nextElementSibling?.textContent).toBe(reference.incarnation);
    expect(entry.getByText('Expected revision').nextElementSibling?.textContent).toBe(expectedRevision);
  }

  expect(dialog.queryByRole('img')).toBeNull();
});

it('shows native deletion warnings and exact dependents without implying missing evidence is safe', async () => {
  const warning = `${inert}\u202E`;
  const boundDependent = batchTarget(3).reference;
  const affected = [
    { ...deleteTarget(1), evidence: {
      propagation: 'Foreground',
      finalizers: ['pending-finalizer'],
      dependents: [boundDependent],
      warnings: [warning],
    } },
    deleteTarget(2),
  ];
  privateChannel(Response.json({ challenge, request: { ...nativeDelete, argumentsJSON: deleteArguments(affected) } }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.getByText('Resource deletion')).toBeVisible();
  expect(dialog.getByText('Effect').nextElementSibling).toHaveTextContent('Host classification: destructive');
  const targets = dialog.getByRole('list', { name: 'Affected targets' }).children;
  expect(targets).toHaveLength(2);
  expect(targets[0]).toHaveTextContent('revision-1');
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
    Scope: { authority: 'host-resource-authority', 'resource-scope': '[{"dimension":"scope","value":"test-scope"}]' },
  },
  incarnation: 'incarnation-1',
};

it('supports a single deletion when its exact pins match the native summary', async () => {
  privateChannel(Response.json({
    challenge,
    request: { ...singleNativeDelete, argumentsJSON: deleteArguments([deleteTarget(1)]) },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const dialog = within(await findDialog());
  const target = dialog.getByRole('listitem');
  expect(target).toHaveTextContent('object-1');
  expect(target).toHaveTextContent('incarnation-1');
  expect(target).toHaveTextContent('revision-1');
});

it('matches the singleton deletion scope by dimension, not by order', async () => {
  const target = deleteTarget(1);
  const scope = [{ dimension: 'location', value: 'one' }, { dimension: 'scope', value: 'test-scope' }];
  privateChannel(Response.json({
    challenge,
    request: {
      ...singleNativeDelete,
      target: {
        ...singleNativeDelete.target,
        Scope: { ...singleNativeDelete.target.Scope, 'resource-scope': JSON.stringify([...scope].reverse()) },
      },
      argumentsJSON: deleteArguments([{ ...target, reference: { ...target.reference, address: { ...target.reference.address, scope } } }]),
    },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const entry = within(await findDialog()).getByRole('listitem');
  expect(entry).toHaveTextContent('location');
  expect(entry).toHaveTextContent('test-scope');
});

it('matches a nil Go routing scope to the SDK’s empty canonical address scope', async () => {
  const target = deleteTarget(1);
  privateChannel(Response.json({
    challenge,
    request: {
      ...singleNativeDelete,
      target: {
        ...singleNativeDelete.target,
        Scope: { ...singleNativeDelete.target.Scope, 'resource-scope': 'null' },
      },
      argumentsJSON: deleteArguments([{ ...target, reference: { ...target.reference, address: { ...target.reference.address, scope: [] } } }]),
    },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const entry = within(await findDialog()).getByRole('listitem');
  const scope = within(entry).getByText('Scope').nextElementSibling;
  expect(scope).toBeVisible();
  expect(scope).toHaveTextContent(/^No scope dimensions$/);
  expect(entry).toHaveTextContent('"scope": []');
});

it.each([
  { problem: 'a contradictory authority', scope: { ...singleNativeDelete.target.Scope, authority: 'foreign' } },
  { problem: 'a contradictory scope value', scope: { ...singleNativeDelete.target.Scope, 'resource-scope': '[{"dimension":"scope","value":"foreign"}]' } },
  { problem: 'duplicate scope fields', scope: { ...singleNativeDelete.target.Scope, 'resource-scope': '[{"dimension":"scope","value":"foreign","value":"test-scope"}]' } },
])('refuses singleton deletion with $problem', async ({ scope }) => {
  const fetch = privateChannel(Response.json({
    challenge,
    request: {
      ...singleNativeDelete,
      target: { ...singleNativeDelete.target, Scope: scope },
      argumentsJSON: deleteArguments([deleteTarget(1)]),
    },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

it('preserves legacy exact deletion requests with an explicitly unpinned incarnation', async () => {
  privateChannel(Response.json({
    challenge,
    request: { ...request, target: { ...request.target, Action: 'delete' }, incarnation: '' },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.getByText('Exact action')).toBeVisible();
  expect(dialog.getByText('Incarnation').nextElementSibling).toHaveTextContent('Not pinned');
});

it.each([
  { problem: 'an invalid warning list', argumentsJSON: deleteArguments([{ ...deleteTarget(1), evidence: { warnings: { hidden: 'Not a list' } } }]) },
  { problem: 'duplicate warning fields', argumentsJSON: deleteArguments([{ ...deleteTarget(1), evidence: { warnings: ['visible'] } }]).replace('"warnings":', '"warnings":["hidden"],"warn\\u0069ngs":') },
  { problem: 'a missing revision', argumentsJSON: deleteArguments([batchTarget(1)]) },
  { problem: 'a missing incarnation', argumentsJSON: deleteArguments([{ ...deleteTarget(1), reference: { address: batchTarget(1).reference.address } }]) },
  { problem: 'a different incarnation in its summary', argumentsJSON: deleteArguments([deleteTarget(1)]), incarnation: 'different' },
  ...['label', 'displayName', 'kind', 'qualifier'].map(field => ({
    problem: `an injected ${field}`,
    argumentsJSON: deleteArguments([{ ...deleteTarget(1), [field]: `Wrong target ${inert}` }]),
    incarnation: undefined,
  })),
])('does not offer native deletion approval with $problem', async ({ argumentsJSON, incarnation }) => {
  const request = {
    ...singleNativeDelete,
    incarnation: incarnation ?? singleNativeDelete.incarnation,
    argumentsJSON,
  };
  const fetch = privateChannel(Response.json({ challenge, request }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

const commandParameters = `{"fraction":0.123456789012345678900,"number":9007199254740993,"nested":{"input":{"different":true}},"text":"${inert}"}`;
const nativeCommand = {
  ...nativeBatch,
  stage: 'command',
  pluginID: 'sample-plugin',
  providerDeclared: true,
  effect: 'write',
  label: `Purge ${inert}\u202E`,
  target: {
    Provider: 'sample-plugin', Action: 'sample-plugin/run-editor', Connection: 'connection-42',
    ResourceType: '', Object: '', Scope: null,
  },
  argumentsJSON: `{"point":"owner-plugin/focus","offer":"sample-plugin/run-editor","label":"Run editor command","target":{"subject":"opaque-subject","scopeKey":"opaque-scope","connection":"connection-42","label":"Visible target"},"input":${commandParameters}}`,
};

it('shows the native command identity and exact parameters without disclosing opaque target keys', async () => {
  privateChannel(Response.json({ request: nativeCommand, challenge }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const prompt = await findDialog();
  const dialog = within(prompt);
  expect(dialog.getByText('Extension command')).toBeVisible();
  expect(dialog.getByText('owner-plugin/focus')).toBeVisible();
  expect(dialog.getByText('Action ID').nextElementSibling).toHaveTextContent('sample-plugin/run-editor');
  expect(dialog.getByText('Run editor command')).toBeVisible();
  expect(dialog.getByText(`Purge ${inert}⟦U+202E⟧`)).toBeVisible();
  expect(dialog.getByRole('button', { name: 'Allow' })).toBeVisible();
  expect(dialog.getByText('Visible target')).toBeVisible();
  expect(dialog.getByLabelText('Parameters').textContent).toBe(commandParameters);
  expect(prompt).not.toHaveTextContent(/opaque-subject|opaque-scope/);
  expect(dialog.queryByRole('img')).toBeNull();
});

it('can approve an exact command from a context without a connection or display label', async () => {
  const fetch = privateChannel(Response.json({
    challenge,
    request: {
      ...nativeCommand,
      target: { ...nativeCommand.target, Connection: '' },
      argumentsJSON: nativeCommand.argumentsJSON.replace(',"connection":"connection-42","label":"Visible target"', ''),
    },
  }));
  render(<ConsentPage Confirm={NextActionConfirm} />);

  const dialog = within(await findDialog());
  expect(dialog.queryByText('Context label')).toBeNull();
  await userEvent.setup().click(dialog.getByRole('button', { name: 'Allow' }));
  await screen.findByText('Decision sent.');
  expectDecision(fetch, true);
});

it.each([
  { problem: 'mismatched offer', overrides: { argumentsJSON: nativeCommand.argumentsJSON.replace('sample-plugin/run-editor', 'different-offer') } },
  { problem: 'duplicate input', overrides: { argumentsJSON: nativeCommand.argumentsJSON.replace('"input":', '"input":{},"input":') } },
  { problem: 'false host effect provenance', overrides: { providerDeclared: false } },
])('fails closed on a command with $problem', async ({ overrides }) => {
  const fetch = privateChannel(Response.json({ request: { ...nativeCommand, ...overrides }, challenge }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([requestURL]);
});

it('fails closed without offering a retry when the child rejects the decision', async () => {
  const fetch = privateChannel(Response.json({ request, challenge })).mockResolvedValue(new Response(null, { status: 403 }));
  render(<ConsentPage Confirm={NextActionConfirm} />);
  const dialog = await findDialog();
  fireEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('Could not verify delivery');
  expectDecision(fetch, false);
  expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
});
