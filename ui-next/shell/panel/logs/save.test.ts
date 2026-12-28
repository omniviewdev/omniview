import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  browserSave,
  nativeSave,
  NATIVE_SAVE_MAX_CHARS,
  type FileSink,
  type NativeSaveHost,
  type SaveDialog,
  type SaveRoute,
} from './save';

// The routes an export is saved through. The browser (server mode) saves a download: the parts become one Blob, whose address is followed by an anchor with the file's name. The native window asks the host's save dialog for a path
// first, and writes the file, joined, in the one call the host has (`WriteFileContent`: nothing in the host takes a file a part at a time). jsdom has no downloads:
// the address and the click are the test's, and so are the dialog and the write.

const clicked: Array<{ readonly download: string; readonly href: string }> = [];
let blobs: Blob[] = [];
const original = {
  create: Object.getOwnPropertyDescriptor(URL, 'createObjectURL'),
  revoke: Object.getOwnPropertyDescriptor(URL, 'revokeObjectURL'),
};

beforeEach(() => {
  vi.useFakeTimers();
  clicked.length = 0;
  blobs = [];
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    value: (blob: Blob) => {
      blobs.push(blob);
      return 'blob:the-file';
    },
  });
  Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() });
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click(
    this: HTMLAnchorElement,
  ) {
    clicked.push({ download: this.download, href: this.href });
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  for (const [key, descriptor] of [
    ['createObjectURL', original.create],
    ['revokeObjectURL', original.revoke],
  ] as const) {
    if (descriptor === undefined) {
      Reflect.deleteProperty(URL, key);
    } else {
      Object.defineProperty(URL, key, descriptor);
    }
  }

  document.body.replaceChildren();
});

/** The sink a route answered; a route that answered none is a failure of the test. */
async function sinkOf(route: SaveRoute, name: string, type: string, size = 10): Promise<FileSink> {
  const sink = await route(name, type, () => size);
  if (sink === undefined) {
    throw new Error('the route answered no sink');
  }

  return sink;
}

describe("the browser's save route", () => {
  it('hands the file over as one download: the parts are one blob of the type, and an anchor with the name follows its address and takes itself away', async () => {
    const sink = await sinkOf(browserSave, 'orders.log', 'text/plain');
    await sink.write('one\n');
    await sink.write('two\n');
    await sink.finish();
    expect(blobs).toHaveLength(1);
    expect(blobs[0]?.type).toBe('text/plain');
    await expect(blobs[0]?.text()).resolves.toBe('one\ntwo\n');
    expect(clicked).toEqual([{ download: 'orders.log', href: 'blob:the-file' }]);
    expect(document.querySelector('a')).toBeNull();
  });

  it('says the name the file was handed over under: the name the anchor carries, since the browser says no other', async () => {
    const sink = await sinkOf(browserSave, 'orders.log', 'text/plain');
    await sink.write('one\n');
    await expect(sink.finish()).resolves.toBe('orders.log');
  });

  it('lets go of the address a while after the click and not before: a browser may start the download after it', async () => {
    const sink = await sinkOf(browserSave, 'orders.log', 'text/plain');
    await sink.write('one\n');
    await sink.finish();
    expect(URL.revokeObjectURL).not.toHaveBeenCalled();
    vi.advanceTimersByTime(30_000);
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:the-file');
  });

  it('makes no address and no download for a file that was given up', async () => {
    const sink = await sinkOf(browserSave, 'orders.log', 'text/plain');
    await sink.write('one\n');
    sink.abort();
    expect(blobs).toHaveLength(0);
    expect(clicked).toEqual([]);
  });

  it('says so when the browser cannot make an address for the file: the caller tells the person', async () => {
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: undefined });
    const sink = await sinkOf(browserSave, 'orders.log', 'text/plain');
    await sink.write('one\n');
    await expect(sink.finish()).rejects.toThrow(/cannot save/);
    expect(clicked).toEqual([]);
  });

  it('asks nothing of the size of the file: a blob has no limit of one string', async () => {
    const size = vi.fn(() => 10);
    await browserSave('orders.log', 'text/plain', size);
    expect(size).not.toHaveBeenCalled();
  });
});

type Hosted = {
  readonly host: NativeSaveHost;
  readonly dialogs: SaveDialog[];
  readonly written: Array<{ readonly path: string; readonly text: string }>;
};

