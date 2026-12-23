// @vitest-environment jsdom
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { ConsentPage, type ActionConfirmProps } from './ConsentPage';

// What a question says of the resources that keys link to its target: the `linkedEvidence` member, of one target, of each target of a batch and of a delete's evidence.

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const question = {
  id: 'host-request-id', stage: 'exact', providerDeclared: true, incarnation: 'vol-1', title: 'Delete volume?', message: 'The volume is deleted.', effect: 'destructive', kind: 'window',
  sessionID: 'window', credentialID: '', mcpName: '', pluginName: 'Acme', connectionName: 'East', argumentsJSON: '{"kind":"null"}',
  target: { Provider: 'acme', Connection: 'east', ResourceType: 'widgets', Object: 'w-1', Action: 'remove', Scope: {} },
} satisfies ActionConfirmProps['request'];

const item = { direction: 'from', relationship: 'mounts', plugin: 'other', type: 'gadgets', connection: 'West cluster', name: 'data-claim' };
const evidence = { items: [item] };

function ask(fields: Record<string, unknown>) {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValueOnce(Response.json({ request: { ...question, ...fields }, challenge: 'c' })).mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  render(<ConsentPage Confirm={ActionConfirm} />);
}

const prompt = async () => within(await screen.findByRole('alertdialog'));
const linked = async (value: unknown) => {
  ask({ linkedEvidence: value });
  return within((await prompt()).getByRole('region', { name: 'Linked resources' }));
};

describe('a question that names linked resources', () => {
  it('shows each with its words, ahead of the details', async () => {
    const section = await linked(evidence);

    expect(section.getByRole('heading', { level: 2, name: 'Linked resources' })).toBeVisible();
    expect(section.getByText('Keys link 1 resource to this.')).toBeVisible();
    const row = section.getByRole('listitem');
    expect(row).toHaveTextContent('Links from data-claim');
    expect(row).toHaveTextContent('gadgets');
    expect(row).toHaveTextContent('other');
    expect(row).toHaveTextContent('West cluster');
    expect(row).toHaveTextContent('mounts');
  });

  it('says of a hidden one only its plugin and type, how many are left out, and that not every one was read', async () => {
    const section = await linked({ items: [{ direction: 'same', relationship: 'is', plugin: 'other', type: 'gadgets', hidden: true }], omitted: 2, partial: true });

    expect(section.getAllByRole('listitem')[0]).toHaveTextContent('Same resource: a resource you cannot read · type gadgets · plugin other · by is');
    expect(section.getByText('Keys link 3 resources to this. Not every linked resource was read.')).toBeVisible();
    expect(section.getByText('+2 more not shown')).toBeVisible();
  });

  it('says that nothing was read rather than that nothing is linked', async () => {
    expect((await linked({ partial: true })).getByText('Not every linked resource was read, so nothing can be said about what links to this.')).toBeVisible();
    cleanup();

    expect((await linked({ reason: 'notChecked' })).getByText('The graph could not check what links to this, so nothing can be said about it.')).toBeVisible();
  });

  it('draws a name with hidden characters as data', async () => {
    const section = await linked({ items: [{ ...item, name: 'claim\u202Egnp\u0007', connection: 'east\u200B' }] });

    expect(section.getByRole('listitem')).toHaveTextContent('claim⟦U+202E⟧gnp⟦U+0007⟧');
    expect(section.getByRole('listitem')).toHaveTextContent('east⟦U+200B⟧');
  });

  it.each([
    { name: 'a ninth item', value: { items: Array.from({ length: 9 }, () => item) } },
    { name: 'a relationship over its bound', value: { items: [{ ...item, relationship: 'r'.repeat(65) }] } },
    { name: 'a plugin over its bound', value: { items: [{ ...item, plugin: 'p'.repeat(129) }] } },
    { name: 'a type over its bound', value: { items: [{ ...item, type: 't'.repeat(129) }] } },
    { name: 'a connection over its bound', value: { items: [{ ...item, connection: 'c'.repeat(129) }] } },
    { name: 'a name over its bound', value: { items: [{ ...item, name: 'n'.repeat(257) }] } },
    { name: 'a reason beside items', value: { items: [item], reason: 'notChecked' } },
    { name: 'another reason', value: { reason: 'denied' } },
    { name: 'a hidden item with a name', value: { items: [{ ...item, connection: undefined, hidden: true }] } },
    { name: 'a hidden item with a connection', value: { items: [{ ...item, name: undefined, hidden: true }] } },
    { name: 'no link and nothing unread', value: {} },
    { name: 'an omitted count of none', value: { items: [item], omitted: 0 } },
    { name: 'another direction', value: { items: [{ ...item, direction: 'up' }] } },
    { name: 'a member it does not know', value: { items: [{ ...item, key: 'secret' }] } },
    { name: 'no list', value: { items: 'all' } },
  ])('refuses $name', async ({ value }) => {
    ask({ linkedEvidence: value });

    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  });

  it.each([
    { name: 'a write', fields: { effect: 'write' } },
    { name: 'an agent', fields: { kind: 'agent' } },
    { name: 'a question that is not exact', fields: { stage: 'group' } },
  ])('refuses the member on $name', async ({ fields }) => {
    ask({ ...fields, linkedEvidence: evidence });

    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  });

  it('draws a question without the member as before', async () => {
    ask({});
    const shown = await prompt();

    expect(shown.queryByRole('region', { name: 'Linked resources' })).toBeNull();
    expect(shown.queryByText(/linked/i)).toBeNull();
  });
});

