import { describe, expect, it, vi } from 'vitest';
import { createNoticesStore } from '../../../shell/core/notices/store';
import { watchSharingNotice } from './sharingNotice';

// The one notice of a server that was on before the person was shown what sharing shows.

const settle = async () => {
  await new Promise((resolve) => {
    setImmediate(resolve);
  });
};

function server(unanswered: boolean) {
  const listeners = new Set<() => void>();
  let held = unanswered;
  const client = {
    read: vi.fn(async () => ({ contextUnanswered: held, running: true })),
    setContextSharing: vi.fn(async (_level: string) => undefined),
    onChanged: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    client,
    listeners,
    change: async (next: boolean) => {
      held = next;
      for (const listener of listeners) {
        listener();
      }

      await settle();
    },
  };
}

async function watch(unanswered = true) {
  const made = server(unanswered);
  const notices = createNoticesStore();
  const stop = watchSharingNotice(made.client, notices);
  await settle();
  const shown = () => notices.getSnapshot().recent;
  const toasts = () => notices.getSnapshot().toasts;
  return { ...made, notices, stop, shown, toasts };
}

const press = async (made: Awaited<ReturnType<typeof watch>>, label: string) => {
  const record = made.shown()[0];
  const action = record?.actions.find((one) => one.label === label);
  if (record === undefined || action === undefined) {
    throw new Error(`no action ${label}`);
  }

  made.notices.run(record.id, action.id);
  await settle();
};

describe('the notice of sharing that waits for an answer', () => {
  it('says that nothing is shared, and stays until it is answered', async () => {
    const made = await watch();

    expect(made.shown()).toHaveLength(1);
    expect(made.shown()[0]?.title).toBe('Agents can be told what you have open');
    expect(made.shown()[0]?.text).toContain('Nothing is shared until you choose');
    expect(made.shown()[0]?.actions.map((action) => action.label)).toEqual([
      'Share the page',
      'Keep off',
    ]);
    expect(made.client.setContextSharing).not.toHaveBeenCalled();
    await made.change(true);
    expect(made.shown()).toHaveLength(1);
  });

  it.each([
    ['Share the page', 'page'],
    ['Keep off', 'off'],
  ])('sends the answer of %s', async (label, level) => {
    const made = await watch();

    await press(made, label);

    expect(made.client.setContextSharing.mock.calls).toEqual([[level]]);
    await made.change(false);
    expect(made.toasts().items).toHaveLength(0);
  });

  // A question asked in a calm colour, whose toast still waits for its answer.
  it('asks calmly, in a toast that stays', async () => {
    const made = await watch();

    expect(made.shown()[0]?.severity).toBe('info');
    expect(made.toasts().items.map((toast) => toast.sticky)).toEqual([true]);
  });

  it('takes a no in the host’s question as no answer: nothing fails, and it is asked again', async () => {
    const made = await watch();
    made.client.setContextSharing.mockRejectedValueOnce(new Error('settings approval denied'));

    await press(made, 'Share the page');

    expect(made.shown().map((record) => record.title)).toEqual([
      'Agents can be told what you have open',
    ]);
    expect(made.shown()[0]?.read).toBe(false);
    expect(made.toasts().items).toHaveLength(1);
    await press(made, 'Share the page');
    expect(made.client.setContextSharing.mock.calls).toEqual([['page'], ['page']]);
  });

  it('says a failure, and asks again while the answer is open', async () => {
    const made = await watch();
    made.client.setContextSharing.mockRejectedValueOnce(new Error('the settings cannot be saved'));

    await press(made, 'Share the page');

    expect(
      made
        .shown()
        .map((record) => [record.title, record.read])
        .sort(),
    ).toEqual([
      ['Agents can be told what you have open', false],
      ["Couldn't share the page", false],
    ]);
  });

  it('says nothing where nothing waits, and listens to nothing once it is stopped', async () => {
    const made = await watch(false);

    expect(made.shown()).toHaveLength(0);
    made.stop();
    expect(made.listeners.size).toBe(0);
  });
});
