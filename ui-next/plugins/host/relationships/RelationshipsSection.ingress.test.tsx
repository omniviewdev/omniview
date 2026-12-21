import { LinkProvider, type LinkHandler, type ResourceLinkHandler } from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphEdge, GraphIndexing, GraphNeighbourhood, GraphNode, GraphVia } from '@omniviewdev/runtime/models';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import { createBindingDouble, createPortDouble, link } from './testing';

// The Ingress proof of the Relationships section, as a person meets it: the Ingress `web` of the estate fixture `estate-eks-small` (`backend/pkg/graphhistory/graphhistorytest`) lists the load balancer, the security groups and the certificates of the AWS plugin, each with
// the key that joined it, whichever way the host joined them. The answers are the shape `backend/pkg/graphquery/links_ingress_test.go` proves the hub makes of that fixture: the same resources, kinds of key and rules. The window opens an end under the AWS plugin and
// its connection, never the Kubernetes plugin's.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

afterEach(() => {
  cleanup();
});

const REQUEST = {
  plugin: 'kubernetes',
  connection: 'c-cluster',
  reference: { address: { provider: 'kubernetes', authority: 'saved', type: 'ingresses', scope: [{ dimension: 'namespace', value: 'shop' }], id: 'web' } },
};

const ingress: GraphNode = {
  ...node('ingresses', 'web', 0, 'live', [['namespace', 'shop']]),
  resource: {
    pluginID: 'kubernetes',
    route: { connection: 'c-cluster' },
    reference: { address: { provider: 'kubernetes', authority: 'saved', type: 'ingresses', scope: [{ dimension: 'namespace', value: 'shop' }], id: 'web' } },
    addressKey: 'kubernetes/shop/ingresses/web',
  },
};

/** A resource of the AWS plugin's connection to the account, as the hub names it. */
const aws = (type: string, id: string): GraphNode => ({
  ...node(type, id, 1),
  resource: {
    pluginID: 'aws',
    route: { connection: 'c-account' },
    reference: { address: { provider: 'aws', authority: 'saved', type, scope: [], id } },
    addressKey: `aws/${type}/${id}`,
  },
});

const BALANCER = 'arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/k8s-shared-0a1b2c3d4e/50dc6c495c0c9188';
const FIRST_CERTIFICATE = 'arn:aws:acm:eu-west-1:111122223333:certificate/11111111-2222-3333-4444-555555555555';
const SECOND_CERTIFICATE = 'arn:aws:acm:eu-west-1:111122223333:certificate/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee';

const ends: ReadonlyArray<readonly [type: string, id: string, kind: string]> = [
  ['loadbalancers', BALANCER, 'aws.elb.dns'],
  ['securitygroups', 'sg-0a1b2c3d4e5f60001', 'aws.vpc.id'],
  ['securitygroups', 'sg-0a1b2c3d4e5f60002', 'aws.vpc.id'],
  ['certificates', FIRST_CERTIFICATE, 'aws.arn'],
  ['certificates', SECOND_CERTIFICATE, 'aws.arn'],
];

/** The Ingress and its five links, as the hub answers: `recorded` is the AWS plugin recorded, which the history joins (each link has a start), and not recorded, which the hub joins from the live index (none has). */
function answerOf(recorded: boolean, indexing: readonly GraphIndexing[] = []): GraphNeighbourhood {
  const edges = ends.map(([, , kind], at): GraphEdge => {
    const via: GraphVia = { kind, value: '', rule: `uses-${kind}`, strength: 'strong' };
    return link(0, at + 1, 'uses', { origin: 'keys', via, from: recorded ? '1700000000000000' : '' });
  });
  return neighbourhood([ingress, ...ends.map(([type, id]) => aws(type, id))], edges, { indexing: [...indexing] });
}

async function open(answer: GraphNeighbourhood) {
  const binding = createBindingDouble(answer);
  hub.use = binding.use as (use: unknown) => unknown;
  const double = createPortDouble();
  const onOpen = vi.fn<ResourceLinkHandler['onOpen']>();
  const handler: LinkHandler = { hrefOf: () => '#', onOpen: () => undefined, resources: { hrefOf: ({ plugin, connection, reference: { address } }) => `#/${plugin}/${connection}/${address.id}`, onOpen } };
  await act(async () => {
    render(
      <LinkProvider handler={handler}>
        <RelationshipsSection port={double.port} request={REQUEST} refreshes={createRefreshes()} />
      </LinkProvider>,
    );
  });

  return { ...double, onOpen, binding, user: userEvent.setup() };
}

describe('the Ingress of the estate', () => {
  it.each([
    ['the AWS plugin is recorded: the history joins', true],
    ['the AWS plugin is not recorded: the hub joins from the live index', false],
  ])('lists the load balancer, the groups and the certificates, each with the key that joined it, when %s', async (_name, recorded) => {
    await open(answerOf(recorded));

    const rows = within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem');
    expect(rows).toHaveLength(5);
    expect(rows.map((row) => within(row).getByRole('button', { name: 'Why linked' }).textContent).sort()).toEqual(['aws.arn', 'aws.arn', 'aws.elb.dns', 'aws.vpc.id', 'aws.vpc.id']);
    expect(screen.queryByRole('img', { name: 'Probable' })).toBeNull();
    expect(screen.getByRole('heading', { level: 2, name: 'Relationships' })).toBeInTheDocument();
  });

  it('opens a group under the AWS plugin and its connection, and not under the Ingress\'s', async () => {
    const { user, onOpen } = await open(answerOf(true));

    await user.click(screen.getByRole('link', { name: /sg-0a1b2c3d4e5f60001/u }));

    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onOpen.mock.calls[0]?.[0]).toMatchObject({ plugin: 'aws', connection: 'c-account', reference: { address: { provider: 'aws', type: 'securitygroups', id: 'sg-0a1b2c3d4e5f60001' } } });
  });

  it('says the links are incomplete before the AWS connection has listed, and as of when it listed once it has, with nothing named of the connection', async () => {
    const before = await open(answerOf(false, [{ plugin: 'aws', connection: 'c-account', type: 'securitygroups', state: 'cold' }]));
    expect(screen.getByRole('img', { name: 'Links incomplete' })).toBeInTheDocument();
    expect(screen.queryByText('c-account')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Refresh links' })).toBeNull();
    expect(before.relisted).toEqual([]);
    cleanup();

    const after = await open(answerOf(false, [{ plugin: 'aws', connection: 'c-account', type: 'securitygroups', state: 'indexed', polled: true, listedAt: '1700000000000000' }]));
    expect(screen.getByRole('img', { name: 'Links as of' })).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Links incomplete' })).toBeNull();
    await after.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(after.relisted).toEqual([{ plugin: 'aws', connection: 'c-account' }]);
  });
});
