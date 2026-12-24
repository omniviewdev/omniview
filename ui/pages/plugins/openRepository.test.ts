import { describe, expect, it, vi } from 'vitest';

const world = vi.hoisted(() => ({ open: vi.fn<(address: string) => Promise<void>>() }));
/* eslint-disable @typescript-eslint/naming-convention -- the mock must carry the runtime's export names as they are */
vi.mock('@omniviewdev/runtime/api', () => {
  class ExternalURLRefusedError extends Error {}
  return { ExternalURLRefusedError, openExternalURL: world.open };
});
/* eslint-enable @typescript-eslint/naming-convention */

import { ExternalURLRefusedError } from '@omniviewdev/runtime/api';
import { openRepository } from './openRepository';

const settle = async () => new Promise((resolve) => setTimeout(resolve, 0));

describe('opening a plugin\'s repository', () => {
  it('says so when the host refuses the address (git://), and leaves no unhandled rejection', async () => {
    const notify = vi.fn();
    world.open.mockRejectedValue(new ExternalURLRefusedError('scheme'));
    openRepository('git://example.com/team/project', notify);
    await settle();
    expect(world.open).toHaveBeenCalledWith('git://example.com/team/project');
    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify.mock.calls[0][0]).toMatchObject({ severity: 'warning' });
    expect(JSON.stringify(notify.mock.calls[0][0])).not.toContain('example.com');
  });

  it('reports any other failure through the error notification, and says nothing when it opened', async () => {
    const notify = vi.fn();
    world.open.mockRejectedValue(new Error('the system\'s browser could not be started'));
    openRepository('https://example.com/', notify);
    await settle();
    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify.mock.calls[0][0]).toMatchObject({ severity: 'error' });

    const quiet = vi.fn();
    world.open.mockResolvedValue(undefined);
    openRepository('https://example.com/', quiet);
    await settle();
    expect(quiet).not.toHaveBeenCalled();
  });
});
