import { ErrorTypes } from '@omniviewdev/runtime/ui/v2';
import { ThemeProvider } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { IdentityEditor } from './IdentityEditor';
import { createIdentityEdits } from './identityEdits';
import {
  type ConnectionLook,
  type ConnectionLooksApi,
  type ConnectionLookState,
  type IdentityChange,
} from '../../../shell/connections/contracts';
import { IdentityEditing } from './IdentityEditing';
import { connection, connectionStore } from '../home/homeTesting';

// The editor of a connection's look, with a stand-in for the host's calls. jsdom decodes and draws no picture: the crop's geometry is `crop.test.ts`, and the rest of a picture is seen in the browsers.

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.open = true;
  };
});
afterEach(cleanup);

const lettersFor = (name: string): string => name.slice(0, 2).toUpperCase();

function mount(look: ConnectionLook = {}, over: Partial<ConnectionLooksApi> = {}, src?: string) {
  const read = vi.fn(
    async (_plugin: string, _key: string, name: string): Promise<ConnectionLookState> =>
      Promise.resolve({
        look,
        src,
        revision: 'r1',
        default: { letters: lettersFor(name === '' ? 'orders' : name), tone: 'teal' },
      }),
  );
  const save = vi.fn(
    async (
      _plugin: string,
      _key: string,
      _change: IdentityChange,
    ): Promise<ConnectionLookState | null> => Promise.resolve(null),
  );
  const put = vi.fn(async () => Promise.resolve({ id: 'a'.repeat(64), src: '/_visuals/a.png' }));
  const looks: ConnectionLooksApi = {
    read,
    save,
    put,
    offerTone: async () => Promise.resolve(true),
    ...over,
  };
  const onSaved = vi.fn(async () => Promise.resolve());
  const onClose = vi.fn();
  const north = connection('acme', 'north-1', 'orders');
  render(
    <ThemeProvider themeId="void">
      <IdentityEditor connection={north} looks={looks} onSaved={onSaved} onClose={onClose} />
    </ThemeProvider>,
  );
  return { user: userEvent.setup(), read, save, put, onSaved, onClose };
}

/** The sheet, once the look is read and the form is in it. */
const sheet = async () => {
  await screen.findByRole('group', { name: 'Preview' });
  return screen.getByRole('dialog', { name: 'Edit identity' });
};
const drawn = (): Array<string | null> =>
  [
    ...within(screen.getByRole('group', { name: 'Preview' })).getAllByText(
      (_, element) => element?.getAttribute('data-ov-part') === 'avatar',
    ),
  ].map(
    (tile) =>
      `${tile.querySelector('[data-ov-letters]')?.getAttribute('data-ov-letters') ?? tile.querySelector('[data-ov-glyph]')?.getAttribute('data-ov-glyph') ?? 'picture'} ${tile.getAttribute('data-ov-tone') ?? ''}`,
  );
const all = (text: string): string[] => Array.from({ length: 12 }, () => text);

