import { act, cleanup, fireEvent, render, within } from '@testing-library/react';
import { createPortal } from 'react-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { WindowControls } from './WindowControls';

const close = vi.hoisted(() => vi.fn(async () => Promise.resolve()));
vi.mock('@omniviewdev/runtime/runtime', () => ({
  Window: { IsMaximised: async () => Promise.resolve(false), Close: close },
}));

// jsdom has no top layer: this stands in for it as the browser keeps it. A dialog is modal from `showModal` until it is closed or leaves the document.
const modal = new Set<Element>();
const open = (dialog: HTMLDialogElement) => {
  dialog.setAttribute('open', '');
  modal.add(dialog);
};
const shut = (dialog: HTMLDialogElement) => {
  dialog.removeAttribute('open');
  modal.delete(dialog);
};

beforeEach(() => {
  const matches = Element.prototype.matches;
  vi.spyOn(Element.prototype, 'matches').mockImplementation(function match(
    this: Element,
    selector,
  ) {
    return selector === ':modal'
      ? modal.has(this) && this.isConnected
      : matches.call(this, selector);
  });
});
afterEach(() => {
  cleanup();
  modal.clear();
  document.querySelectorAll('dialog').forEach((dialog) => {
    dialog.remove();
  });
  vi.restoreAllMocks();
});

/** A dialog that is in the document, and not open. */
const dialog = (name: string, inside: Element = document.body): HTMLDialogElement => {
  const made = document.createElement('dialog');
  made.id = name;
  inside.append(made);
  return made;
};
/** The dialogs that hold the buttons, by name. */
const held = () =>
  [...document.querySelectorAll('[data-shell-part="windowControls"][data-over]')].map(
    (group) => group.closest('dialog')?.id,
  );
type Two = { readonly lower: HTMLDialogElement; readonly upper: HTMLDialogElement };

describe('the caption buttons over what lies over the window', () => {
  // How a dialog goes: `close` leaves it in the document, and React takes the element out with its attribute on.
  it.each<
    readonly [string, (two: Two) => void, ReadonlyArray<(two: Two) => void>, readonly string[]]
  >([
    ['nothing is open', () => undefined, [], []],
    [
      'one opens',
      ({ lower }) => {
        open(lower);
      },
      [],
      ['lower'],
    ],
    [
      'one is closed',
      ({ lower }) => {
        open(lower);
      },
      [
        ({ lower }) => {
          shut(lower);
        },
      ],
      [],
    ],
    [
      'one is taken out',
      ({ lower }) => {
        open(lower);
      },
      [
        ({ lower }) => {
          lower.remove();
        },
      ],
      [],
    ],
    [
      'a second opens over the first',
      ({ lower }) => {
        open(lower);
      },
      [
        ({ upper }) => {
          open(upper);
        },
      ],
      ['upper'],
    ],
    [
      'the upper is closed',
      ({ lower, upper }) => {
        [lower, upper].forEach(open);
      },
      [
        ({ upper }) => {
          shut(upper);
        },
      ],
      ['lower'],
    ],
    [
      'the upper is taken out',
      ({ lower, upper }) => {
        [lower, upper].forEach(open);
      },
      [
        ({ upper }) => {
          upper.remove();
        },
      ],
      ['lower'],
    ],
    [
      'the lower is taken out first',
      ({ lower, upper }) => {
        [lower, upper].forEach(open);
      },
      [
        ({ lower }) => {
          lower.remove();
        },
      ],
      ['upper'],
    ],
    [
      'the lower is taken out first, and then the upper',
      ({ lower, upper }) => {
        [lower, upper].forEach(open);
      },
      [
        ({ lower }) => {
          lower.remove();
        },
        ({ upper }) => {
          upper.remove();
        },
      ],
      [],
    ],
    [
      'both are taken out at once',
      ({ lower, upper }) => {
        [lower, upper].forEach(open);
      },
      [
        ({ lower, upper }) => {
          lower.remove();
          upper.remove();
        },
      ],
      [],
    ],
    [
      'the one that stands first in the document opened last',
      ({ lower, upper }) => {
        [upper, lower].forEach(open);
      },
      [],
      ['lower'],
    ],
    [
      'a tab closes both and opens them again in one step',
      ({ lower, upper }) => {
        [lower, upper].forEach(open);
      },
      [
        ({ lower, upper }) => {
          [upper, lower].forEach(shut);
          [lower, upper].forEach(open);
        },
      ],
      ['upper'],
    ],
    [
      'one that is no modal is drawn',
      ({ lower }) => {
        lower.setAttribute('open', '');
      },
      [],
      [],
    ],
  ])('%s', async (_what, before, steps, expected) => {
    render(<WindowControls />);
    const two = { lower: dialog('lower'), upper: dialog('upper') };
    await act(async () => {
      before(two);
      await Promise.resolve();
    });
    for (const step of steps) {
      await act(async () => {
        step(two);
        await Promise.resolve();
      });
    }

    expect(held()).toEqual(expected);
  });

  it('goes with the page that holds the dialog, as a plugin’s does', async () => {
    render(<WindowControls />);
    const page = document.createElement('div');
    document.body.append(page);
    const lower = dialog('lower');
    await act(async () => {
      open(lower);
      open(dialog('plugin', page));
      await Promise.resolve();
    });
    expect(held()).toEqual(['plugin']);
    await act(async () => {
      page.remove();
      await Promise.resolve();
    });
    expect(held()).toEqual(['lower']);
  });

  it('is there for one that was open before the buttons were', async () => {
    open(dialog('early'));
    render(<WindowControls />);
    await act(async () => Promise.resolve());
    expect(held()).toEqual(['early']);
  });

  it('is there again for the lower one when React takes the upper one out', async () => {
    const host = document.body;
    const Window = ({ asks }: { readonly asks: boolean }) => (
      <>
        <WindowControls />
        {createPortal(<dialog id="sheet" />, host)}
        {asks ? createPortal(<dialog id="question" />, host) : null}
      </>
    );
    const { rerender } = render(<Window asks />);
    const find = (id: string) => document.querySelector<HTMLDialogElement>(`#${id}`)!;
    await act(async () => {
      open(find('sheet'));
      open(find('question'));
      await Promise.resolve();
    });
    expect(held()).toEqual(['question']);
    rerender(<Window asks={false} />);
    await act(async () => Promise.resolve());
    expect(held()).toEqual(['sheet']);
  });

  it('does what it says on a press, and leaves the focus in the field of the dialog', async () => {
    render(<WindowControls />);
    const search = dialog('search');
    const field = document.createElement('input');
    search.append(field);
    await act(async () => {
      open(search);
      await Promise.resolve();
    });
    // What the browser does with the focus on a press, it does unless the press is taken.
    for (const button of search.querySelectorAll('button')) {
      expect(fireEvent.mouseDown(button)).toBe(false);
    }

    fireEvent.click(within(search).getByRole('button', { name: 'Close' }));
    expect(close).toHaveBeenCalledOnce();
  });
});
