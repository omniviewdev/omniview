import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { parseAppError } from '../errors/parseAppError';
import { runAction } from './service';

const native = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Call: { ByName: native.invoke },
}));

const service = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service';
const question = { id: 'q-1', title: 'Restart web-0?', label: 'Restart' };
const answer = { value: { kind: 'null' } };
const sent = () =>
  native.invoke.mock.calls.map(([method, , , encoded, ...rest]) => [
    (method as string).slice(service.length + 1),
    encoded,
    ...rest,
  ]);
const held = <T>() => {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((settle) => {
    resolve = settle;
  });
  return { promise, resolve };
};

beforeEach(() => {
  native.invoke.mockReset();
});

describe('a run the person is asked about in the window', () => {
  it("sends the yes with the same request and the question's id, and nothing before it", async () => {
    native.invoke.mockResolvedValueOnce({ question }).mockResolvedValueOnce(answer);
    const yes = held<boolean>();
    const ask = vi.fn(async () => yes.promise);
    const run = runAction('p', 'unary', '{"a":1}', { ask });
    await vi.waitFor(() => {
      expect(ask).toHaveBeenCalledExactlyOnceWith(question);
    });
    expect(sent()).toEqual([['RunAsking', '{"a":1}']]);
    yes.resolve(true);
    await expect(run).resolves.toEqual(answer);
    expect(sent()).toEqual([
      ['RunAsking', '{"a":1}'],
      ['RunApproved', '{"a":1}', 'q-1'],
    ]);
  });

  it('asks again where the host answers a new question', async () => {
    const second = { ...question, id: 'q-2' };
    native.invoke
      .mockResolvedValueOnce({ question })
      .mockResolvedValueOnce({ question: second })
      .mockResolvedValueOnce(answer);
    const ask = vi.fn(async () => true);
    await expect(runAction('p', 'unary', 'e', { ask })).resolves.toEqual(answer);
    expect(ask.mock.calls).toEqual([[question], [second]]);
    expect(sent().at(-1)).toEqual(['RunApproved', 'e', 'q-2']);
  });

  it('sends nothing more where the person does not approve, and reads as a decline', async () => {
    native.invoke.mockResolvedValueOnce({ question });
    const refused = await runAction('p', 'tracked', 'e', { ask: async () => false }).catch(
      (error: unknown) => parseAppError(error),
    );
    expect(refused).toMatchObject({ code: 'DECLINED', notDispatched: true });
    expect(sent()).toEqual([['RunAsking', 'e']]);
  });

  it("takes the press of a form's own button for the yes", async () => {
    native.invoke.mockResolvedValueOnce(answer);
    const ask = vi.fn(async () => true);
    await expect(runAction('p', 'unary', 'e', { ask, reviewed: true })).resolves.toEqual(answer);
    expect(sent()).toEqual([['RunApproved', 'e', '']]);
    expect(ask).not.toHaveBeenCalled();
  });

  it('cancels the call in flight, and sends no yes given after the run was cancelled', async () => {
    const cancel = vi.fn();
    native.invoke.mockReturnValueOnce(new CancellablePromise<never>(() => undefined, cancel));
    const first = runAction('p', 'unary', 'e', { ask: async () => true });
    void first.cancel();
    await expect(first).rejects.toBeDefined();
    expect(cancel).toHaveBeenCalledOnce();

    native.invoke.mockReset();
    native.invoke.mockReturnValueOnce(
      new CancellablePromise<unknown>((resolve) => {
        resolve({ question });
      }),
    );
    const yes = held<boolean>();
    const ask = vi.fn(async () => yes.promise);
    const second = runAction('p', 'unary', 'e', { ask });
    await vi.waitFor(() => {
      expect(ask).toHaveBeenCalled();
    });
    void second.cancel();
    await expect(second).rejects.toBeDefined();
    yes.resolve(true);
    await Promise.resolve();
    expect(sent()).toEqual([['RunAsking', 'e']]);
  });

  // The dialog of a cancelled run answers no as it leaves: that is no decline of anyone's, and a rejection after the cancel would be nobody's to handle.
  it('reads the no of a dialog that a cancel took away as the cancel, not as a decline', async () => {
    native.invoke.mockReturnValueOnce(
      new CancellablePromise<unknown>((resolve) => {
        resolve({ question });
      }),
    );
    const yes = held<boolean>();
    const late = vi.fn();
    const ask = vi.fn(async () => yes.promise);
    const run = runAction('p', 'unary', 'e', { ask });
    await vi.waitFor(() => {
      expect(ask).toHaveBeenCalled();
    });
    void run.cancel();
    await expect(run).rejects.toBeDefined();
    process.on('unhandledRejection', late);
    yes.resolve(false);
    await new Promise((resolve) => {
      setImmediate(resolve);
    });
    process.off('unhandledRejection', late);
    expect(late).not.toHaveBeenCalled();
  });
});
