// @vitest-environment jsdom
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ActionConfirm } from '../ui-next/consent/ActionConfirm';
import { visibleText } from './ConsentDetails';
import { ConsentPage, type ActionConfirmProps } from './ConsentPage';

// What a question says of the resources that keys link to its target: the `linkedEvidence` member, of one target, of each target of a batch and of a delete's evidence.

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const question = {
  id: 'host-request-id',
  stage: 'exact',
  providerDeclared: true,
  incarnation: 'vol-1',
  title: 'Delete volume?',
  message: 'The volume is deleted.',
  effect: 'destructive',
  kind: 'window',
  sessionID: 'window',
  credentialID: '',
  mcpName: '',
  pluginName: 'Acme',
  connectionName: 'East',
  argumentsJSON: '{"kind":"null"}',
  target: {
    Provider: 'acme',
    Connection: 'east',
    ResourceType: 'widgets',
    Object: 'w-1',
    Action: 'remove',
    Scope: {},
  },
} satisfies ActionConfirmProps['request'];

const item = {
  direction: 'from',
  relationship: 'mounts',
  plugin: 'other',
  type: 'gadgets',
  connection: 'West cluster',
  name: 'data-claim',
};
const evidence = { items: [item] };

function ask(fields: Record<string, unknown>) {
  const fetch = vi
    .fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ request: { ...question, ...fields }, challenge: 'c' }))
    .mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  render(<ConsentPage Confirm={ActionConfirm} />);
}

const prompt = async () => within(await screen.findByRole('alertdialog'));
/** The one line of the front that says what is linked. */
const front = async () =>
  (await prompt()).getAllByText('Linked', { selector: 'dt' })[0].nextElementSibling as HTMLElement;
/** The same in the details, whole. */
const linked = async (value: unknown, fields: Record<string, unknown> = {}) => {
  ask({ linkedEvidence: value, ...fields });
  await userEvent.setup().click((await prompt()).getByRole('button', { name: 'Details' }));
  return within(
    (await prompt()).getByText('Linked resources', { selector: 'dt' })
      .nextElementSibling as HTMLElement,
  );
};

const rowsOf = (list: HTMLElement) => within(list).getAllByRole('listitem');
/** The labelled values of a row, by their labels. */
const values = (row: HTMLElement) =>
  Object.fromEntries(
    within(row)
      .getAllByRole('term')
      .map((term) => [term.textContent, term.nextElementSibling?.textContent]),
  );

describe('a question that names linked resources', () => {
  it('counts and names them on one line, and shows each with its words and its labelled values in the details', async () => {
    const section = await linked(evidence);

    expect(await front()).toHaveTextContent(/^1$/);
    expect(section.getByText('1 linked')).toBeVisible();
    const row = section.getByRole('listitem');
    expect(row).toHaveTextContent('data-claim points to this');
    expect(values(row)).toEqual({
      Type: 'gadgets',
      Plugin: 'other',
      Connection: 'West cluster',
      Relationship: 'mounts',
    });
    expect(row.querySelector('bdi')).toHaveTextContent('data-claim');
    expect(row).not.toHaveTextContent(/used by/i);
  });

  it.each([
    { direction: 'from', relationship: 'mounts', words: 'data-claim points to this' },
    { direction: 'to', relationship: 'mounts', words: 'This points to data-claim' },
    { direction: 'same', relationship: 'same_resource', words: 'Also known as data-claim' },
    { direction: 'same', relationship: 'peers', words: 'Linked to data-claim' },
  ])(
    'words a "$relationship" link that is "$direction" from the target',
    async ({ direction, relationship, words }) => {
      expect(
        (await linked({ items: [{ ...item, direction, relationship }] })).getByRole('listitem'),
      ).toHaveTextContent(words);
    },
  );

  it('says of a hidden one that it is linked, and no direction', async () => {
    const row = (
      await linked({
        items: [{ relationship: 'uses', plugin: 'other', type: 'gadgets', hidden: true }],
      })
    ).getByRole('listitem');

    expect(row).toHaveTextContent('Linked to a resource you cannot read');
    expect(row).not.toHaveTextContent(/also known|points to/i);
    expect(values(row)).toEqual({ Type: 'gadgets', Plugin: 'other', Relationship: 'uses' });
  });

  it('keeps a name that imitates a label apart from the values', async () => {
    const section = await linked({ items: [{ ...item, name: 'x · type secrets · plugin core' }] });

    expect(values(section.getByRole('listitem'))).toEqual({
      Type: 'gadgets',
      Plugin: 'other',
      Connection: 'West cluster',
      Relationship: 'mounts',
    });
  });

  it('counts at least what was listed when not every one was read, and marks it', async () => {
    const section = await linked({ items: [item], omitted: 199, partial: true });

    expect(await front()).toHaveTextContent(/^At least 200$/);
    expect(section.getByText('At least 200 linked')).toBeVisible();
    expect(section.getByText('+199 more not shown')).toBeVisible();
  });

  it('says of the host’s deletion that nothing was read rather than that nothing is linked, and marks what was not checked', async () => {
    expect(
      (await linked({ partial: true }, { providerDeclared: false })).getByText(
        'Unknown: not everything was read',
      ),
    ).toBeVisible();
    expect(await front()).toHaveTextContent(/^Not known$/);
    cleanup();

    const section = await linked({ reason: 'notChecked' }, { providerDeclared: false });
    expect(await front()).toHaveTextContent(/^Not known$/);
    expect(section.getByText('Unknown: not checked')).toBeVisible();
    expect(section.queryByRole('list')).toBeNull();
  });

  it('draws a name with hidden characters as data, and a long one whole in the details', async () => {
    const section = await linked({
      items: [
        { ...item, name: 'claim\u202Egnp\u0007', connection: 'east\u200B' },
        { ...item, name: 'n'.repeat(150) },
      ],
    });
    const [first, second] = rowsOf(section.getByRole('list'));

    expect(first).toHaveTextContent('claim⟦U+202E⟧gnp⟦U+0007⟧');
    expect(first).toHaveTextContent('east⟦U+200B⟧');
    expect(second).toHaveTextContent('n'.repeat(150));
  });

  it('reaches what is linked by keyboard, with the details closed', async () => {
    ask({ linkedEvidence: evidence });

    expect((await prompt()).getByRole('region', { name: 'Question details' })).toHaveAttribute(
      'tabindex',
      '0',
    );
  });

  it('draws a question without the member as before', async () => {
    ask({});
    const shown = await prompt();

    expect(shown.queryByText(/linked/i)).toBeNull();
  });
});

