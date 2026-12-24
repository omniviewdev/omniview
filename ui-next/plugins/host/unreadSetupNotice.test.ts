import { describe, expect, it, vi } from 'vitest';
import type { NoticeInput } from '../../shell/core/notices/types';
import { DATA_SOURCES_ROUTE } from '../../shell/data-sources-page/DataSourcesPage';
import { tellUnreadSetups } from './unreadSetupNotice';

describe('the notice of a setup of an earlier Omniview that is not read', () => {
  it('says which built-in it is, once for each, with the way to Data sources that works after a restart', async () => {
    const notify = vi.fn((_spec: NoticeInput) => ({ id: '1' }));
    await tellUnreadSetups(async () => ['First Source'], { notify });

    expect(notify.mock.calls.map(([spec]) => spec)).toEqual([{
      title: 'First Source needs to be set up again',
      detail: 'Connections saved by an earlier version are not read. Add them again.',
      severity: 'warning',
      initiator: 'system',
      key: 'unread-setup/First Source',
      actions: [{ label: 'Data sources', primary: true, route: DATA_SOURCES_ROUTE }],
    }]);
  });

  it('says nothing where the host has nothing to tell, or cannot say', async () => {
    const notify = vi.fn();
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    await tellUnreadSetups(async () => [], { notify });
    await tellUnreadSetups(async () => Promise.reject(new Error('no host')), { notify });
    expect(notify).not.toHaveBeenCalled();
    expect(warned.mock.calls).toEqual([['[setup] the earlier setups were not read', new Error('no host')]]);
    warned.mockRestore();
  });
});
