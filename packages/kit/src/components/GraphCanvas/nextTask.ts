let channel: MessageChannel | undefined;
const queued: Array<() => void> = [];

/** Runs `work` in a task of its own, in the order asked for: the input and the paint that wait go first. */
export function nextTask(work: () => void): void {
  if (channel === undefined) {
    channel = new MessageChannel();
    channel.port1.onmessage = () => {
      queued.shift()?.();
    };
  }

  queued.push(work);
  channel.port2.postMessage(undefined);
}