/** The host's two calls as a test has them: the dialog answers `path` (nothing chosen is the empty path, as the host answers a cancel), and the write keeps what it was given. */
function hosted(path = '/Users/me/Documents/orders.log', failure?: Error): Hosted {
  const dialogs: SaveDialog[] = [];
  const written: Array<{ readonly path: string; readonly text: string }> = [];
  return {
    dialogs,
    written,
    host: {
      dialog: async (options) => {
        dialogs.push(options);
        return Promise.resolve(path);
      },
      write: async (to, text) => {
        if (failure !== undefined) {
          throw failure;
        }

        written.push({ path: to, text });
        return Promise.resolve();
      },
    },
  };
}

describe("the native window's save route", () => {
  it("asks the host's save dialog first, with the name it offers and the type of file it saves, and writes nothing until the file is whole", async () => {
    const { host, dialogs, written } = hosted();
    const sink = await sinkOf(nativeSave(host), 'orders-2026-12-02T03-01-02Z.log', 'text/plain');
    expect(dialogs).toEqual([
      {
        title: 'Save the log',
        defaultFilename: 'orders-2026-12-02T03-01-02Z.log',
        filters: [{ displayName: 'LOG files (*.log)', pattern: '*.log' }],
      },
    ]);
    await sink.write('one\n');
    await sink.write('two\n');
    expect(written).toEqual([]);
  });

  it('writes the whole file in the one call the host has, to the path the person chose, and says the name that path ends in', async () => {
    const { host, written } = hosted('/Users/me/Documents/my orders.log');
    const sink = await sinkOf(nativeSave(host), 'orders.log', 'text/plain');
    await sink.write('one\n');
    await sink.write('two\n');
    await expect(sink.finish()).resolves.toBe('my orders.log');
    expect(written).toEqual([{ path: '/Users/me/Documents/my orders.log', text: 'one\ntwo\n' }]);
  });

  it('says the name that a Windows path ends in as well', async () => {
    const { host } = hosted('C:\\Users\\me\\Documents\\orders.jsonl');
    const sink = await sinkOf(nativeSave(host), 'orders.jsonl', 'application/x-ndjson');
    await sink.write('{}\n');
    await expect(sink.finish()).resolves.toBe('orders.jsonl');
  });

  it('filters the dialog by the extension of the name it offers', async () => {
    const { host, dialogs } = hosted();
    await sinkOf(nativeSave(host), 'orders.jsonl', 'application/x-ndjson');
    expect(dialogs[0]?.filters).toEqual([
      { displayName: 'JSONL files (*.jsonl)', pattern: '*.jsonl' },
    ]);
  });

  it('answers no sink when the person cancels the dialog, which the host answers with no path: nothing is asked of the host again', async () => {
    const { host, written } = hosted('');
    await expect(nativeSave(host)('orders.log', 'text/plain', () => 10)).resolves.toBeUndefined();
    expect(written).toEqual([]);
  });

  it('fails the end of the file when the host cannot write it, so that no export is reported that wrote nothing', async () => {
    const { host } = hosted('/Users/me/orders.log', new Error('permission denied'));
    const sink = await sinkOf(nativeSave(host), 'orders.log', 'text/plain');
    await sink.write('one\n');
    await expect(sink.finish()).rejects.toThrow('permission denied');
  });

  it('writes nothing for a file that was given up', async () => {
    const { host, written } = hosted();
    const sink = await sinkOf(nativeSave(host), 'orders.log', 'text/plain');
    await sink.write('one\n');
    sink.abort();
    expect(written).toEqual([]);
  });

  it('refuses a file that is longer than the host can take in one write before it shows the dialog, and says how long it is and how long it may be', async () => {
    const { host, dialogs } = hosted();
    await expect(nativeSave(host, 1000)('orders.log', 'text/plain', () => 1500)).rejects.toThrow(
      'it has about 1,500 characters, and this window can save at most 1,000 in one write',
    );
    expect(dialogs).toEqual([]);
  });

  it("takes a file of exactly the longest size, and refuses one character more: the bound is the host's one call", async () => {
    const { host, dialogs } = hosted();
    await sinkOf(nativeSave(host), 'orders.log', 'text/plain', NATIVE_SAVE_MAX_CHARS);
    expect(dialogs).toHaveLength(1);
    await expect(
      nativeSave(host)('orders.log', 'text/plain', () => NATIVE_SAVE_MAX_CHARS + 1),
    ).rejects.toThrow(/at most/);
    expect(dialogs).toHaveLength(1);
  });
});