it("shows runs of no-break spaces, which would set text apart as if it were the host's", () => {
  expect(visibleText('a\u00a0\u00a0\u202fb')).toBe('a⟦U+00A0⟧⟦U+00A0⟧⟦U+202F⟧b');
  expect(visibleText('10\u00a0MB')).toBe('10\u00a0MB');
});

const address = (id: string) => ({
  provider: 'acme',
  authority: 'authority',
  type: 'widgets',
  scope: [],
  id,
});
const target = (id: string) => ({ reference: { address: address(id), incarnation: id } });
const batchOf = (
  stage: 'action-batch' | 'resource-delete',
  targets: readonly unknown[],
  effect = 'destructive',
) => ({
  stage,
  effect,
  providerDeclared: stage === 'action-batch',
  pluginID: 'acme',
  incarnation: '',
  argumentsJSON: JSON.stringify({
    route: { connection: 'east' },
    input: { kind: 'null' },
    targets,
  }),
  target: {
    ...question.target,
    Object: '',
    Action: stage === 'resource-delete' ? 'omniview/resource.delete.v1' : 'remove',
    Scope: null,
  },
});

// The three places a question carries the member.
const PLACES = {
  'the question': (value: unknown) => ({ linkedEvidence: value }),
  'a batch target': (value: unknown) =>
    batchOf('action-batch', [{ ...target('a'), linkedEvidence: value }, target('b')]),
  "a delete's evidence": (value: unknown) =>
    batchOf('resource-delete', [
      { ...target('a'), evidence: { linkedEvidence: value } },
      target('b'),
    ]),
};

const BAD = [
  { name: 'a ninth item', value: { items: Array.from({ length: 9 }, () => item) } },
  {
    name: 'a relationship over its bound',
    value: { items: [{ ...item, relationship: 'r'.repeat(65) }] },
  },
  { name: 'a plugin over its bound', value: { items: [{ ...item, plugin: 'p'.repeat(129) }] } },
  { name: 'a type over its bound', value: { items: [{ ...item, type: 't'.repeat(129) }] } },
  {
    name: 'a connection over its bound',
    value: { items: [{ ...item, connection: 'c'.repeat(129) }] },
  },
  { name: 'a name over its bound', value: { items: [{ ...item, name: 'n'.repeat(257) }] } },
  {
    name: 'an item with no name that is not hidden',
    value: { items: [{ ...item, name: undefined }] },
  },
  { name: 'a reason beside items', value: { items: [item], reason: 'notChecked' } },
  { name: 'another reason', value: { reason: 'denied' } },
  {
    name: 'a hidden item with a name',
    value: { items: [{ ...item, direction: undefined, connection: undefined, hidden: true }] },
  },
  {
    name: 'a hidden item with a connection',
    value: { items: [{ ...item, direction: undefined, name: undefined, hidden: true }] },
  },
  {
    name: 'a hidden item with a direction',
    value: { items: [{ ...item, name: undefined, connection: undefined, hidden: true }] },
  },
  { name: 'no direction where not hidden', value: { items: [{ ...item, direction: undefined }] } },
  { name: 'no link and nothing unread', value: {} },
  { name: 'an omitted count of none', value: { items: [item], omitted: 0 } },
  { name: 'another direction', value: { items: [{ ...item, direction: 'up' }] } },
  { name: 'a member it does not know', value: { items: [{ ...item, key: 'secret' }] } },
  { name: 'no list', value: { items: 'all' } },
];

