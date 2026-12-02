import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { browserSave } from './save';

// The route an export is saved through when the window is a browser (server mode): the parts become one Blob, whose address is followed by an anchor with the file's name, as a download. The native window has no route of its own yet
// (docs: nothing in the host binds a streaming save; docs/ui-next/status/LOGS-MS.md, S7 report). jsdom has no downloads: the address and the click are the test's.

const clicked: Array<{ readonly download: string; readonly href: string }> = [];
let blobs: Blob[] = [];
const original = { create: Object.getOwnPropertyDescriptor(URL, 'createObjectURL'), revoke: Object.getOwnPropertyDescriptor(URL, 'revokeObjectURL') };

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
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function click(this: HTMLAnchorElement) {
    clicked.push({ download: this.download, href: this.href });
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  for (const [key, descriptor] of [['createObjectURL', original.create], ['revokeObjectURL', original.revoke]] as const) {
    if (descriptor === undefined) {
      Reflect.deleteProperty(URL, key);
    } else {
      Object.defineProperty(URL, key, descriptor);
    }
  }

  document.body.replaceChildren();
});

describe('the browser\'s save route', () => {
  it('hands the file over as one download: the parts are one blob of the type, and an anchor with the name follows its address and takes itself away', async () => {
    const sink = browserSave('orders.log', 'text/plain');
    await sink.write('one\n');
    await sink.write('two\n');
    await sink.finish();
    expect(blobs).toHaveLength(1);
    expect(blobs[0]?.type).toBe('text/plain');
    await expect(blobs[0]?.text()).resolves.toBe('one\ntwo\n');
    expect(clicked).toEqual([{ download: 'orders.log', href: 'blob:the-file' }]);
    expect(document.querySelector('a')).toBeNull();
  });

  it('lets go of the address a while after the click and not before: a browser may start the download after it', async () => {
    const sink = browserSave('orders.log', 'text/plain');
    await sink.write('one\n');
    await sink.finish();
    expect(URL.revokeObjectURL).not.toHaveBeenCalled();
    vi.advanceTimersByTime(30_000);
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:the-file');
  });

  it('makes no address and no download for a file that was given up', async () => {
    const sink = browserSave('orders.log', 'text/plain');
    await sink.write('one\n');
    sink.abort();
    expect(blobs).toHaveLength(0);
    expect(clicked).toEqual([]);
  });

  it('says so when the browser cannot make an address for the file: the caller tells the person', async () => {
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: undefined });
    const sink = browserSave('orders.log', 'text/plain');
    await sink.write('one\n');
    await expect(async () => sink.finish()).rejects.toThrow(/cannot save/);
    expect(clicked).toEqual([]);
  });
});
