import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { LinkProvider, type LinkHandler, type ResourceLinkHandler } from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import type { RelationshipsRequest } from './read';
import { createBindingDouble, createPortDouble } from './testing';

// The Ingress proof of the Relationships section, as a person meets it, over the answers that the hub makes of the fixture of the proof (`backend/pkg/graphquery/links_ingress_test.go`). That test writes each answer to a file and fails when the file is stale; this one
// reads the same files, so what the section draws and what the hub says of the fixture are one source: nothing of the fixture is written out here. The page is the Ingress of the first plugin; what it links to is the other plugin's, joined by keys. The window opens an end
// under that plugin and its connection, never the page's.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

afterEach(() => {
  cleanup();
});

const golden = (name: string): GraphNeighbourhood =>
  JSON.parse(
    readFileSync(resolve(__dirname, '../../../../backend/pkg/graphquery/testdata', name), 'utf8'),
  ) as GraphNeighbourhood;

/** The links that keys made at the page's resource: the first node of the answer. */
const linksOf = (answer: GraphNeighbourhood): GraphNeighbourhood['edges'] =>
  answer.edges.filter((edge) => edge.origin === 'keys' && (edge.source === 0 || edge.target === 0));

/** What the page is about: the first node of the answer, as the window names it. */
function requestOf(answer: GraphNeighbourhood): RelationshipsRequest {
  const { resource } = answer.nodes[0];
  return {
    plugin: resource.pluginID,
    connection: resource.route.connection,
    reference: resource.reference,
  };
}

async function open(answer: GraphNeighbourhood) {
  const binding = createBindingDouble(answer);
  hub.use = binding.use as (use: unknown) => unknown;
  const double = createPortDouble();
  const onOpen = vi.fn<ResourceLinkHandler['onOpen']>();
  const handler: LinkHandler = {
    hrefOf: () => '#',
    onOpen: () => undefined,
    resources: {
      hrefOf: ({ plugin, connection, reference: { address } }) =>
        `#/${plugin}/${connection}/${address.id}`,
      onOpen,
    },
  };
  await act(async () => {
    render(
      <LinkProvider handler={handler}>
        <RelationshipsSection
          port={double.port}
          request={requestOf(answer)}
          refreshes={createRefreshes()}
        />
      </LinkProvider>,
    );
  });

  return { ...double, onOpen, user: userEvent.setup() };
}

describe('the Ingress of the estate', () => {
  it.each([
    ['the other plugin is recorded: the history joins', 'ingressNeighbourhoodRecorded.json'],
    [
      'the other plugin is not recorded: the hub joins from the live index',
      'ingressNeighbourhoodLive.json',
    ],
  ])(
    'lists every resource the hub linked, each with the key that joined it, when %s',
    async (_name, file) => {
      const answer = golden(file);
      await open(answer);

      const kinds = linksOf(answer)
        .map((edge) => edge.via?.kind ?? '')
        .sort();
      const rows = within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem');
      expect(kinds.length).toBeGreaterThan(3);
      expect(kinds.every((kind) => kind !== '')).toBe(true);
      expect(rows).toHaveLength(kinds.length);
      expect(
        rows
          .map((row) => within(row).getByRole('button', { name: /^Why linked: / }).textContent)
          .sort(),
      ).toEqual(kinds);
      expect(screen.queryByRole('img', { name: 'Probable' })).toBeNull();
      expect(screen.queryByRole('img', { name: 'Links incomplete' })).toBeNull();
    },
  );

  it("opens an end under the plugin and the connection that the hub names for it, and not under the Ingress's", async () => {
    const answer = golden('ingressNeighbourhoodRecorded.json');
    const { user, onOpen } = await open(answer);
    const far = answer.nodes[1].resource;
    expect(far.pluginID).not.toBe(answer.nodes[0].resource.pluginID);

    await user.click(
      screen.getAllByRole('link', {
        name: new RegExp(far.reference.address.id.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'u'),
      })[0],
    );

    expect(onOpen).toHaveBeenCalledTimes(1);
    expect(onOpen.mock.calls[0]?.[0]).toMatchObject({
      plugin: far.pluginID,
      connection: far.route.connection,
      reference: { address: { type: far.reference.address.type, id: far.reference.address.id } },
    });
  });

  it('says that the links are incomplete before the other connection has listed, and offers no refresh for a list that is not under way', async () => {
    const { relisted } = await open(golden('ingressNeighbourhoodCold.json'));

    expect(screen.getByRole('img', { name: 'Links incomplete' })).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Uses' })).toBeNull();
    expect(screen.queryByRole('img', { name: 'Links as of' })).toBeNull();
    expect(relisted).toEqual([]);
  });

  it('says that the links are as of when the other connection listed, and asks it to list again for the person, once for each press', async () => {
    const answer = golden('ingressNeighbourhoodAsOf.json');
    const { user, relisted } = await open(answer);
    const connections = [
      ...new Set(
        (answer.coverage.indexing ?? [])
          .filter((entry) => entry.polled === true)
          .map((entry) => JSON.stringify([entry.plugin, entry.connection])),
      ),
    ];

    expect(screen.getByRole('img', { name: 'Links as of' })).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Links incomplete' })).toBeNull();
    expect(
      within(screen.getByRole('list', { name: 'Uses' })).getAllByRole('listitem'),
    ).toHaveLength(linksOf(answer).length);
    await user.click(screen.getByRole('button', { name: 'Refresh links' }));

    expect(connections).toHaveLength(1);
    expect(relisted.map(({ plugin, connection }) => JSON.stringify([plugin, connection]))).toEqual(
      connections,
    );
  });
});
