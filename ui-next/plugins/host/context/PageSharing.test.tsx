import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createNoticesStore } from '../../../shell/core/notices/store';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../../shell/settings/model/target';
import { ExtensionAuthority } from '../extensionAuthority';
import { ChromeItemsProvider } from '../placements/hostItems';
import { arrive, GatedBars, pass, stubFrames } from '../placements/testing';
import PageSharing from './PageSharing';

// The status item over the window's own bars: it is there only while something is shared.

// The bar draws its items once the window has painted: the frames are the test's.
beforeEach(({ signal }) => {
  stubFrames(signal);
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const ITEM = /Shared with agents/;
const record = { v: 1, visit: 1, page: { plugin: 'acme', contribution: 'widgets', kind: 'list', title: 'Widgets of the north', crumbs: [] }, unsaved: false } as const;
const source = { get: () => record, subscribe: () => () => undefined };

function mount(level: string) {
  let heard: ((data: unknown) => void) | undefined;
  const publish = vi.fn(async (_document: string, _record: string) => undefined);
  const setContextSharing = vi.fn(async () => undefined);
  const openSettings = vi.fn();
  const client = {
    host: {
      wants: async () => level,
      publish,
      onWants: (listener: (data: unknown) => void) => {
        heard = listener;
        return () => {
          heard = undefined;
        };
      },
    },
    server: { read: async () => ({ contextUnanswered: false }), setContextSharing, onChanged: () => () => undefined },
  };
  const notices = createNoticesStore();
  const authority = new ExtensionAuthority();
  const isMain = () => true;
  render(
    <ChromeItemsProvider>
      <PageSharing source={source} client={client} notices={notices} openSettings={openSettings} isMain={isMain} />
      <GatedBars authority={authority} />
    </ChromeItemsProvider>,
  );
  const say = async (sharing: string) => {
    await act(async () => {
      heard?.(JSON.stringify({ sharing }));
    });
  };

  return { publish, setContextSharing, openSettings, say };
}

const item = () => screen.queryByRole('button', { name: ITEM });

describe('the status item of what is shared', () => {
  it('is not there while sharing is off', async () => {
    const { publish } = mount('off');

    await pass();

    expect(item()).toBeNull();
    expect(publish).not.toHaveBeenCalled();
  });

  it('is there while the page is shared, shows what was sent, and leaves when sharing is turned off', async () => {
    const { say, setContextSharing, openSettings } = mount('page');
    const user = userEvent.setup();
    await arrive(() => item() !== null, 'the item');

    await user.click(screen.getByRole('button', { name: ITEM }));
    expect(screen.getByText('Agents can be told the page you have open.')).toBeInTheDocument();
    expect(screen.getByText('Widgets of the north')).toBeInTheDocument();
    // The popover's buttons are asked for by their words: jsdom draws no native popover, and reads its content as hidden.
    await user.click(screen.getByText('Change'));
    expect(openSettings).toHaveBeenCalledWith(AGENT_ACCESS_SETTINGS_TARGET);
    await user.click(screen.getByText('Stop sharing'));
    expect(setContextSharing.mock.calls).toEqual([['off']]);
    expect(item()).not.toBeNull();
    await say('off');
    await arrive(() => item() === null, 'the item is gone');
  });
});
