import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { ConnectionsClient, ListedPlugin } from '../connectionsService';
import { RECORDED_SETTING, type RecordedClient } from '../model/recordedConnections';
import { category, setting } from '../model/testing';
import type { HostCommit, HostSnapshot } from '../model/types';
import { GraphHistoryConnections } from './GraphHistoryConnections';

// One switch for each connection of each plugin, drawn from what the host lists and from the stored list: pressing one writes the whole list, and a recorded connection that no plugin lists is still there to turn off.
// Invented names (Acme, east, west).

const PLUGINS: readonly ListedPlugin[] = [{ plugin: 'acme', connections: [{ id: 'east', name: 'East cluster' }, { id: 'west', name: 'West cluster' }] }];

function hostWith(initial: string) {
  let stored = initial;
  const commits: string[] = [];
  const snapshot = (): HostSnapshot => ({
    categories: { graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [setting('connections', 'text', 'Recorded connections', '', stored)]) },
  });
  const client: RecordedClient = {
    snapshot: async () => snapshot(),
    commit: async (_scope, values): Promise<HostCommit> => {
      const text = values[RECORDED_SETTING];
      if (typeof text === 'string') {
        commits.push(text);
        stored = text;
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: () => () => undefined,
  };
  return { client, commits };
}

const listing = (plugins: readonly ListedPlugin[]): ConnectionsClient => ({ list: async () => plugins, onChanged: () => () => undefined });

afterEach(cleanup);

describe('GraphHistoryConnections', () => {
  it('draws a switch for each connection, on only for the ones in the list', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"west"}]');
    render(<GraphHistoryConnections level="h3" settings={host.client} connections={listing(PLUGINS)} />);

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    const west = await screen.findByRole('switch', { name: 'Record history of West cluster' });

    await waitFor(() => {
      expect(west).toHaveAttribute('aria-checked', 'true');
    });
    expect(east).toHaveAttribute('aria-checked', 'false');
  });

  it('writes the connection in when its switch is pressed on, and out when it is pressed off', async () => {
    const host = hostWith('[]');
    render(<GraphHistoryConnections level="h3" settings={host.client} connections={listing(PLUGINS)} />);

    const east = await screen.findByRole('switch', { name: 'Record history of East cluster' });
    await waitFor(() => {
      expect(east).not.toHaveAttribute('aria-disabled');
    });
    fireEvent.click(east);
    await waitFor(() => {
      expect(host.commits).toEqual(['[{"plugin":"acme","connection":"east"}]']);
    });
    await waitFor(() => {
      expect(screen.getByRole('switch', { name: 'Record history of East cluster' })).toHaveAttribute('aria-checked', 'true');
    });

    fireEvent.click(screen.getByRole('switch', { name: 'Record history of East cluster' }));
    await waitFor(() => {
      expect(host.commits).toEqual(['[{"plugin":"acme","connection":"east"}]', '[]']);
    });
  });

  it('keeps a recorded connection that no plugin lists, so that it can be turned off', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"gone"}]');
    render(<GraphHistoryConnections level="h3" settings={host.client} connections={listing(PLUGINS)} />);

    const gone = await screen.findByRole('switch', { name: 'Record history of gone of acme' });
    await waitFor(() => {
      expect(gone).not.toHaveAttribute('aria-disabled');
    });
    expect(gone).toHaveAttribute('aria-checked', 'true');
    fireEvent.click(gone);

    await waitFor(() => {
      expect(host.commits).toEqual(['[]']);
    });
  });

  it('says so, and offers a retry, when the list of connections cannot be read', async () => {
    const host = hostWith('[]');
    const failing: ConnectionsClient = { list: async () => Promise.reject(new Error('down')), onChanged: () => () => undefined };
    render(<GraphHistoryConnections level="h3" settings={host.client} connections={failing} />);

    expect(await screen.findByText('The list of connections is unavailable.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
  });

  it('says there are no connections when no plugin lists one and none is recorded', async () => {
    const host = hostWith('[]');
    render(<GraphHistoryConnections level="h3" settings={host.client} connections={listing([])} />);

    expect(await screen.findByText('No plugin lists a connection yet.')).toBeInTheDocument();
  });

  it('says that a connection is recorded and read only as far as its own access reaches, and that inside that it shows what any connection recorded, and from before its access began', async () => {
    const host = hostWith('[]');
    render(<GraphHistoryConnections level="h3" settings={host.client} connections={listing(PLUGINS)} />);

    expect(await screen.findByText(/recorded, and read, only as far as its own access reaches/)).toBeInTheDocument();
    expect(screen.getByText(/including what other connections to the same system recorded and what was recorded before its own access began/)).toBeInTheDocument();
  });
});