describe.each(Object.entries(PLACES))('the member of %s', (_, at) => {
  it('is drawn when it is right', async () => {
    ask(at(evidence));

    expect(await screen.findByRole('alertdialog')).toBeVisible();
  });

  it.each(BAD)('is refused with $name', async ({ value }) => {
    ask(at(value));

    expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
  });
});

it.each([
  { name: 'a write', fields: { effect: 'write', linkedEvidence: evidence } },
  { name: 'an agent', fields: { kind: 'agent', linkedEvidence: evidence } },
  { name: 'a question that is not exact', fields: { stage: 'group', linkedEvidence: evidence } },
  {
    name: 'the target of a batch that writes',
    fields: batchOf('action-batch', [{ ...target('a'), linkedEvidence: evidence }], 'write'),
  },
])('refuses the member on $name', async ({ fields }) => {
  ask(fields);

  expect(await screen.findByRole('alert')).toHaveTextContent('No action request is available.');
});

describe('a batch that names linked resources', () => {
  const named = (name: string) => ({ items: [{ ...item, name }] });
  const notChecked = { reason: 'notChecked' };

  it.each([
    {
      stage: 'action-batch' as const,
      first: { ...target('a'), linkedEvidence: named('first-claim') },
      second: { ...target('b'), linkedEvidence: notChecked },
    },
    {
      stage: 'resource-delete' as const,
      first: { ...target('a'), evidence: { linkedEvidence: named('first-claim') } },
      second: { ...target('b'), evidence: { warnings: ['last one'], linkedEvidence: notChecked } },
    },
  ])('says of each target of a $stage what links to it', async ({ stage, first, second }) => {
    ask(batchOf(stage, [first, second]));
    const shown = await prompt();
    await userEvent.setup().click(shown.getByRole('button', { name: 'Details' }));
    const targets = within(shown.getByRole('list', { name: 'Affected targets' }))
      .getAllByRole('listitem')
      .filter((row) => row.parentElement?.getAttribute('aria-label') === 'Affected targets');

    expect(targets[0]).toHaveTextContent('Linked resources');
    expect(targets[0]).toHaveTextContent('first-claim');
    expect(targets[1]).toHaveTextContent('Unknown: not checked');
    expect(targets[1]).not.toHaveTextContent('first-claim');
  });

  it.each([
    {
      name: 'links and one not checked',
      members: [named('a'), named('b'), notChecked],
      line: 'At least 2 of 3 targets · 1 incomplete',
    },
    { name: 'links and none unread', members: [named('a'), undefined], line: '1 of 2 targets' },
    {
      name: 'none found and one not checked',
      members: [undefined, notChecked],
      line: 'Not known on 1 of 2 targets',
    },
    { name: 'nothing checked', members: [notChecked, notChecked], line: 'Not known' },
    {
      name: 'a part read',
      members: [{ partial: true }, undefined],
      line: 'Not known on 1 of 2 targets',
    },
  ])('says on the front of $name', async ({ members, line }) => {
    ask(
      batchOf(
        'resource-delete',
        members.map((linkedEvidence, at) => ({
          ...target(String(at)),
          evidence: { linkedEvidence },
        })),
      ),
    );

    expect((await front()).textContent).toBe(line);
  });

  it('says nothing on the front where no target carries the member', async () => {
    ask(batchOf('action-batch', [target('a'), target('b')]));

    expect((await prompt()).queryByText('Linked')).toBeNull();
  });

  it('shows the links of its one target ahead of the details', async () => {
    ask(batchOf('action-batch', [{ ...target('a'), linkedEvidence: named('only-claim') }]));

    expect(await front()).toHaveTextContent(/^1$/);
  });
});
