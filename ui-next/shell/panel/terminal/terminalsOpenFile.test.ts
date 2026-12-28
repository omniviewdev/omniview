import { afterEach, describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../core/notices/testing';
import { createPanelStore, HOST } from '../../core/panel';
import type { TerminalReveal } from './feed';
import type { OpenFile } from './openFile';
import { createTerminals, type TerminalsOptions } from './terminals';
import { fakeTerminalFeed } from './testing';
import { TERMINAL_TOOL } from './tool';

// `openFile` IN THE WINDOW (#696 step 5): the action the terminal calls when a person follows a file link. The window's own default reveals the file in the file manager through the session's feed and copies `path:line:col`, and tells the
// shell's notices when the host refused; a host that registers `openFile` (the editor, one day) takes over, and the terminal calls it with the file and where the click was and nothing else. Real panel model, real registry and notices.

afterEach(() => {
  vi.restoreAllMocks();
});

function rig(
  options: Partial<TerminalsOptions> = {},
  reveal: () => Promise<TerminalReveal> = async () => Promise.resolve({ revealed: true }),
) {
  const fixture = makeNotices();
  const store = createPanelStore();
  store.registerTool(TERMINAL_TOOL);
  const copies: string[] = [];
  const reveals: Array<readonly [string, string]> = [];
  const terminals = createTerminals(store, {
    notices: fixture.store,
    copy: async (text) => {
      copies.push(text);
      return Promise.resolve(true);
    },
    ...options,
  });
  terminals.attach();
  const feed = fakeTerminalFeed({
    revealFile: async (rowDirectory, path) => {
      reveals.push([rowDirectory, path]);
      return reveal();
    },
  });
  const opened = terminals.sessions.open({
    plugin: HOST,
    id: 'local',
    title: 'zsh',
    open: () => feed,
  });
  return {
    terminals,
    session: opened?.id ?? '',
    copies,
    reveals,
    records: () => fixture.store.selectors.recent(),
  };
}

describe("the window's default", () => {
  it("reveals the file through the session's own feed, with the directory the link was asked with, and copies the path with its position", async () => {
    const { terminals, session, copies, reveals, records } = rig();
    await terminals.sessions.openFile(
      { path: '/work/src/a.go', line: 12, col: 3 },
      { session, rowDirectory: '/work' },
    );
    expect(reveals).toEqual([['/work', '/work/src/a.go']]);
    expect(copies).toEqual(['/work/src/a.go:12:3']);
    expect(records()).toHaveLength(0);
  });

  it('tells the notices what the host refused, in words, and has copied the path all the same', async () => {
    const { terminals, session, copies, records } = rig({}, async () =>
      Promise.resolve({ revealed: false, reason: 'server-mode' }),
    );
    await terminals.sessions.openFile({ path: '/work/src/a.go' }, { session, rowDirectory: '' });
    expect(copies).toEqual(['/work/src/a.go']);
    expect(records()).toHaveLength(1);
    expect(records()[0]).toMatchObject({
      title: 'Copied path',
      text: 'Revealing files is not available in the browser.',
    });
  });

  it('copies and says nothing for a window that has no notices', async () => {
    const { terminals, session, copies } = rig({ notices: undefined }, async () =>
      Promise.resolve({ revealed: false, reason: 'server-mode' }),
    );
    await expect(
      terminals.sessions.openFile({ path: '/a' }, { session, rowDirectory: '' }),
    ).resolves.toBeUndefined();
    expect(copies).toEqual(['/a']);
  });
});

describe('a host that registers `openFile`', () => {
  it('takes over: the terminal calls it with the file and where the click was, and the default does not run', async () => {
    const open = vi.fn<OpenFile>(async () => Promise.resolve());
    const { terminals, session, copies, reveals } = rig({ openFile: open });
    await terminals.sessions.openFile(
      { path: '/work/src/a.go', line: 12, col: 3 },
      { session, rowDirectory: '/work' },
    );
    expect(open).toHaveBeenCalledExactlyOnceWith(
      { path: '/work/src/a.go', line: 12, col: 3 },
      { session, rowDirectory: '/work' },
    );
    expect(reveals).toEqual([]);
    expect(copies).toEqual([]);
  });

  it('is never allowed to throw into a click: a rejection is one warning and nothing else', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const { terminals, session } = rig({
      openFile: () => {
        throw new Error('the editor is not there');
      },
    });
    await expect(
      terminals.sessions.openFile({ path: '/a' }, { session, rowDirectory: '' }),
    ).resolves.toBeUndefined();
    expect(warn).toHaveBeenCalledTimes(1);
  });
});
