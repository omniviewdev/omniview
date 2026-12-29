import { describe, expect, it, vi } from 'vitest';
import type { NoticesStore } from '../../../shell/core/notices';
import { createRemoveFromHome } from './removeFromHome';
import type { OrganizationStore } from '../../../shell/organization/contracts';

const settled = async () =>
  new Promise((resolve) => {
    setTimeout(resolve);
  });

describe('taking a connection off Home', () => {
  it('tells the person, and is undone from the notice', async () => {
    const putAway = vi.fn<OrganizationStore['putAway']>(async () => Promise.resolve());
    const notify = vi.fn<NoticesStore['notify']>();
    createRemoveFromHome({ putAway }, notify)('acme', 'k', 'old');
    await settled();

    expect(putAway).toHaveBeenCalledWith('acme', 'k', true);
    const [notice] = notify.mock.calls[0];
    expect(notice).toMatchObject({
      title: 'Removed from Home',
      detail: 'old comes back when it is listed again.',
    });
    notice.actions?.[0].run?.({ id: 'n', action: 'undo', event: undefined });
    expect(putAway).toHaveBeenLastCalledWith('acme', 'k', false);
  });

  it('says why one that is listed again stays', async () => {
    const notify = vi.fn<NoticesStore['notify']>();
    createRemoveFromHome(
      {
        putAway: async () =>
          Promise.reject(
            new Error(
              JSON.stringify({
                type: 'omniview:resource/conflict',
                title: 'Conflict',
                status: 409,
                code: 'CONFLICT',
                detail: 'x',
              }),
            ),
          ),
      },
      notify,
    )('acme', 'k', 'old');
    await settled();

    expect(notify.mock.calls.map(([one]) => [one.title, one.detail])).toEqual([
      ['Not removed from Home', 'old is listed again, so it stays.'],
    ]);
  });

  it('says that it is still there when the host refuses', async () => {
    const notify = vi.fn<NoticesStore['notify']>();
    createRemoveFromHome({ putAway: async () => Promise.reject(new Error('no')) }, notify)(
      'acme',
      'k',
      'old',
    );
    await settled();

    expect(notify.mock.calls.map(([one]) => [one.severity, one.title])).toEqual([
      ['error', "Couldn't remove from Home"],
    ]);
  });
});
