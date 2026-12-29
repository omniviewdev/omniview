import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { createEvent, fireEvent, render, screen, within } from '@testing-library/react';
import type { ComponentType } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { bulletsOf } from '../FormControl/maskedText';
import { Field } from '../Field';
import { SecretInput, type SecretInputProps } from './SecretInput';
import * as examples from './SecretInput.examples';

// What a secret looks like to the tests: a string nothing else on the page says, searched for in every attribute, every text and every
// accessible name the part makes. The typed text may be in ONE place, the `value` of the input that holds it.
const SENTINEL = 'sk-live-7f3a9c2e41-SENTINEL';
const noop = () => undefined;

type Common = Partial<Omit<SecretInputProps, 'multiline' | 'rows' | 'maxBytes'>>;
type Several = {
  readonly multiline?: boolean | undefined;
  readonly rows?: number | undefined;
  readonly maxBytes?: number | undefined;
};

/** A secret of one line, or of several with `multiline`: the props of a field of one line have no rows and no limit, so each kind is written out. */
const secret = ({ multiline, rows, maxBytes, ...props }: Common & Several = {}) =>
  multiline === true ? (
    <SecretInput
      label="API token"
      presence="unset"
      changed={false}
      onValueChange={noop}
      {...props}
      multiline
      rows={rows}
      maxBytes={maxBytes}
    />
  ) : (
    <SecretInput
      label="API token"
      presence="unset"
      changed={false}
      onValueChange={noop}
      {...props}
    />
  );
const box = () =>
  screen.getByLabelText<HTMLInputElement>('API token', { selector: 'input, textarea' });
const replace = () => screen.getByRole('button', { name: 'Replace API token' });
const cancel = () => screen.getByRole('button', { name: 'Cancel replacing API token' });
const eye = () => screen.getByRole('button', { name: 'Show API token' });
const type = (text: string) => fireEvent.change(box(), { target: { value: text } });