describe('the editor of an identity', () => {
  it('opens on what is stored and has nothing to save or to reset where nothing was chosen', async () => {
    mount();
    await sheet();
    expect(drawn()).toEqual(all('OR teal'));
    expect(screen.getByRole('button', { name: 'Save' })).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('button', { name: 'Reset to default' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('draws letters and a colour in every tile as they are chosen, and stores those two alone', async () => {
    const { user, save, onSaved, onClose } = mount();
    await sheet();
    await user.type(screen.getByRole('textbox', { name: 'Letters' }), 'px');
    await user.click(screen.getByRole('radio', { name: 'Red' }));
    expect(drawn()).toEqual(all('PX red'));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(save).toHaveBeenCalledExactlyOnceWith('acme', 'north-1', {
      look: { letters: 'PX', tone: 'red' },
      revision: 'r1',
    });
    expect(onSaved).toHaveBeenCalledOnce();
  });

  it('takes two letters at the most', async () => {
    const { user } = mount();
    await sheet();
    await user.type(screen.getByRole('textbox', { name: 'Letters' }), 'abc');
    expect(screen.getByRole('textbox', { name: 'Letters' })).toHaveValue('ab');
    await user.clear(screen.getByRole('textbox', { name: 'Letters' }));
    await user.paste('🇩🇪🇫🇷x');
    expect(screen.getByRole('textbox', { name: 'Letters' })).toHaveValue('🇩🇪🇫🇷');
  });

  it('asks the host for the default of the name as it is typed, and draws the answer to the last question alone', async () => {
    const answers = new Map<string, (state: ConnectionLookState) => void>();
    const { user } = mount(
      {},
      {
        read: async (_plugin, _key, name) =>
          name === 'orders'
            ? { look: {}, revision: 'r1', default: { letters: 'OR', tone: 'teal' } }
            : new Promise((resolve) => {
                answers.set(name, resolve);
              }),
      },
    );
    await sheet();
    const name = screen.getByRole('textbox', { name: 'Name' });
    await user.type(name, 'xy');
    await act(async () => {
      answers.get('ordersxy')?.({
        look: {},
        revision: 'r1',
        default: { letters: 'XY', tone: 'teal' },
      });
      answers.get('ordersx')?.({
        look: {},
        revision: 'r1',
        default: { letters: 'OX', tone: 'teal' },
      });
      await Promise.resolve();
    });
    expect(drawn()).toEqual(all('XY teal'));
  });

  it('sends the name alone where nothing else was changed, and an empty one where the connection has its own back', async () => {
    const { user, save, onClose } = mount({ tone: 'green' });
    await sheet();
    const name = screen.getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Payments');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(save).toHaveBeenCalledExactlyOnceWith('acme', 'north-1', {
      name: 'Payments',
      was: '',
      revision: 'r1',
    });
  });

  it('keeps the draft and says so where another window changed the look, and the next Save stands over that change', async () => {
    const answers: Array<ConnectionLookState | null> = [
      { look: { tone: 'green' }, revision: 'r2', default: { letters: 'OR', tone: 'teal' } },
      null,
    ];
    const save = vi.fn(async () => Promise.resolve(answers.shift() ?? null));
    const { user, onClose } = mount({}, { save });
    await sheet();
    await user.click(screen.getByRole('radio', { name: 'Pink' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('changed in another window');
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('radio', { name: 'Pink' })).toBeChecked();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(save).toHaveBeenLastCalledWith('acme', 'north-1', {
      look: { tone: 'pink' },
      revision: 'r2',
    });
  });

  it('cannot be left while it saves', async () => {
    let done: (answer: null) => void = () => undefined;
    const save = async () =>
      new Promise<null>((resolve) => {
        done = resolve;
      });
    const { user, onClose } = mount({}, { save });
    const dialog = await sheet();
    await user.click(screen.getByRole('radio', { name: 'Pink' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    // What is on its way is not changed under it.
    expect(screen.getByRole('radio', { name: 'Pink' }).closest('[inert]')).not.toBeNull();
    // It looks like what it is: every control of the form is drawn as one that is unavailable.
    const controls = document.querySelectorAll('[inert] input, [inert] button');
    expect(controls.length).toBeGreaterThan(10);
    for (const control of controls) {
      expect(control, control.outerHTML).toHaveAttribute('aria-disabled', 'true');
    }
    expect(screen.getByRole('button', { name: 'Reset to default' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    for (const name of ['Cancel', 'Close', 'Save']) {
      const button = screen.getByRole('button', { name });
      expect(button).toHaveAttribute('aria-disabled', 'true');
      await user.click(button);
    }

    fireEvent(dialog, new Event('cancel', { cancelable: true }));
    expect(onClose).not.toHaveBeenCalled();
    await act(async () => {
      done(null);
      await Promise.resolve();
    });
    expect(onClose).toHaveBeenCalledOnce();
  });

  describe('an answer that is late or lost', () => {
    const UNKNOWN = 'It is not known whether this was saved.';
    const stands = (over: Partial<ConnectionLookState>): ConnectionLookState => ({
      look: {},
      revision: 'r2',
      default: { letters: 'OR', tone: 'teal' },
      ...over,
    });
    afterEach(() => {
      vi.useRealTimers();
    });

    /** Pink is chosen and saved, and the host does not answer: the time a person waits goes by. */
    async function late() {
      const answers: Array<{
        readonly give: (answer: ConnectionLookState | null) => void;
        readonly fail: (error: Error) => void;
      }> = [];
      const save = vi.fn<ConnectionLooksApi['save']>(
        async () =>
          new Promise((give, fail) => {
            answers.push({ give, fail });
          }),
      );
      const made = mount({}, { save });
      await sheet();
      vi.useFakeTimers();
      fireEvent.click(screen.getByRole('radio', { name: 'Pink' }));
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
      await act(async () => vi.advanceTimersByTimeAsync(4_900));
      expect(screen.getByRole('button', { name: 'Cancel' })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
      await act(async () => vi.advanceTimersByTimeAsync(200));
      expect(screen.getByRole('alert')).toHaveTextContent(UNKNOWN);
      return { ...made, save, answers };
    }

    it('unlocks the sheet, and closes it once the answer says that it was saved', async () => {
      const { onClose, answers } = await late();
      expect(screen.getByRole('button', { name: 'Cancel' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
      expect(screen.getByRole('radio', { name: 'Pink' })).toBeChecked();
      expect(onClose).not.toHaveBeenCalled();
      await act(async () => {
        answers[0].give(null);
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(onClose).toHaveBeenCalledOnce();
    });

    it('keeps what was changed since, and says why where it was refused after all', async () => {
      const first = await late();
      fireEvent.click(screen.getByRole('radio', { name: 'Red' }));
      await act(async () => {
        first.answers[0].give(null);
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(first.onClose).not.toHaveBeenCalled();
      expect(screen.getByRole('radio', { name: 'Red' })).toBeChecked();
      expect(screen.queryByRole('alert')).toBeNull();
      vi.useRealTimers();
      cleanup();

      const second = await late();
      await act(async () => {
        second.answers[0].fail(new Error('disk is full'));
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(screen.getByRole('alert')).toHaveTextContent('The identity was not saved.');
    });

    it('closes nothing when the sheet was left meanwhile', async () => {
      const { onClose, answers } = await late();
      cleanup();
      await act(async () => {
        answers[0].give(null);
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(onClose).not.toHaveBeenCalled();
    });

    /** The first answer is lost, and what the host has at the next save is `now`. */
    async function lost(now: ConnectionLookState, between?: string) {
      const save = vi
        .fn<ConnectionLooksApi['save']>()
        .mockRejectedValueOnce(new TypeError('Failed to fetch'))
        .mockResolvedValueOnce(now)
        .mockResolvedValue(null);
      const made = mount({}, { save });
      await sheet();
      await made.user.click(screen.getByRole('radio', { name: 'Pink' }));
      await made.user.click(screen.getByRole('button', { name: 'Save' }));
      expect(await screen.findByRole('alert')).toHaveTextContent(UNKNOWN);
      if (between !== undefined) {
        await made.user.click(screen.getByRole('radio', { name: between }));
      }

      await made.user.click(screen.getByRole('button', { name: 'Save' }));
      return { ...made, save };
    }

    it('takes what the host has for saved where it is what was sent', async () => {
      const { save, onClose } = await lost(stands({ look: { tone: 'pink' } }));
      await waitFor(() => {
        expect(onClose).toHaveBeenCalledOnce();
      });
      expect(save).toHaveBeenCalledTimes(2);
    });

    it('saves what was changed since over its own earlier save, and blames no other window', async () => {
      const { save, onClose } = await lost(stands({ look: { tone: 'pink' } }), 'Red');
      await waitFor(() => {
        expect(onClose).toHaveBeenCalledOnce();
      });
      expect(save).toHaveBeenLastCalledWith('acme', 'north-1', {
        look: { tone: 'red' },
        revision: 'r2',
      });
    });

    it('is told of another window where the host has something else', async () => {
      const { onClose } = await lost(stands({ look: { tone: 'green' } }));
      expect(await screen.findByRole('alert')).toHaveTextContent('changed in another window');
      expect(onClose).not.toHaveBeenCalled();
    });
  });

  it('says that another window renamed it, and the next Save stands over that name', async () => {
    const save = vi
      .fn<ConnectionLooksApi['save']>()
      .mockResolvedValueOnce({
        name: 'Theirs',
        look: {},
        revision: 'r1',
        default: { letters: 'OR', tone: 'teal' },
      })
      .mockResolvedValue(null);
    const { user, onClose } = mount({}, { save });
    await sheet();
    await user.type(screen.getByRole('textbox', { name: 'Name' }), '!');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('changed in another window');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(save).toHaveBeenLastCalledWith('acme', 'north-1', {
      name: 'orders!',
      was: 'Theirs',
      revision: 'r1',
    });
  });

  it('is there while the host has not answered, and can be left', async () => {
    const { user, onClose } = mount({}, { read: async () => new Promise(() => undefined) });
    await screen.findByRole('dialog', { name: 'Edit identity' });
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('counts letters as they are drawn: none for what is not seen, two of a letter that is three in upper case', async () => {
    const { user, save } = mount();
    await sheet();
    const letters = screen.getByRole('textbox', { name: 'Letters' });
    await user.click(letters);
    await user.paste('\u200ba\u200b');
    expect(drawn()).toEqual(all('A teal'));
    await user.clear(letters);
    await user.paste('\ufb03');
    expect(drawn()).toEqual(all('FF teal'));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(save).toHaveBeenCalledWith('acme', 'north-1', {
      look: { letters: 'FF' },
      revision: 'r1',
    });
  });

  it('stays open with what was chosen and says why when the host refuses', async () => {
    const { user, onClose } = mount(
      {},
      { save: async () => Promise.reject(new Error('disk is full')) },
    );
    await sheet();
    await user.click(screen.getByRole('radio', { name: 'Pink' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('The identity was not saved.');
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('radio', { name: 'Pink' })).toBeChecked();
    expect(screen.getByRole('button', { name: 'Save' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('says that the connection is not listed any more where it was removed meanwhile, and keeps what was chosen', async () => {
    const gone = {
      type: ErrorTypes.CONNECTION_NOT_FOUND,
      title: 'Connection not found',
      status: 404,
      detail: "Connection 'north-1' not found for plugin 'acme'.",
    };
    const { user, onClose } = mount(
      {},
      { save: async () => Promise.reject(new Error(JSON.stringify(gone))) },
    );
    await sheet();
    await user.click(screen.getByRole('radio', { name: 'Pink' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('This connection is not in the list any more.');
    expect(alert).not.toHaveTextContent('north-1');
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.getByRole('radio', { name: 'Pink' })).toBeChecked();
  });

  it('stores a glyph, and nothing at all after a reset', async () => {
    const { user, save, onClose } = mount({ letters: 'ZZ', tone: 'red' });
    await sheet();
    expect(drawn()).toEqual(all('ZZ red'));
    await user.click(screen.getByRole('radio', { name: 'Glyph' }));
    await user.click(screen.getByRole('radio', { name: /^rocket$/iu }));
    expect(drawn()).toEqual(all('rocket red'));
    await user.click(screen.getByRole('button', { name: 'Reset to default' }));
    expect(drawn()).toEqual(all('OR teal'));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(save).toHaveBeenCalledExactlyOnceWith('acme', 'north-1', { look: {}, revision: 'r1' });
  });

  it('says why when what is stored cannot be read', async () => {
    mount({}, { read: async () => Promise.reject(new Error('')) });
    expect(await screen.findByRole('alert')).toHaveTextContent('The identity could not be read.');
  });
});

/** jsdom decodes and draws no picture: every one has a size and something in it here. */
function picturesWork() {
  beforeEach(() => {
    vi.spyOn(HTMLImageElement.prototype, 'naturalWidth', 'get').mockReturnValue(16);
    vi.spyOn(HTMLImageElement.prototype, 'naturalHeight', 'get').mockReturnValue(16);
    HTMLImageElement.prototype.decode = async () => Promise.resolve();
    // Every picture has something in it.
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
      drawImage: () => undefined,
      getImageData: () => ({ data: new Uint8ClampedArray(4).fill(255) }),
    } as unknown as null);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    Reflect.deleteProperty(HTMLImageElement.prototype, 'decode');
  });
}

describe('what a hand does on while it saves', () => {
  picturesWork();

  /** Pink is chosen on what is stored, `before` is done, and Save is pressed. The answer comes with `answer`. */
  async function saving(look: ConnectionLook, src: string | undefined, before: () => void) {
    let done: (now: null) => void = () => undefined;
    const save = vi.fn<ConnectionLooksApi['save']>(
      async () =>
        new Promise((resolve) => {
          done = resolve;
        }),
    );
    const world = mount(look, { save }, src);
    await sheet();
    await world.user.click(screen.getByRole('radio', { name: 'Pink' }));
    before();
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(save).toHaveBeenCalledOnce();
    });
    const answer = async () =>
      act(async () => {
        done(null);
        await new Promise((resolve) => {
          setTimeout(resolve, 0);
        });
      });
    return { ...world, answer };
  }

  it('does not keep the sheet open: a picture that is still dragged', async () => {
    Object.assign(HTMLElement.prototype, { setPointerCapture: () => undefined });
    const square = () => screen.getByRole('button', { name: 'Move the picture', hidden: true });
    const { answer, onClose } = await saving({ asset: 'c'.repeat(64) }, '/_visuals/c.png', () => {
      fireEvent.pointerDown(square(), { button: 0, pointerId: 1, clientX: 50, clientY: 50 });
    });
    fireEvent.pointerMove(square(), { pointerId: 1, clientX: 90, clientY: 70 });
    await answer();

    expect(onClose).toHaveBeenCalledOnce();
    Reflect.deleteProperty(HTMLElement.prototype, 'setPointerCapture');
  });

  it('does not keep the sheet open: a file chosen in a dialog that was open', async () => {
    const { answer, onClose, put } = await saving({ icon: 'rocket' }, undefined, () => undefined);
    fireEvent.change(document.querySelector('input[type="file"]')!, {
      target: { files: [new File(['<svg/>'], 'own.svg')] },
    });
    await answer();

    expect(onClose).toHaveBeenCalledOnce();
    expect(put).not.toHaveBeenCalled();
  });
});

describe('an SVG that is still added', () => {
  const SVG = { id: 'b'.repeat(64), src: '/_visuals/b.svg' };
  const file = (name = 'own.svg') => new File(['<svg/>'], name, { type: 'image/svg+xml' });
  /** The editor on Glyph, with an SVG chosen that the host has not answered for. */
  async function adding() {
    const answers: Array<{
      readonly end: (value: typeof SVG) => void;
      readonly fail: (error: unknown) => void;
    }> = [];
    const put = vi.fn(
      async () =>
        new Promise<typeof SVG>((end, fail) => {
          answers.push({ end, fail });
        }),
    );
    const world = mount({}, { put });
    await sheet();
    await world.user.click(screen.getByRole('radio', { name: 'Glyph' }));
    const choose = async (one = file()) => {
      const before = answers.length;
      const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
      fireEvent.change(input, { target: { files: [one] } });
      await waitFor(() => {
        expect(answers).toHaveLength(before + 1);
      });
    };

    await choose();
    return { ...world, answers, choose };
  }

  const settle = async (run: () => void) =>
    act(async () => {
      run();
      await new Promise((done) => {
        setTimeout(done, 0);
      });
    });
  const saveButton = () => screen.getByRole('button', { name: 'Save' });

  picturesWork();

  it('is waited for: Save says so, sends nothing without it, and then sends it', async () => {
    const { user, answers, save, onClose } = await adding();
    await user.type(screen.getByRole('textbox', { name: 'Name' }), '-2');
    expect(saveButton()).toHaveAttribute('aria-disabled', 'true');
    expect(saveButton()).toHaveAccessibleDescription('The SVG is being added');
    await user.click(saveButton());
    expect(save).not.toHaveBeenCalled();

    await settle(() => {
      answers[0].end(SVG);
    });
    await user.click(saveButton());
    await settle(() => {
      answers[1].end(SVG);
    });
    await waitFor(() => {
      expect(onClose).toHaveBeenCalledOnce();
    });
    expect(save).toHaveBeenCalledExactlyOnceWith('acme', 'north-1', {
      name: 'orders-2',
      was: '',
      look: { asset: SVG.id, mask: true },
      revision: 'r1',
    });
  });

  it('says why it was not added, and gives Save back', async () => {
    const { user, answers } = await adding();
    await user.type(screen.getByRole('textbox', { name: 'Name' }), '-2');
    await settle(() => {
      answers[0].fail(new Error('This is no SVG.'));
    });

    expect(screen.getByRole('alert')).toHaveTextContent('The SVG could not be added.');
    expect(saveButton()).not.toHaveAttribute('aria-disabled');
  });

  it('can be left', async () => {
    const { user, onClose } = await adding();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));

    expect(onClose).toHaveBeenCalledOnce();
  });

  it('says in the sheet that it is being added', async () => {
    const { answers } = await adding();
    expect(screen.getByText('Adding the SVG…')).toHaveAttribute('role', 'status');
    await settle(() => {
      answers[0].end(SVG);
    });
    expect(screen.queryByText('Adding the SVG…')).toBeNull();
  });

  it('gives way to a file that was chosen after it, also one that is refused', async () => {
    const { answers } = await adding();
    fireEvent.change(document.querySelector('input[type="file"]')!, {
      target: { files: [new File([new Uint8Array(300 * 1024)], 'large.svg')] },
    });
    expect(screen.getByRole('alert')).toHaveTextContent('The SVG is larger than 256 KB.');
    await settle(() => {
      answers[0].end(SVG);
    });

    expect(screen.queryByRole('radio', { name: 'Your SVG' })).toBeNull();
    expect(screen.getByRole('alert')).toHaveTextContent('The SVG is larger than 256 KB.');
  });

  it('takes no newer choice away, whether it is added late or fails late', async () => {
    const { user, answers, choose } = await adding();
    await user.click(screen.getByRole('radio', { name: 'Letters' }));
    await user.type(screen.getByRole('textbox', { name: 'Letters' }), 'px');
    expect(saveButton()).not.toHaveAttribute('aria-disabled');
    await settle(() => {
      answers[0].end(SVG);
    });
    expect(drawn()).toEqual(all('PX teal'));

    await user.click(screen.getByRole('radio', { name: 'Glyph' }));
    await choose(file('first.svg'));
    await choose(file('second.svg'));
    await settle(() => {
      answers[1].fail(new Error('This is no SVG.'));
    });
    expect(screen.queryByRole('alert')).toBeNull();
    expect(saveButton()).toHaveAttribute('aria-disabled', 'true');
    await settle(() => {
      answers[2].end(SVG);
    });
    expect(saveButton()).not.toHaveAttribute('aria-disabled');
  });
});

describe('where the editor is drawn', () => {
  function open(...listed: ReadonlyArray<ReturnType<typeof connection>>) {
    const store = connectionStore(listed);
    const saves: Array<(answer: null) => void> = [];
    const edits = createIdentityEdits({
      read: async () =>
        Promise.resolve({ look: {}, revision: 'r1', default: { letters: 'OR', tone: 'teal' } }),
      save: async () =>
        new Promise((resolve) => {
          saves.push(resolve);
        }),
      put: async () => Promise.reject(new Error('unused')),
      offerTone: async () => Promise.resolve(),
    });
    render(
      <ThemeProvider themeId="void">
        <IdentityEditing edits={edits} connections={store} />
      </ThemeProvider>,
    );
    return { store, edits, saves, user: userEvent.setup() };
  }

  it('keeps what was typed while the list is without the connection for a while', async () => {
    const orders = connection('acme', 'north-1', 'orders');
    const { store, edits, user } = open(orders);
    expect(screen.queryByRole('dialog')).toBeNull();
    act(() => {
      edits.open('acme', 'north-1');
    });
    await user.click(await screen.findByRole('radio', { name: 'Pink' }));
    act(() => {
      store.set({ connections: [] });
    });
    act(() => {
      store.set({ connections: [orders] });
    });
    expect(screen.getByRole('radio', { name: 'Pink' })).toBeChecked();
  });

  it('is not kept for a connection that is not listed', () => {
    const { store, edits } = open();
    act(() => {
      edits.open('acme', 'north-1');
    });
    expect(edits.getSnapshot()).toBeNull();
    act(() => {
      store.set({ connections: [connection('acme', 'north-1', 'orders')] });
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('stays for another connection when the one before it was saved late', async () => {
    const { edits, saves, user } = open(
      connection('acme', 'north-1', 'orders'),
      connection('acme', 'south-1', 'billing'),
    );
    act(() => {
      edits.open('acme', 'north-1');
    });
    await user.click(await screen.findByRole('radio', { name: 'Pink' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    act(() => {
      edits.open('acme', 'south-1');
    });
    await user.click(await screen.findByRole('radio', { name: 'Purple' }));
    await act(async () => {
      saves[0]?.(null);
      await Promise.resolve();
    });
    expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('billing');
    expect(screen.getByRole('radio', { name: 'Purple' })).toBeChecked();
  });
});
