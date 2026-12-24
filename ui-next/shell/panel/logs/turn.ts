// What an export waits on between two chunks (LOGS-MS 4.5): a task of the message queue. An engine runs it after the frame and the input that are waiting and before the next timer, and does not hold it back in a page that is hidden: a timer
// there waits a second (a minute, once the page has been hidden for five minutes), so a log of a hundred chunks written a timer apart would take a hundred seconds or more. Nobody sees a frame of a hidden page, so while the page is hidden
// the chunks follow each other and no turn is given up.

/** The turns an export gives up, and the channel they go through. One export makes one, and lets go of it when it is over. */
export type Turns = {
  /** Gives up the event loop until a task of the message queue comes: what waits (a frame, the input) runs first. Nothing to wait for while the page is hidden. */
  readonly turn: () => Promise<void>;
  /** Lets go of the channel, and ends a turn that is waiting. A turn asked for after that makes another channel. */
  readonly close: () => void;
};

export function makeTurns(): Turns {
  // Made at the first turn: an export of one chunk needs none. The message a turn sends to itself comes back as the task it waits for.
  let channel: MessageChannel | undefined;
  let waiting: (() => void) | undefined;

  const arrived = (): void => {
    const done = waiting;
    waiting = undefined;
    done?.();
  };

  return {
    turn: async () => {
      if (document.hidden) {
        return;
      }

      await new Promise<void>((resolve) => {
        if (channel === undefined) {
          channel = new MessageChannel();
          channel.port1.onmessage = arrived;
        }

        waiting = resolve;
        channel.port2.postMessage(null);
      });
    },
    close: () => {
      channel?.port1.close();
      channel?.port2.close();
      channel = undefined;
      arrived();
    },
  };
}