/** What describes `element`, as assistive technology reads it: the text of every element its `aria-describedby` names, in order. */
const description = (element: HTMLElement) =>
  (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .filter((id) => id !== '')
    .map((id) => element.ownerDocument.getElementById(id)?.textContent ?? '')
    .join(' ');

/** Every place the page says something that is not the `value` property of an input: attributes, text, and the title of every element. */
function everywhere(root: ParentNode = document.body): string[] {
  const found: string[] = [];
  const walk = (node: Element) => {
    for (const attribute of node.attributes) {
      found.push(`${node.tagName}[${attribute.name}]=${attribute.value}`);
    }

    for (const child of node.childNodes) {
      if (child.nodeType === 3) {
        found.push(`#text=${child.textContent ?? ''}`);
      } else if (child.nodeType === 1) {
        walk(child as Element);
      }
    }
  };

  for (const element of Array.from(root.children)) {
    walk(element);
  }

  return found;
}

const leaks = () => everywhere().filter((place) => place.includes(SENTINEL));

describe('SecretInput', () => {
  describe('not set', () => {
    it('is an empty password field that says "Not set", and has no stored value to replace', () => {
      const { container } = render(secret());
      const control = box();
      expect(control.tagName).toBe('INPUT');
      expect(control.type).toBe('password');
      expect(control.value).toBe('');
      expect(control.getAttribute('placeholder')).toBe('Not set');
      expect(control.readOnly).toBe(false);
      expect(screen.queryByRole('button', { name: /^Replace/ })).toBeNull();
      expect(container.firstElementChild?.getAttribute('data-ov-state')).toBe('unset');
    });

    it('offers to show what is typed, and says it cannot yet: there is nothing typed to show', () => {
      render(secret());
      expect(eye().getAttribute('aria-disabled')).toBe('true');
      expect(description(eye())).toBe('Type a value first.');
      expect(eye().getAttribute('aria-pressed')).toBe('false');
    });
  });

  describe('set', () => {
    it('shows that a secret is saved and never what it is: an empty, read-only field that says "Saved · hidden"', () => {
      const { container } = render(secret({ presence: 'set' }));
      const control = box();
      expect(control.type).toBe('password');
      expect(control.value).toBe('');
      expect(control.getAttribute('placeholder')).toBe('Saved · hidden');
      expect(control.readOnly).toBe(true);
      expect(control.hasAttribute('value')).toBe(false);
      expect(container.firstElementChild?.getAttribute('data-ov-state')).toBe('locked');
    });

    it('has no way to show it: there is no reveal at all for a secret that is only stored', () => {
      render(secret({ presence: 'set' }));
      expect(screen.queryByRole('button', { name: /show|reveal|hide|eye/i })).toBeNull();
      expect(screen.getAllByRole('button')).toHaveLength(1);
      expect(replace().getAttribute('type')).toBe('button');
      expect(document.body.querySelector('svg[data-ov-glyph^="eye"]')).toBeNull();
    });

    it('cannot be given the stored value: there is no prop for it, and the field never takes one', () => {
      const props: SecretInputProps = {
        label: 'API token',
        presence: 'set',
        changed: false,
        onValueChange: noop,
        // @ts-expect-error a secret has no `value`: the part never receives what is stored
        value: SENTINEL,
      };
      render(<SecretInput {...props} />);
      expect(box().value).toBe('');
      expect(leaks()).toEqual([]);
    });

    it('does not type, and does not commit what it does not hold', () => {
      const onValueChange = vi.fn();
      const onCommit = vi.fn();
      render(secret({ presence: 'set', onValueChange, onCommit }));
      type(SENTINEL);
      fireEvent.keyDown(box(), { key: 'Enter' });
      expect(onValueChange).not.toHaveBeenCalled();
      expect(onCommit).not.toHaveBeenCalled();
    });
  });

  describe('Replace', () => {
    it('opens an empty field for the new value, puts the focus in it, and offers to cancel', () => {
      const onValueChange = vi.fn();
      const { container } = render(secret({ presence: 'set', onValueChange }));
      fireEvent.click(replace());
      expect(box().readOnly).toBe(false);
      expect(box().value).toBe('');
      expect(document.activeElement).toBe(box());
      expect(container.firstElementChild?.getAttribute('data-ov-state')).toBe('replacing');
      expect(cancel()).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Replace API token' })).toBeNull();
      expect(onValueChange).not.toHaveBeenCalled();
    });

    it('still says "Saved · hidden" while nothing is typed: the stored secret is still there until it is replaced', () => {
      render(secret({ presence: 'set' }));
      fireEvent.click(replace());
      expect(box().getAttribute('placeholder')).toBe('Saved · hidden');
    });

    it('offers to show only what is typed, from the moment the field is open', () => {
      render(secret({ presence: 'set' }));
      fireEvent.click(replace());
      expect(eye().getAttribute('aria-disabled')).toBe('true');
      type(SENTINEL);
      expect(eye().hasAttribute('aria-disabled')).toBe(false);
    });

    it('takes the new field back when it is cancelled, with the focus on Replace', () => {
      const onRevert = vi.fn();
      const { container } = render(secret({ presence: 'set', onRevert }));
      fireEvent.click(replace());
      fireEvent.click(cancel());
      expect(box().readOnly).toBe(true);
      expect(container.firstElementChild?.getAttribute('data-ov-state')).toBe('locked');
      expect(document.activeElement).toBe(replace());
      // Nothing was typed, so there is nothing for the model to put back.
      expect(onRevert).not.toHaveBeenCalled();
    });
  });

  describe('typing and pasting', () => {
    it('reports what is typed, at once and whole, and the markup never holds it', () => {
      const onValueChange = vi.fn();
      render(secret({ onValueChange }));
      type(SENTINEL);
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith(SENTINEL);
      expect(box().value).toBe(SENTINEL);
      expect(box().hasAttribute('value')).toBe(false);
      expect(leaks()).toEqual([]);
      expect(document.body.innerHTML).not.toContain(SENTINEL);
    });

    it('is uncontrolled: the part is given no value and a rerender never puts one back or takes the typed one away', () => {
      const { rerender } = render(secret({ changed: false }));
      type(SENTINEL);
      for (const changed of [true, true, true]) {
        rerender(secret({ changed }));
        expect(box().value).toBe(SENTINEL);
      }

      expect(leaks()).toEqual([]);
    });

    it('lets a secret be pasted, which is how most of them arrive: nothing in the part stops a paste', () => {
      const onValueChange = vi.fn();
      render(secret({ onValueChange }));
      const paste = createEvent.paste(box(), { clipboardData: { getData: () => SENTINEL } });
      fireEvent(box(), paste);
      expect(paste.defaultPrevented).toBe(false);
      // The browser then inserts the text, which is an input event like any other.
      type(SENTINEL);
      expect(onValueChange).toHaveBeenLastCalledWith(SENTINEL);
    });

    it('does not let the browser keep it for later: no autofill, no suggestions, no spelling, no capitals', () => {
      render(secret());
      expect(box().getAttribute('autocomplete')).toBe('new-password');
      expect(box().getAttribute('autocapitalize')).toBe('off');
      expect(box().getAttribute('autocorrect')).toBe('off');
      expect(box().getAttribute('spellcheck')).toBe('false');
    });

    it("is drawn in the code face, like the mock's", () => {
      render(secret());
      expect(box().getAttribute('data-ov-mono')).toBe('true');
    });
  });

  describe('Show (what is typed, and only that)', () => {
    it('turns the typed text into text and back, under one name, and says which it is', () => {
      render(secret());
      type(SENTINEL);
      expect(eye().getAttribute('aria-pressed')).toBe('false');
      fireEvent.click(eye());
      expect(box().type).toBe('text');
      expect(box().value).toBe(SENTINEL);
      expect(
        screen.getByRole('button', { name: 'Show API token' }).getAttribute('aria-pressed'),
      ).toBe('true');
      fireEvent.click(eye());
      expect(box().type).toBe('password');
      expect(box().value).toBe(SENTINEL);
    });

    it('draws the eye and the struck eye, which are decorative', () => {
      render(secret());
      type(SENTINEL);
      expect(eye().querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('eye');
      fireEvent.click(eye());
      expect(eye().querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('eye-off');
      expect(eye().querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
    });

    it('keeps the focus in the field when it is pressed with the pointer, so nothing is committed by looking', () => {
      const onBlur = vi.fn();
      render(secret({ onBlur }));
      type(SENTINEL);
      const press = createEvent.mouseDown(eye());
      fireEvent(eye(), press);
      expect(press.defaultPrevented).toBe(true);
      expect(onBlur).not.toHaveBeenCalled();
    });
  });

  describe('being told to let go (the model says `changed` is false: reverted, applied, hidden, gone)', () => {
    it('empties the field in the DOM, covers it again and closes the field it opened', () => {
      const { container, rerender } = render(secret({ presence: 'set', changed: false }));
      fireEvent.click(replace());
      type(SENTINEL);
      rerender(secret({ presence: 'set', changed: true }));
      fireEvent.click(eye());
      expect(box().value).toBe(SENTINEL);
      expect(box().type).toBe('text');
      rerender(secret({ presence: 'set', changed: false }));
      expect(box().value).toBe('');
      expect(box().type).toBe('password');
      expect(box().readOnly).toBe(true);
      expect(container.firstElementChild?.getAttribute('data-ov-state')).toBe('locked');
      expect(screen.queryByRole('button', { name: /show/i })).toBeNull();
      expect(leaks()).toEqual([]);
      expect(document.body.innerHTML).not.toContain(SENTINEL);
    });

    it('empties a field that was never saved, and says "Not set" again', () => {
      const { rerender } = render(secret({ presence: 'unset', changed: false }));
      type(SENTINEL);
      rerender(secret({ presence: 'unset', changed: true }));
      rerender(secret({ presence: 'unset', changed: false }));
      expect(box().value).toBe('');
      expect(box().getAttribute('placeholder')).toBe('Not set');
    });

    it('says "Saved · hidden" once the host has taken the secret: the field is closed and empty, whatever it held', () => {
      const { rerender } = render(secret({ presence: 'unset', changed: false }));
      type(SENTINEL);
      rerender(secret({ presence: 'unset', changed: true }));
      rerender(secret({ presence: 'set', changed: false }));
      expect(box().value).toBe('');
      expect(box().readOnly).toBe(true);
      expect(box().getAttribute('placeholder')).toBe('Saved · hidden');
      expect(leaks()).toEqual([]);
    });

    it('keeps what is typed through everything else the model does: a rejection of the host leaves `changed` true and the text where it is', () => {
      const { rerender } = render(secret({ presence: 'set', changed: false }));
      fireEvent.click(replace());
      type(SENTINEL);
      for (let render = 0; render < 5; render += 1) {
        rerender(secret({ presence: 'set', changed: true, invalid: render % 2 === 0 }));
      }

      expect(box().value).toBe(SENTINEL);
      expect(box().readOnly).toBe(false);
    });

    it('says "Changed" for a secret the model holds that this field no longer shows (the field came back empty)', () => {
      render(secret({ presence: 'set', changed: true }));
      expect(box().value).toBe('');
      expect(box().getAttribute('placeholder')).toBe('Changed');
    });

    it('takes the secret with it when it goes: nothing is left in the document', () => {
      const { unmount } = render(secret());
      type(SENTINEL);
      unmount();
      expect(document.body.innerHTML).not.toContain(SENTINEL);
      expect(document.body.querySelector('input')).toBeNull();
    });
  });

  describe('the keyboard (design S125: a secret commits on Enter or blur; Escape puts the applied value back)', () => {
    it('commits on a plain Enter, and not on one that confirms a composition', () => {
      const onCommit = vi.fn();
      render(secret({ onCommit }));
      type(SENTINEL);
      fireEvent.keyDown(box(), { key: 'Enter', isComposing: true });
      fireEvent.keyDown(box(), { key: 'Enter', shiftKey: true });
      expect(onCommit).not.toHaveBeenCalled();
      const enter = createEvent.keyDown(box(), { key: 'Enter' });
      fireEvent(box(), enter);
      expect(onCommit).toHaveBeenCalledTimes(1);
      expect(enter.defaultPrevented).toBe(true);
    });

    it('reports that focus left the control, once, and not when it moves to a button of the control', () => {
      const onBlur = vi.fn();
      render(secret({ presence: 'set', onBlur }));
      fireEvent.click(replace());
      type(SENTINEL);
      fireEvent.blur(box(), { relatedTarget: eye() });
      fireEvent.blur(box(), { relatedTarget: cancel() });
      expect(onBlur).not.toHaveBeenCalled();
      fireEvent.blur(box());
      expect(onBlur).toHaveBeenCalledTimes(1);
    });

    it('puts the applied state back on Escape when something is typed: the model is told, the field is emptied, the key goes no further', () => {
      const onRevert = vi.fn();
      const outside = vi.fn();
      render(<div onKeyDown={outside}>{secret({ onRevert, changed: true })}</div>);
      type(SENTINEL);
      const escape = createEvent.keyDown(box(), { key: 'Escape' });
      fireEvent(box(), escape);
      expect(onRevert).toHaveBeenCalledTimes(1);
      expect(escape.defaultPrevented).toBe(true);
      expect(outside).not.toHaveBeenCalled();
      expect(box().value).toBe('');
      expect(leaks()).toEqual([]);
    });

    it('closes the field of a Replace on Escape, and tells the model only when something was typed', () => {
      const onRevert = vi.fn();
      const { rerender } = render(secret({ presence: 'set', onRevert }));
      fireEvent.click(replace());
      fireEvent.keyDown(box(), { key: 'Escape' });
      expect(box().readOnly).toBe(true);
      expect(onRevert).not.toHaveBeenCalled();
      fireEvent.click(replace());
      type(SENTINEL);
      rerender(secret({ presence: 'set', onRevert, changed: true }));
      fireEvent.keyDown(box(), { key: 'Escape' });
      expect(onRevert).toHaveBeenCalledTimes(1);
      expect(box().readOnly).toBe(true);
      expect(box().value).toBe('');
    });

    it('lets Escape through when there is nothing to put back', () => {
      const outside = vi.fn();
      render(<div onKeyDown={outside}>{secret()}</div>);
      fireEvent.keyDown(box(), { key: 'Escape' });
      expect(outside).toHaveBeenCalledTimes(1);
    });

    it('puts a cancelled secret back through the model, empties the field and goes back to Replace', () => {
      const onRevert = vi.fn();
      const { rerender } = render(secret({ presence: 'set', onRevert, changed: false }));
      fireEvent.click(replace());
      type(SENTINEL);
      rerender(secret({ presence: 'set', onRevert, changed: true }));
      fireEvent.click(cancel());
      expect(onRevert).toHaveBeenCalledTimes(1);
      expect(box().value).toBe('');
      expect(replace()).toBeTruthy();
      expect(leaks()).toEqual([]);
    });
  });

  describe('invalid', () => {
    it('is marked invalid for assistive technology, and by the error of its field', () => {
      const { rerender } = render(secret({ invalid: true }));
      expect(box().getAttribute('aria-invalid')).toBe('true');
      rerender(
        <Field
          label="API token"
          message={{ kind: 'error', text: 'Too short. Use at least 8 characters.' }}
        >
          <SecretInput presence="unset" changed onValueChange={noop} />
        </Field>,
      );
      expect(box().getAttribute('aria-invalid')).toBe('true');
      expect(description(box())).toBe('Error: Too short. Use at least 8 characters.');
    });
  });

  describe('unavailable for a reason (design P2, DR1)', () => {
    it('stays focusable, says it is unavailable and why, and offers nothing to do: Replace is unavailable too', () => {
      const onValueChange = vi.fn();
      render(
        secret({
          presence: 'set',
          disabledReason: 'Start the plugin to change this.',
          onValueChange,
        }),
      );
      expect(box().getAttribute('aria-disabled')).toBe('true');
      expect(box().readOnly).toBe(true);
      expect(box().disabled).toBe(false);
      expect(description(box())).toBe('Start the plugin to change this.');
      expect(replace().getAttribute('aria-disabled')).toBe('true');
      fireEvent.click(replace());
      expect(box().readOnly).toBe(true);
      type(SENTINEL);
      expect(onValueChange).not.toHaveBeenCalled();
    });

    it('is told by its field, which prints the reason itself', () => {
      render(
        <Field label="API token" disabledReason="Start the plugin to change this.">
          <SecretInput presence="unset" changed={false} onValueChange={noop} />
        </Field>,
      );
      expect(box().getAttribute('aria-disabled')).toBe('true');
      expect(description(box())).toBe('Start the plugin to change this.');
    });
  });

  describe('read-only (design F-4)', () => {
    it('shows that a secret is set, says it cannot be changed, and offers no way to replace it', () => {
      render(secret({ presence: 'set', readOnly: true }));
      expect(box().readOnly).toBe(true);
      expect(box().hasAttribute('aria-disabled')).toBe(false);
      expect(box().getAttribute('placeholder')).toBe('Saved · hidden');
      expect(screen.queryByRole('button')).toBeNull();
    });
  });

  describe('a name', () => {
    it('is the label of its field, which every button of the part names itself by: nothing is said without it', () => {
      render(
        <Field label="Auth value">
          <SecretInput presence="set" changed={false} onValueChange={noop} />
        </Field>,
      );
      expect(screen.getByLabelText('Auth value', { selector: 'input' }).tagName).toBe('INPUT');
      expect(screen.getByRole('button', { name: 'Replace Auth value' })).toBeTruthy();
      fireEvent.click(screen.getByRole('button', { name: 'Replace Auth value' }));
      expect(screen.getByRole('button', { name: 'Show Auth value' })).toBeTruthy();
      expect(screen.getByRole('button', { name: 'Cancel replacing Auth value' })).toBeTruthy();
    });
  });

  it('passes data attributes to the root and nothing else', () => {
    render(secret({ 'data-testid': 'token' }));
    expect(screen.getByTestId('token').contains(box())).toBe(true);
  });

  it('draws no title and no inline style', () => {
    const { container } = render(secret({ presence: 'set' }));
    fireEvent.click(replace());
    expect(container.querySelector('[title], [style]')).toBeNull();
  });

  it.each([false, true])(
    'leaks nothing, whatever is done to it, in any order (a deterministic walk of 200 steps; multiline %s)',
    (multiline) => {
      const logged = vi.spyOn(console, 'log').mockImplementation(noop);
      const warned = vi.spyOn(console, 'warn').mockImplementation(noop);
      const failed = vi.spyOn(console, 'error').mockImplementation(noop);
      let seed = 7;
      const next = () => {
        seed = (seed * 1103515245 + 12345) % 2147483648;
        return seed;
      };

      let changed = false;
      let presence: 'set' | 'unset' = 'set';
      const lines = multiline ? ({ multiline: true, maxBytes: 100 } as const) : {};
      const { rerender } = render(secret({ presence, changed, ...lines }));
      for (let step = 0; step < 200; step += 1) {
        const operation = next() % 9;
        const press = (name: RegExp) => {
          const target = screen.queryByRole('button', { name });
          if (target !== null) {
            fireEvent.click(target);
          }
        };

        if (operation === 0) {
          press(/^Replace/);
        } else if (operation === 1) {
          if (!box().readOnly) {
            const text = `${SENTINEL}-${step}`;
            if (box().hasAttribute('data-ov-masked')) {
              // A covered field of several lines takes its text from the part: a paste over all of it.
              box().setSelectionRange(0, box().value.length);
              fireEvent(
                box(),
                createEvent.paste(box(), { clipboardData: { getData: () => text } }),
              );
            } else {
              type(text);
            }
          }
        } else if (operation === 2) {
          press(/^Show/);
        } else if (operation === 3) {
          press(/^(?:Cancel|Clear)/);
        } else if (operation === 4) {
          fireEvent.keyDown(box(), { key: 'Escape' });
        } else if (operation === 5) {
          changed = changed || (!box().readOnly && box().value !== '');
        } else if (operation === 6) {
          changed = false;
        } else if (operation === 7) {
          presence = presence === 'set' ? 'unset' : 'set';
        } else {
          fireEvent.keyDown(box(), { key: 'Enter' });
        }

        rerender(secret({ presence, changed, ...lines }));
        expect(
          everywhere().filter((place) => place.includes('sk-live-')),
          `after step ${step}`,
        ).toEqual([]);
        if (multiline && box().hasAttribute('data-ov-masked')) {
          // What the textarea holds while it is covered is all that an assistive technology reads of it.
          expect(box().value, `after step ${step}`).not.toMatch(/[A-Za-z0-9]/);
        }
      }

      for (const spy of [logged, warned, failed]) {
        expect(spy).not.toHaveBeenCalled();
        spy.mockRestore();
      }
    },
  );
});

describe('SecretInput, of several lines', () => {
  const lines = (props: Partial<SecretInputProps> = {}) => secret({ multiline: true, ...props });
  const area = () =>
    screen.getByLabelText<HTMLTextAreaElement>('API token', { selector: 'textarea' });
  const sizeLine = () => document.body.querySelector('[data-ov-part="size"]');
  const KEY = `-----BEGIN PRIVATE KEY-----\n${SENTINEL}\n-----END PRIVATE KEY-----\n`;

  /** A paste of `text` from the clipboard, as the page sees it. */
  const pasted = (text: string) => {
    const event = createEvent.paste(area(), {
      clipboardData: { getData: (kind: string) => (kind === 'text/plain' ? text : '') },
    });
    fireEvent(area(), event);
    return event;
  };

  /** One edit of the engine, as `beforeinput` tells it; the part takes it over, so what the event did is read from the field. */
  const edit = (inputType: string, data?: string) => {
    const event = new InputEvent('beforeinput', {
      inputType,
      ...(data === undefined ? {} : { data }),
      bubbles: true,
      cancelable: true,
    });
    fireEvent(area(), event);
    return event;
  };

  const select = (from: number, to = from) => {
    area().setSelectionRange(from, to);
  };

  /** The text replaced whole: a paste over everything while it is covered, a change of the field while it is shown. */
  const typeAll = (text: string) => {
    if (area().hasAttribute('data-ov-masked')) {
      select(0, area().value.length);
      pasted(text);
    } else {
      fireEvent.change(area(), { target: { value: text } });
    }
  };

  /** What the secret is, read the one way a person can: Show, the textarea's value, Hide. */
  const revealed = () => {
    fireEvent.click(eye());
    const text = area().value;
    fireEvent.click(eye());
    return text;
  };

  describe('the field', () => {
    it('is a textarea that is covered: masked, empty, with the words of a secret that is not set, and nothing the browser would fill, correct or capitalise', () => {
      render(lines());
      const control = area();
      expect(control.tagName).toBe('TEXTAREA');
      expect(control.getAttribute('data-ov-masked')).toBe('true');
      expect(control.value).toBe('');
      expect(control.textContent).toBe('');
      expect(control.hasAttribute('value')).toBe(false);
      expect(control.getAttribute('placeholder')).toBe('Not set');
      expect(control.getAttribute('autocomplete')).toBe('new-password');
      expect(control.getAttribute('autocorrect')).toBe('off');
      expect(control.getAttribute('autocapitalize')).toBe('off');
      expect(control.getAttribute('spellcheck')).toBe('false');
      expect(control.getAttribute('data-ov-mono')).toBe('true');
      expect(control.hasAttribute('name')).toBe(false);
      expect(control.rows).toBe(6);
    });

    it('shows the rows it is given, and has no property for them or for a limit unless it is of several lines', () => {
      render(lines({ rows: 3 }));
      expect(area().rows).toBe(3);
      // @ts-expect-error a secret of one line has no rows
      render(<SecretInput presence="unset" changed={false} onValueChange={noop} rows={3} />);
      // @ts-expect-error a secret of one line has no limit in bytes
      render(<SecretInput presence="unset" changed={false} onValueChange={noop} maxBytes={3} />);
    });

    it('is a field of one line unless it is told otherwise', () => {
      render(secret());
      expect(box().tagName).toBe('INPUT');
      expect(document.body.querySelector('textarea, [data-ov-part="size"]')).toBeNull();
      expect(document.body.querySelector('[data-ov-multiline]')).toBeNull();
    });

    it('cannot be given the stored value: there is no prop for it, and the field never takes one', () => {
      const props: SecretInputProps = {
        label: 'API token',
        multiline: true,
        presence: 'set',
        changed: false,
        onValueChange: noop,
        // @ts-expect-error a secret has no `value`: the part never receives what is stored
        value: SENTINEL,
      };
      render(<SecretInput {...props} />);
      expect(area().value).toBe('');
      expect(leaks()).toEqual([]);
    });
  });

  describe('typing and pasting', () => {
    it('reports a paste exactly: every line, the blank lines and the line break at its end, with nothing trimmed or cut', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      const text = `\n  ${KEY}\n\n`;
      typeAll(text);
      expect(onValueChange).toHaveBeenCalledWith(text);
      expect(revealed()).toBe(text);
    });

    it('turns every line ending of a paste into a line feed, as a textarea holds it, and no other character', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('a\r\nb\rc\u2028\td');
      expect(onValueChange).toHaveBeenLastCalledWith('a\nb\nc\u2028\td');
    });

    it('does not hold the secret in the page while it is covered: the textarea holds a bullet for each unit and the line breaks, which is all an assistive technology or a tool of the system can read', () => {
      render(lines());
      typeAll(KEY);
      expect(area().value).toBe(bulletsOf(KEY));
      expect(area().value).not.toContain(SENTINEL);
      expect(area().value).not.toMatch(/[A-Za-z0-9]/);
      expect(area().value.split('\n')).toHaveLength(KEY.split('\n').length);
      expect(leaks()).toEqual([]);
      expect(document.body.innerHTML).not.toContain(SENTINEL);
      expect(area().textContent).toBe('');
      expect(area().hasAttribute('value')).toBe(false);
    });

    it('puts the secret in the textarea only while it is shown, and takes it out again when it is covered', () => {
      render(lines());
      typeAll(KEY);
      fireEvent.click(eye());
      expect(area().hasAttribute('data-ov-masked')).toBe(false);
      expect(area().value).toBe(KEY);
      expect(leaks()).toEqual([]);
      fireEvent.click(eye());
      expect(area().value).toBe(bulletsOf(KEY));
      expect(document.body.innerHTML).not.toContain(SENTINEL);
    });

    it('covers the text again when the field closes while it is shown: nothing leaves it in the textarea', () => {
      const { rerender } = render(lines());
      typeAll(KEY);
      fireEvent.click(eye());
      expect(area().value).toBe(KEY);
      rerender(lines({ disabledReason: 'Start the plugin to change this.' }));
      expect(area().value).toBe(bulletsOf(KEY));
    });

    it('takes a paste from the clipboard as it is, at the selection, and tells the model: the text is in the field and nowhere else', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      const text = `${KEY}\n\n`;
      const event = createEvent.paste(area(), {
        clipboardData: { getData: (kind: string) => (kind === 'text/plain' ? text : '') },
      });
      fireEvent(area(), event);
      expect(event.defaultPrevented).toBe(true);
      expect(area().value).toBe(bulletsOf(text));
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith(text);
      expect(sizeLine()?.textContent).toBe(
        `5 lines, ${new TextEncoder().encode(text).length.toLocaleString('en-US')} bytes`,
      );
      expect(leaks()).toEqual([]);
      expect(document.body.innerHTML).not.toContain(SENTINEL);
    });

    it('takes no paste into a field that is not open for one: a secret that is only stored', () => {
      const onValueChange = vi.fn();
      render(lines({ presence: 'set', onValueChange }));
      const event = createEvent.paste(area(), { clipboardData: { getData: () => KEY } });
      fireEvent(area(), event);
      expect(area().value).toBe('');
      expect(onValueChange).not.toHaveBeenCalled();
    });

    it('is uncontrolled: a rerender never puts a value back or takes the typed one away', () => {
      const { rerender } = render(lines());
      typeAll(KEY);
      rerender(lines({ invalid: true }));
      expect(revealed()).toBe(KEY);
    });
  });

  describe('editing a covered field (the part does it on its own copy: the engine would put the text in the textarea)', () => {
    it('inserts at the caret, replaces the selection, and puts the caret after what it put', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('abcdef');
      select(3);
      expect(edit('insertText', 'XY').defaultPrevented).toBe(true);
      expect(onValueChange).toHaveBeenLastCalledWith('abcXYdef');
      expect(area().selectionStart).toBe(5);
      select(1, 4);
      edit('insertText', 'Z');
      expect(onValueChange).toHaveBeenLastCalledWith('aZYdef');
      expect(area().value).toBe(bulletsOf('aZYdef'));
    });

    it('makes a line break of Enter and of a paragraph, as a line feed', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('ab');
      select(1);
      edit('insertLineBreak');
      edit('insertParagraph');
      expect(onValueChange).toHaveBeenLastCalledWith('a\n\nb');
      expect(area().value).toBe('•\n\n•');
    });

    it('deletes by a unit, a word and a line, or the selection, as the engine says, and leaves a character of two units whole', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('one two\nthree 😀');
      select(15);
      edit('deleteContentBackward');
      expect(onValueChange).toHaveBeenLastCalledWith('one two\nthree ');
      edit('deleteWordBackward');
      expect(onValueChange).toHaveBeenLastCalledWith('one two\n');
      edit('deleteContentBackward');
      expect(onValueChange).toHaveBeenLastCalledWith('one two');
      select(4);
      edit('deleteSoftLineBackward');
      expect(onValueChange).toHaveBeenLastCalledWith('two');
      select(0, 3);
      edit('deleteContentForward');
      expect(onValueChange).toHaveBeenLastCalledWith('');
      expect(area().value).toBe('');
    });

    it("applies only the keyboard's text and line breaks and the deletions it maps, and refuses every other type of edit: their data comes from the bullets the textarea holds, and would be written into the secret", () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('abcd');
      onValueChange.mockClear();
      select(2);
      const refused = [
        'insertTranspose',
        'insertReplacementText',
        'insertFromDrop',
        'insertFromYank',
        'insertFromPasteAsQuotation',
        'insertFromPaste',
        'insertCompositionText',
        'insertLink',
        'insertOrderedList',
        'insertHorizontalRule',
        'deleteByCut',
        'deleteByDrag',
        'deleteEntireSoftLine',
        'deleteByComposition',
        'formatBold',
        'formatSetBlockTextDirection',
        'historyUndo',
        'historyRedo',
      ];
      for (const type of refused) {
        expect(edit(type, '••').defaultPrevented, type).toBe(true);
      }

      expect(onValueChange).not.toHaveBeenCalled();
      expect(area().value).toBe('••••');
      expect(revealed()).toBe('abcd');
    });

    it('takes nothing from a drop, a cut or a drag, and changes nothing for them', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('abc');
      onValueChange.mockClear();
      for (const type of ['insertFromDrop', 'insertFromYank', 'deleteByCut', 'deleteByDrag']) {
        expect(edit(type, 'zzz').defaultPrevented).toBe(true);
      }

      expect(onValueChange).not.toHaveBeenCalled();
      expect(area().value).toBe('•••');
    });

    it('refuses the text of a command: WebKit reports Control+T as an insertion of the bullets it transposed, which is not typing', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('abcd');
      onValueChange.mockClear();
      select(2);
      fireEvent.keyDown(area(), { key: 't', ctrlKey: true });
      expect(edit('insertText', '••').defaultPrevented).toBe(true);
      fireEvent.keyUp(area(), { key: 't', ctrlKey: true });
      fireEvent.keyDown(area(), { key: 't', metaKey: true });
      edit('insertText', '••');
      fireEvent.keyUp(area(), { key: 't' });
      expect(onValueChange).not.toHaveBeenCalled();
      expect(revealed()).toBe('abcd');
    });

    it('takes the text of a key that is not a command: a plain key, Shift, and AltGr (which sets Ctrl with Alt)', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      fireEvent.keyDown(area(), { key: 'a' });
      edit('insertText', 'a');
      fireEvent.keyUp(area(), { key: 'a' });
      fireEvent.keyDown(area(), { key: 'Q', shiftKey: true });
      edit('insertText', 'Q');
      fireEvent.keyUp(area(), { key: 'Q' });
      fireEvent.keyDown(area(), { key: '€', ctrlKey: true, altKey: true });
      edit('insertText', '€');
      fireEvent.keyUp(area(), { key: '€' });
      expect(revealed()).toBe('aQ€');
    });

    it('takes a text that no key came with: dictation and an input method', () => {
      render(lines());
      edit('insertText', 'dictated');
      expect(revealed()).toBe('dictated');
    });

    it('takes no undo and no redo', () => {
      render(lines());
      typeAll('abc');
      expect(edit('historyUndo').defaultPrevented).toBe(true);
      expect(edit('historyRedo').defaultPrevented).toBe(true);
      expect(area().value).toBe('•••');
    });

    it('goes back to what it holds when an edit comes that no beforeinput told it of, and tells the model nothing', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('abc');
      onValueChange.mockClear();
      fireEvent.change(area(), { target: { value: `•••${SENTINEL}` } });
      expect(area().value).toBe('•••');
      expect(onValueChange).not.toHaveBeenCalled();
      expect(revealed()).toBe('abc');
    });

    it('takes the text of a composition when it ends, and shows bullets again; nothing is told while it is open', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('ab');
      onValueChange.mockClear();
      select(1);
      fireEvent.compositionStart(area());
      // The engine puts the composed text in the textarea while it is open.
      fireEvent.change(area(), { target: { value: '•こ•' } });
      expect(onValueChange).not.toHaveBeenCalled();
      fireEvent.compositionEnd(area(), { data: 'こん' });
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith('aこんb');
      expect(area().value).toBe('••••');
      expect(area().value).not.toContain('こ');
    });

    it('lets a composition that is cancelled leave what was there', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('ab');
      select(2);
      fireEvent.compositionStart(area());
      fireEvent.compositionEnd(area(), { data: '' });
      expect(revealed()).toBe('ab');
    });

    it('edits the text itself while it is shown, and reports it', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('abc');
      fireEvent.click(eye());
      expect(edit('insertText', 'X').defaultPrevented).toBe(false);
      expect(edit('historyUndo').defaultPrevented).toBe(true);
      fireEvent.change(area(), { target: { value: 'abcd' } });
      expect(onValueChange).toHaveBeenLastCalledWith('abcd');
      fireEvent.click(eye());
      expect(area().value).toBe('••••');
    });
  });

  describe('Show', () => {
    it('uncovers what is typed and covers it again, under one name, and exists only for what can be typed', () => {
      render(lines());
      expect(eye().getAttribute('aria-disabled')).toBe('true');
      typeAll(KEY);
      expect(area().getAttribute('data-ov-masked')).toBe('true');
      fireEvent.click(eye());
      expect(area().hasAttribute('data-ov-masked')).toBe(false);
      expect(eye().getAttribute('aria-pressed')).toBe('true');
      fireEvent.click(eye());
      expect(area().getAttribute('data-ov-masked')).toBe('true');
    });

    it('is not offered for a secret that is only stored, which stays covered', () => {
      render(lines({ presence: 'set' }));
      expect(screen.queryByRole('button', { name: /show|reveal|hide/i })).toBeNull();
      expect(area().getAttribute('data-ov-masked')).toBe('true');
      expect(area().readOnly).toBe(true);
    });
  });

  describe('what a masked field gives away', () => {
    const attempt = (kind: 'copy' | 'cut' | 'dragStart') => {
      const event = createEvent[kind](area());
      fireEvent(area(), event);
      return event.defaultPrevented;
    };

    it('cannot be copied from, cut from or dragged out of while it is masked, as a password field cannot', () => {
      render(lines());
      typeAll(KEY);
      expect(attempt('copy')).toBe(true);
      expect(attempt('cut')).toBe(true);
      expect(attempt('dragStart')).toBe(true);
    });

    it('can be, once the person has chosen to show it', () => {
      render(lines());
      typeAll(KEY);
      fireEvent.click(eye());
      expect(attempt('copy')).toBe(false);
      expect(attempt('cut')).toBe(false);
      expect(attempt('dragStart')).toBe(false);
    });
  });

  describe('a paste past the limit (refused whole, never cut)', () => {
    const alertText = () => screen.queryByRole('alert')?.textContent ?? null;

    it('puts in a paste that fits, up to the last byte, and a covered paste that does not is refused: nothing goes in, the model is told nothing, and the words say so', () => {
      const onValueChange = vi.fn();
      render(lines({ maxBytes: 6, onValueChange }));
      typeAll('abcd');
      onValueChange.mockClear();
      select(4);
      const event = pasted('efgh');
      expect(event.defaultPrevented).toBe(true);
      expect(onValueChange).not.toHaveBeenCalled();
      expect(revealed()).toBe('abcd');
      expect(alertText()).toBe(
        'Paste refused: 4 bytes would make 8 of 6 bytes, 2 over. Nothing was pasted.',
      );
      expect(sizeLine()?.textContent).toBe('1 line, 4 of 6 bytes');
      pasted('ef');
      expect(revealed()).toBe('abcdef');
      expect(onValueChange).toHaveBeenLastCalledWith('abcdef');
      expect(alertText()).toBeNull();
    });

    it('counts what the paste replaces, and refuses a paste over all of it that is too big as it refuses one at its end', () => {
      render(lines({ maxBytes: 4 }));
      typeAll('abcd');
      select(0, 4);
      pasted('€');
      expect(revealed()).toBe('€');
      select(0, 3);
      pasted('€€');
      expect(revealed()).toBe('€');
      expect(alertText()).toContain('6 bytes would make 6 of 4 bytes, 2 over');
    });

    it('refuses a paste into a shown field in the same way', () => {
      const onValueChange = vi.fn();
      render(lines({ maxBytes: 5, onValueChange }));
      typeAll('abc');
      fireEvent.click(eye());
      onValueChange.mockClear();
      area().setSelectionRange(3, 3);
      pasted('defg');
      expect(area().value).toBe('abc');
      expect(onValueChange).not.toHaveBeenCalled();
      expect(alertText()).toContain('4 bytes would make 7 of 5 bytes, 2 over');
    });

    it('goes with the next edit, with Clear and with the secret being let go, and is not an error of the field', () => {
      const { rerender } = render(lines({ maxBytes: 3 }));
      typeAll('abc');
      pasted('zzzz');
      expect(alertText()).not.toBeNull();
      expect(area().getAttribute('aria-invalid')).toBeNull();
      edit('deleteContentBackward');
      expect(alertText()).toBeNull();
      select(0, 0);
      pasted('zzzz');
      expect(alertText()).not.toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Clear API token' }));
      expect(alertText()).toBeNull();
      pasted('zzzz');
      rerender(lines({ maxBytes: 3, changed: false }));
      pasted('zzzz');
      expect(alertText()).not.toBeNull();
    });

    it('goes when the limit changes under it, and stays while a refused paste leaves it as it was', () => {
      const { rerender } = render(lines({ maxBytes: 3 }));
      typeAll('abc');
      pasted('zzzz');
      expect(alertText()).not.toBeNull();
      rerender(lines({ maxBytes: 3, invalid: true }));
      expect(alertText()).not.toBeNull();
      rerender(lines({ maxBytes: 10 }));
      expect(alertText()).toBeNull();
      pasted('z'.repeat(11));
      expect(alertText()).not.toBeNull();
      rerender(lines());
      expect(alertText()).toBeNull();
    });

    it('does not let a carriage return at the end of a paste join a line feed already in the secret into one break', () => {
      const onValueChange = vi.fn();
      render(lines({ onValueChange }));
      typeAll('\nb');
      select(0);
      pasted('a\r');
      expect(onValueChange).toHaveBeenLastCalledWith('a\n\nb');
      expect(revealed()).toBe('a\n\nb');
    });

    it('has no limit to refuse for when it is given none', () => {
      render(lines());
      typeAll('x'.repeat(100000));
      expect(alertText()).toBeNull();
      expect(revealed()).toHaveLength(100000);
    });
  });

  describe('the size line (the field is masked: this is how the person sees that a paste landed)', () => {
    it('says the lines and the bytes of what is typed, and counts nothing it is not typed', () => {
      render(lines());
      expect(sizeLine()?.textContent).toBe('0 lines, 0 bytes');
      typeAll('a\nb\n');
      expect(sizeLine()?.textContent).toBe('2 lines, 4 bytes');
      typeAll(KEY);
      expect(sizeLine()?.textContent).toBe(
        `3 lines, ${new TextEncoder().encode(KEY).length.toLocaleString('en-US')} bytes`,
      );
      expect(leaks()).toEqual([]);
    });

    it('says the limit in bytes, and past it says by how much and marks the field invalid, with the text whole', () => {
      render(lines({ maxBytes: 10 }));
      typeAll('abcdefghij');
      expect(sizeLine()?.textContent).toBe('1 line, 10 of 10 bytes');
      expect(area().getAttribute('aria-invalid')).toBeNull();
      // Typing can pass the limit (a paste cannot): the field says by how much.
      select(10);
      edit('insertText', 'k');
      expect(sizeLine()?.textContent).toBe('1 line, 11 of 10 bytes, 1 over');
      expect(sizeLine()?.getAttribute('data-ov-over')).toBe('true');
      expect(area().getAttribute('aria-invalid')).toBe('true');
      expect(revealed()).toBe('abcdefghijk');
    });

    it('describes the field, so that it is read with it', () => {
      render(lines({ maxBytes: 100 }));
      typeAll('abc');
      expect(description(area())).toBe('1 line, 3 of 100 bytes');
    });

    it('is not drawn for a secret that is only stored, and appears with the field that Replace opens', () => {
      render(lines({ presence: 'set' }));
      expect(sizeLine()).toBeNull();
      fireEvent.click(replace());
      expect(sizeLine()?.textContent).toBe('0 lines, 0 bytes');
    });

    it('goes back to nothing when the secret is let go: cancelled, cleared or told that nothing is held', () => {
      const { rerender } = render(lines({ changed: true }));
      typeAll(KEY);
      expect(sizeLine()?.textContent).not.toBe('0 lines, 0 bytes');
      rerender(lines({ changed: false }));
      expect(sizeLine()?.textContent).toBe('0 lines, 0 bytes');
      expect(area().value).toBe('');
    });
  });

  describe('Clear', () => {
    it('is unavailable while nothing is typed, and says so', () => {
      render(lines());
      const clear = screen.getByRole('button', { name: 'Clear API token' });
      expect(clear.getAttribute('aria-disabled')).toBe('true');
      expect(description(clear)).toBe('Type a value first.');
    });

    it('empties what is typed, tells the model it is dropped, covers the field again and keeps the focus in it', () => {
      const onRevert = vi.fn();
      render(lines({ onRevert }));
      typeAll(KEY);
      fireEvent.click(eye());
      fireEvent.click(screen.getByRole('button', { name: 'Clear API token' }));
      expect(area().value).toBe('');
      expect(onRevert).toHaveBeenCalledTimes(1);
      expect(area().getAttribute('data-ov-masked')).toBe('true');
      expect(document.activeElement).toBe(area());
      expect(sizeLine()?.textContent).toBe('0 lines, 0 bytes');
    });

    it('is Cancel for a secret that is saved, and there is no second button', () => {
      render(lines({ presence: 'set' }));
      expect(screen.queryByRole('button', { name: /^Clear/ })).toBeNull();
      fireEvent.click(replace());
      expect(screen.queryByRole('button', { name: /^Clear/ })).toBeNull();
      expect(cancel()).toBeTruthy();
    });
  });

  describe('the keyboard', () => {
    it('leaves a plain Enter to the field, which makes a line break of it, and commits nothing', () => {
      const onCommit = vi.fn();
      render(lines({ onCommit }));
      const enter = createEvent.keyDown(area(), { key: 'Enter' });
      fireEvent(area(), enter);
      expect(enter.defaultPrevented).toBe(false);
      expect(onCommit).not.toHaveBeenCalled();
    });

    it('commits on Ctrl+Enter and on Cmd+Enter, and not on one that confirms a composition or has Shift or Alt', () => {
      const onCommit = vi.fn();
      render(lines({ onCommit }));
      fireEvent.keyDown(area(), { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(area(), { key: 'Enter', metaKey: true });
      expect(onCommit).toHaveBeenCalledTimes(2);
      fireEvent.keyDown(area(), { key: 'Enter', ctrlKey: true, isComposing: true });
      fireEvent.keyDown(area(), { key: 'Enter', ctrlKey: true, shiftKey: true });
      fireEvent.keyDown(area(), { key: 'Enter', metaKey: true, altKey: true });
      expect(onCommit).toHaveBeenCalledTimes(2);
    });

    it('does not commit on Ctrl+Enter in a field of one line, where a plain Enter commits', () => {
      const onCommit = vi.fn();
      render(secret({ onCommit }));
      fireEvent.keyDown(box(), { key: 'Enter', ctrlKey: true });
      expect(onCommit).not.toHaveBeenCalled();
      fireEvent.keyDown(box(), { key: 'Enter' });
      expect(onCommit).toHaveBeenCalledTimes(1);
    });

    it('puts the applied state back on Escape when something is typed: the model is told, the field is emptied, the key goes no further', () => {
      const onRevert = vi.fn();
      const outside = vi.fn();
      render(<div onKeyDown={outside}>{lines({ onRevert })}</div>);
      typeAll(KEY);
      const escape = createEvent.keyDown(area(), { key: 'Escape' });
      fireEvent(area(), escape);
      expect(onRevert).toHaveBeenCalledTimes(1);
      expect(area().value).toBe('');
      expect(escape.defaultPrevented).toBe(true);
      expect(outside).not.toHaveBeenCalled();
    });

    it('lets Escape through when there is nothing to put back, and on a chord', () => {
      const outside = vi.fn();
      const { rerender } = render(<div onKeyDown={outside}>{lines()}</div>);
      fireEvent.keyDown(area(), { key: 'Escape' });
      expect(outside).toHaveBeenCalledTimes(1);
      rerender(<div onKeyDown={outside}>{lines({ changed: true })}</div>);
      fireEvent.keyDown(area(), { key: 'Escape', ctrlKey: true });
      expect(outside).toHaveBeenCalledTimes(2);
    });

    it('reports that focus left the control once, and not when it moves to a button of the control or in a composition', () => {
      const onBlur = vi.fn();
      render(lines({ onBlur }));
      typeAll(KEY);
      fireEvent.blur(area(), { relatedTarget: eye() });
      expect(onBlur).not.toHaveBeenCalled();
      fireEvent.compositionStart(area());
      fireEvent.blur(area());
      expect(onBlur).not.toHaveBeenCalled();
      fireEvent.compositionEnd(area());
      fireEvent.blur(area());
      expect(onBlur).toHaveBeenCalledTimes(1);
    });
  });

  describe('invalid, unavailable and read-only', () => {
    it('is marked invalid for assistive technology, and by the error of its field', () => {
      const { rerender } = render(lines({ invalid: true }));
      expect(area().getAttribute('aria-invalid')).toBe('true');
      rerender(
        <Field label="API token" message={{ kind: 'error', text: 'Not a key.' }}>
          <SecretInput multiline presence="unset" changed={false} onValueChange={noop} />
        </Field>,
      );
      expect(
        screen.getByLabelText('API token', { selector: 'textarea' }).getAttribute('aria-invalid'),
      ).toBe('true');
    });

    it('paints a warning of its field that is only a warning, and lets the error of a text past its limit take the paint', () => {
      const warned = (maxBytes: number) => (
        <Field label="API token" message={{ kind: 'warning', text: 'Looks unusual.' }}>
          <SecretInput
            multiline
            presence="unset"
            changed={false}
            maxBytes={maxBytes}
            onValueChange={noop}
          />
        </Field>
      );
      const { rerender } = render(warned(10));
      const control = () =>
        screen.getByLabelText<HTMLTextAreaElement>('API token', { selector: 'textarea' });
      expect(control().getAttribute('data-ov-validation')).toBe('warning');
      typeAll('abcdefgh');
      expect(control().getAttribute('aria-invalid')).toBeNull();
      rerender(warned(5));
      expect(control().getAttribute('aria-invalid')).toBe('true');
      expect(control().hasAttribute('data-ov-validation')).toBe(false);
    });

    it('stays focusable, says it is unavailable and why, and takes nothing', () => {
      const onValueChange = vi.fn();
      render(
        lines({
          presence: 'set',
          disabledReason: 'Start the plugin to change this.',
          onValueChange,
        }),
      );
      expect(area().getAttribute('aria-disabled')).toBe('true');
      expect(area().readOnly).toBe(true);
      expect(area().tabIndex).not.toBe(-1);
      expect(description(area())).toBe('Start the plugin to change this.');
      fireEvent.change(area(), { target: { value: KEY } });
      expect(onValueChange).not.toHaveBeenCalled();
    });

    it('is read-only with no way to replace it, and no size line', () => {
      render(lines({ readOnly: true }));
      expect(area().readOnly).toBe(true);
      expect(screen.queryAllByRole('button')).toHaveLength(0);
      expect(sizeLine()).toBeNull();
    });
  });
});

