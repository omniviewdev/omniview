import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createNoticesStore } from '../../../shell/core/notices/store';
import { AGENT_ACCESS_SETTINGS_TARGET } from '../../../shell/settings/model/target';
import { ExtensionAuthority } from '../extensions/extensionAuthority';
import { ChromeItemsProvider } from '../../../shell/chrome/hostItems';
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

// The name says the level, in the words the item shows.
const ITEM = /Sharing (page|selection) with agents/;
const record = {
  v: 1,
  visit: 1,
  page: {
    plugin: 'acme',
    contribution: 'widgets',
    kind: 'list',
    title: 'Widgets of the north',
    crumbs: [],
  },
  unsaved: false,
} as const;
const source = { get: () => record, subscribe: () => () => undefined };

function mount(initial: string, { running = true }: { readonly running?: boolean } = {}) {
  let level = initial;
  let heard: (() => void) | undefined;
  const publish = vi.fn(async (_document: string, _record: string) => undefined);
  const setContextSharing = vi.fn(async () => undefined);
  const openSettings = vi.fn();
  const client = {
    host: {
      wants: async () => level,
      publish,
      onWants: (listener: () => void) => {
        heard = listener;
        return () => {
          heard = undefined;
        };
      },
    },
    server: {
      read: async () => ({ contextUnanswered: false, running }),
      setContextSharing,
      onChanged: () => () => undefined,
    },
  };
  const notices = createNoticesStore();
  const authority = new ExtensionAuthority();
  const isMain = () => true;
  render(
    <ChromeItemsProvider>
      <PageSharing
        source={source}
        client={client}
        notices={notices}
        openSettings={openSettings}
        isMain={isMain}
      />
      <GatedBars authority={authority} />
    </ChromeItemsProvider>,
  );
  const say = async (sharing: string) => {
    level = sharing;
    await act(async () => {
      heard?.();
    });
  };

  return { publish, setContextSharing, openSettings, say, notices };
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

  // A disk that cannot be written: the host has stopped, and the item leaves with its popover.
  it('says in a notice that sharing is stopped but not saved', async () => {
    const { say, setContextSharing, notices } = mount('page');
    setContextSharing.mockRejectedValue(
      new Error('the change is in force, but it could not be saved: a restart would undo it'),
    );
    const user = userEvent.setup();
    await arrive(() => item() !== null, 'the item');

    await user.click(screen.getByRole('button', { name: ITEM }));
    await user.click(screen.getByText('Stop sharing'));
    expect(screen.queryByText(/Couldn’t stop sharing/)).toBeNull();
    await say('off');
    await arrive(() => item() === null, 'the item is gone');

    expect(notices.getSnapshot().recent).toEqual([
      expect.objectContaining({
        title: 'Sharing is stopped, but not saved',
        text: 'A restart would undo it.',
      }),
    ]);
  });

  // The item may be the only one of its group: its neighbour is then what the status bar has after it.
  it('leaves the focus on a neighbour in the status bar when a stop takes the item away', async () => {
    const { say } = mount('page');
    const user = userEvent.setup();
    await arrive(() => item() !== null, 'the item');

    await user.click(screen.getByRole('button', { name: ITEM }));
    screen.getByText('Stop sharing').closest('button')?.focus();
    await user.keyboard('{Enter}');
    await say('off');
    await arrive(() => item() === null, 'the item is gone');
    await pass();

    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement?.closest('footer')).not.toBeNull();
  });

  it('says that nothing can be read while the server does not listen', async () => {
    mount('page', { running: false });
    const user = userEvent.setup();
    await arrive(() => item() !== null, 'the item');

    await user.click(screen.getByRole('button', { name: ITEM }));

    expect(
      await screen.findByText('The agent server is not listening, so nothing can be read now.'),
    ).toBeInTheDocument();
  });
});
