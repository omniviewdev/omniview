import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { makeTurns, type Turns } from './turn';

// What an export waits on between two chunks (LOGS-MS 4.5): a task of the message queue, which an engine runs after the frame and the input that are waiting and does not hold back to a second in a page that is hidden, as it does a timer.
// While the page is hidden nobody sees a frame, and the chunks follow each other. The engine's channel is the test's: a message is delivered when the test says so.

type Port = { onmessage: ((event: unknown) => void) | null; readonly close: Mock };

class Channel {
  static made: Channel[] = [];
  readonly port1: Port = { onmessage: null, close: vi.fn() };
  readonly port2 = { postMessage: vi.fn(), close: vi.fn() };

  constructor() {
    Channel.made.push(this);
  }

  /** The engine delivers the message that was sent. */
  deliver(): void {
    this.port1.onmessage?.({});
  }
}

beforeEach(() => {
  Channel.made = [];
  vi.stubGlobal('MessageChannel', Channel);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** Lets the promise callbacks that are due run: a turn is an async function, and the one that waits for it is another. */
const settle = async (): Promise<void> => {
  for (let tick = 0; tick < 6; tick += 1) {
    await Promise.resolve();
  }
};

/** A turn that was asked for, and whether it is over. */
function asked(turns: Turns): { readonly over: () => boolean } {
  let over = false;
  void turns.turn().then(() => {
    over = true;
  });
  return { over: () => over };
}

describe('the turn an export gives up between two chunks', () => {
  it('is over when a message the turn sent to itself comes back, and not before: a task of the message queue', async () => {
    const turns = makeTurns();
    const turn = asked(turns);
    await settle();
    const [channel] = Channel.made;
    expect(channel?.port2.postMessage).toHaveBeenCalledTimes(1);
    expect(turn.over()).toBe(false);
    channel?.deliver();
    await settle();
    expect(turn.over()).toBe(true);
  });

  it('sets no timer: a timer of a page that is hidden waits a second or a minute, and a message does not', async () => {
    const timer = vi.spyOn(globalThis, 'setTimeout');
    const turns = makeTurns();
    asked(turns);
    await settle();
    Channel.made[0]?.deliver();
    await settle();
    expect(timer).not.toHaveBeenCalled();
  });

  it('makes one channel for all its turns, at the first of them, and sends each turn its own message', async () => {
    const turns = makeTurns();
    expect(Channel.made).toHaveLength(0);
    for (let count = 1; count <= 3; count += 1) {
      const turn = asked(turns);
      await settle();
      expect(Channel.made).toHaveLength(1);
      expect(Channel.made[0]?.port2.postMessage).toHaveBeenCalledTimes(count);
      Channel.made[0]?.deliver();
      await settle();
      expect(turn.over()).toBe(true);
    }
  });

  it('is over at once while the page is hidden, and sends no message: nobody sees a frame, and the chunks may follow each other', async () => {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    const turns = makeTurns();
    const turn = asked(turns);
    await settle();
    expect(turn.over()).toBe(true);
    expect(Channel.made).toHaveLength(0);
  });

  it('waits again when the page is shown again: the next turn is a message', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    const turns = makeTurns();
    await turns.turn();
    hidden.mockReturnValue(false);
    const turn = asked(turns);
    await settle();
    expect(Channel.made[0]?.port2.postMessage).toHaveBeenCalledTimes(1);
    expect(turn.over()).toBe(false);
    Channel.made[0]?.deliver();
    await settle();
    expect(turn.over()).toBe(true);
  });

  it('closes both ports of its channel when it is closed, and makes another for a turn that is asked for after that', async () => {
    const turns = makeTurns();
    asked(turns);
    await settle();
    Channel.made[0]?.deliver();
    turns.close();
    expect(Channel.made[0]?.port1.close).toHaveBeenCalledTimes(1);
    expect(Channel.made[0]?.port2.close).toHaveBeenCalledTimes(1);
    asked(turns);
    await settle();
    expect(Channel.made).toHaveLength(2);
  });

  it('closes nothing when no turn was ever given up: an export of one chunk made no channel', () => {
    const turns = makeTurns();
    turns.close();
    expect(Channel.made).toHaveLength(0);
  });
});