describe('the examples of SecretInput', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has an example for a secret that is not set, one that is, every state of a field, and the two of several lines', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      [
        'NotSet',
        'Set',
        'Dirty',
        'Validating',
        'Invalid',
        'CouldNotCheck',
        'DisabledWithReason',
        'ReadOnlyNotSupported',
        'MultilineNotSet',
        'MultilineSet',
      ].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} with a named field, no title, no inline style and nothing that holds a secret`, () => {
      const { container } = render(<Example />);
      expect(within(container).getByLabelText(/./, { selector: 'input, textarea' })).toBeTruthy();
      expect(container.querySelector('[title], [style]')).toBeNull();
      expect(container.querySelector('input[value], textarea[value]')).toBeNull();
      expect(container.querySelector('textarea')?.textContent ?? '').toBe('');
    });
  }
});

const css = await readFile(path.join(import.meta.dirname, 'SecretInput.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);

describe('the SecretInput stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(css.trimStart()).toMatch(/^(?:\/\*[\s\S]*?\*\/\s*)?@layer ov\.components \{/);
    for (const entry of cssRules(css)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it("is the mock's secret: the field and its buttons in a row, 4 px apart", () => {
    const root = rule('.root');
    expect(root.display).toBe('inline-flex');
    expect(root['align-items']).toBe('center');
    expect(root.gap).toBe('var(--ov-spacing-4)');
    expect(root['min-width']).toBe('0');
    expect(root['max-width']).toBe('100%');
  });

  it("gives the BOX the mock's widths, so that a secret is as wide as a text field of the same width", () => {
    expect(rule(".root[data-ov-width='normal']").width).toBe('var(--ov-field-width-normal)');
    expect(rule(".root[data-ov-width='wide']").width).toBe('var(--ov-field-width-wide)');
    // and no width below `normal`, which is too narrow to hold the field and both buttons (the header of the stylesheet).
    expect(css).not.toMatch(/\[data-ov-width='short'\]/);
    expect(rule(".root[data-ov-width='fill']").width).toBe('100%');
    // The buttons stand inside the box: the field takes what they leave, and none of them is squeezed.
    expect(rule('.input').flex).toBe('1 1 auto');
    expect(rule('.input')['min-width']).toBe('0');
  });

  it('keeps the box one size in every state: a room as wide as the Show button stands where it is not drawn, and Replace and Cancel are one width, so a press never moves the field', () => {
    expect(rule('.room').flex).toBe('0 0 var(--ov-control-height)');
    expect(rule(".root > [data-ov-slot='action']")['min-width']).toBe('64px');
  });

  it('keeps a secret of a set width at the start of its place instead of stretching it across a grid cell', () => {
    expect(rule(".root:not([data-ov-width='fill'])")['justify-self']).toBe('start');
  });

  it('gives the room of the Show button a width of its own, so that an engine that sizes the row by its content counts it (WebKit leaves out an empty box that has only a flex basis)', () => {
    expect(rule('.room').width).toBe('var(--ov-control-height)');
  });
});

describe('the SecretInput stylesheet, of several lines', () => {
  it('paints no mask of its own: the textarea holds bullets, and a rule that hid the text would leave the secret in the page', () => {
    expect(css).not.toContain('text-security');
  });

  it('puts the textarea over one row of the size line and the buttons, in the width of a text field or of its place', () => {
    expect(rule(".root[data-ov-multiline='true']").display).toBe('grid');
    expect(rule(".root[data-ov-multiline='true'] > .input")['grid-column']).toBe('1 / -1');
    expect(rule(".root[data-ov-multiline='true']").width).toBeUndefined();
    expect(rule(".root[data-ov-multiline='true'] > .input").resize).toBe('vertical');
  });

  it('gives the size line the whole width, so that its words are not cut, and puts the buttons under it at the end', () => {
    expect(rule('.size')['grid-column']).toBe('1 / -1');
    expect(rule('.size').overflow).toBeUndefined();
    expect(rule(".root[data-ov-multiline='true'] > [data-ov-slot='action']")['grid-column']).toBe(
      '3',
    );
    expect(rule(".root[data-ov-multiline='true'] > .room")['grid-column']).toBe('2');
  });
});