const address = (id: string) => ({ provider: 'acme', authority: 'authority', type: 'widgets', scope: [], id });
const target = (id: string) => ({ reference: { address: address(id), incarnation: id } });
const batchOf = (stage: 'action-batch' | 'resource-delete', targets: readonly unknown[], effect = 'destructive') => ({
  stage, effect, providerDeclared: stage === 'action-batch', pluginID: 'acme', incarnation: '',
  argumentsJSON: JSON.stringify({ route: { connection: 'east' }, input: { kind: 'null' }, targets }),
  target: { ...question.target, Object: '', Action: stage === 'resource-delete' ? 'omniview/resource.delete.v1' : 'remove', Scope: null },
});

describe('a batch that names linked resources', () => {
  const named = (name: string) => ({ items: [{ ...item, name }] });

  it.each([
    { stage: 'action-batch' as const, first: { ...target('a'), linkedEvidence: named('first-claim') }, second: { ...target('b'), linkedEvidence: { reason: 'notChecked' } } },
    {
      stage: 'resource-delete' as const,
      first: { ...target('a'), expectedRevision: '1', evidence: { linkedEvidence: named('first-claim') } },
      second: { ...target('b'), expectedRevision: '1', evidence: { warnings: ['last one'], linkedEvidence: { reason: 'notChecked' } } },
    },
  ])('says of each target of a $stage what links to it', async ({ stage, first, second }) => {
    ask(batchOf(stage, [first, second]));
    const shown = await prompt();
    await userEvent.setup().click(shown.getByRole('button', { name: 'Details' }));
    const targets = within(shown.getByRole('list', { name: 'Affected targets' })).getAllByRole('listitem').filter((row) => row.parentElement?.getAttribute('aria-label') === 'Affected targets');

    expect(targets[0]).toHaveTextContent('Linked resources');
    expect(targets[0]).toHaveTextContent('first-claim');
    expect(targets[1]).toHaveTextContent('The graph could not check what links to this');
    expect(targets[1]).not.toHaveTextContent('first-claim');
  });

  it('shows the links of its one target ahead of the details', async () => {
    ask(batchOf('action-batch', [{ ...target('a'), linkedEvidence: named('only-claim') }]));

    expect(within((await prompt()).getByRole('region', { name: 'Linked resources' })).getByRole('listitem')).toHaveTextContent('only-claim');
  });

  it('refuses the member on the target of a batch that writes', async () => {
    ask(batchOf('action-batch', [{ ...target('a'), linkedEvidence: evidence }], 'write'));

    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  });
});
