import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { createEvent, fireEvent, render, screen } from '@testing-library/react';
import { useState, type ComponentType } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { Field } from '../Field';
import { TextArea, type TextAreaProps } from './TextArea';
import * as examples from './TextArea.examples';

const area = (props: Partial<TextAreaProps> = {}) => (
  <TextArea label="Certificate" value="" onValueChange={() => undefined} {...props} />
);
const box = () => screen.getByRole<HTMLTextAreaElement>('textbox');

/** What describes `element`, as assistive technology reads it: the text of every element its `aria-describedby` names, in order. */
const description = (element: HTMLElement) =>
  (element.getAttribute('aria-describedby') ?? '')
    .split(' ')
    .filter((id) => id !== '')
    .map((id) => element.ownerDocument.getElementById(id)?.textContent ?? '')
    .join(' ');

describe('TextArea', () => {
  describe('the textarea', () => {
    it('is a native textarea named by its label, with no title and nothing the browser would fill, correct or capitalise', () => {
      render(area());
      const control = screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'Certificate' });
      expect(control.tagName).toBe('TEXTAREA');
      expect(control.hasAttribute('title')).toBe(false);
      expect(control.getAttribute('autocomplete')).toBe('off');
      expect(control.getAttribute('spellcheck')).toBe('false');
      expect(control.getAttribute('autocapitalize')).toBe('off');
      expect(control.rows).toBe(4);
    });

    it('is controlled: it shows the value it is given and reports what is typed, and changes nothing itself', () => {
      const onValueChange = vi.fn();
      const { rerender } = render(area({ value: 'a\nb', onValueChange }));
      expect(box().value).toBe('a\nb');
      fireEvent.change(box(), { target: { value: 'a\nbc' } });
      expect(onValueChange).toHaveBeenCalledWith('a\nbc');
      expect(box().value).toBe('a\nb');
      rerender(area({ value: 'a\nbc', onValueChange }));
      expect(box().value).toBe('a\nbc');
    });

    it('keeps a paste exactly: it neither trims it nor cuts it', () => {
      const onValueChange = vi.fn();
      render(area({ onValueChange }));
      const pasted = '\n  -----BEGIN KEY-----\n  AAAA \n-----END KEY-----\n\n';
      fireEvent.change(box(), { target: { value: pasted } });
      expect(onValueChange).toHaveBeenCalledWith(pasted);
      expect(box().hasAttribute('maxlength')).toBe(false);
    });

    it("takes the code face, the rows it is given, and a width of the mock's three or the width of its place", () => {
      const { container, rerender } = render(area({ mono: true, rows: 6 }));
      expect(box().getAttribute('data-ov-mono')).toBe('true');
      expect(box().rows).toBe(6);
      expect(container.firstElementChild?.getAttribute('data-ov-width')).toBe('fill');
      for (const width of ['short', 'normal', 'wide'] as const) {
        rerender(area({ width }));
        expect(container.firstElementChild?.getAttribute('data-ov-width')).toBe(width);
      }

      rerender(area());
      expect(box().hasAttribute('data-ov-mono')).toBe(false);
    });

    it('says what it is for in a placeholder that stays until there is text', () => {
      render(area({ placeholder: 'Paste a PEM block' }));
      expect(box().getAttribute('placeholder')).toBe('Paste a PEM block');
    });

    it('passes data attributes to the root and nothing else', () => {
      const { container } = render(area({ 'data-testid': 'x' }));
      expect(container.firstElementChild?.getAttribute('data-testid')).toBe('x');
      expect(box().hasAttribute('data-testid')).toBe(false);
    });
  });

  describe("undo and redo (a paste is not an editing step, so the engine's undo would splice back text deleted before it)", () => {
    const history = (inputType: string) => {
      const event = new InputEvent('beforeinput', { inputType, bubbles: true, cancelable: true });
      fireEvent(box(), event);
      return event.defaultPrevented;
    };

    it('takes neither, and leaves every other edit to the engine', () => {
      render(area());
      expect(history('historyUndo')).toBe(true);
      expect(history('historyRedo')).toBe(true);
      expect(history('insertText')).toBe(false);
      expect(history('deleteContentBackward')).toBe(false);
    });

    it('says it is not a field that corrects itself: no autocorrect', () => {
      render(area());
      expect(box().getAttribute('autocorrect')).toBe('off');
    });
  });

  describe('a paste (WebKit changes the end of a pasted text; a key must reach the host as it was copied)', () => {
    const paste = (text: string, target: HTMLElement = box()) => {
      const event = createEvent.paste(target, {
        clipboardData: { getData: (type: string) => (type === 'text/plain' ? text : '') },
      });
      fireEvent(target, event);
      return event;
    };

    function Caller({
      onValueChange,
      initial = '',
    }: {
      readonly onValueChange?: (value: string) => void;
      readonly initial?: string;
    }) {
      const [value, setValue] = useState(initial);
      return (
        <TextArea
          label="Certificate"
          value={value}
          onValueChange={(next) => {
            onValueChange?.(next);
            setValue(next);
          }}
        />
      );
    }

    it('is taken from the clipboard as it is, with every line break kept, those at its end too, and told to the owner as a keystroke would be', () => {
      const onValueChange = vi.fn();
      render(<Caller onValueChange={onValueChange} />);
      const text = '\n-----BEGIN KEY-----\n  AAAA \n-----END KEY-----\n\n\n';
      const event = paste(text);
      expect(event.defaultPrevented).toBe(true);
      expect(box().value).toBe(text);
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith(text);
    });

    it('goes in at the selection, replaces what is selected, and leaves the caret after it', () => {
      render(<Caller initial="one two three" />);
      box().setSelectionRange(4, 7);
      paste('2\n');
      expect(box().value).toBe('one 2\n three');
      expect(box().selectionStart).toBe(6);
      expect(box().selectionEnd).toBe(6);
    });

    it('is left to the browser when the clipboard holds no text, and is not taken by a field that cannot change', () => {
      const onValueChange = vi.fn();
      const { rerender } = render(
        <TextArea label="Certificate" value="x" onValueChange={onValueChange} />,
      );
      expect(paste('').defaultPrevented).toBe(false);
      rerender(<TextArea label="Certificate" value="x" readOnly onValueChange={onValueChange} />);
      expect(paste('y').defaultPrevented).toBe(false);
      rerender(
        <TextArea
          label="Certificate"
          value="x"
          disabledReason="Why."
          onValueChange={onValueChange}
        />,
      );
      expect(paste('y').defaultPrevented).toBe(false);
      expect(box().value).toBe('x');
      expect(onValueChange).not.toHaveBeenCalled();
    });
  });

  describe('a paste past the limit (refused whole, never cut)', () => {
    const paste = (text: string) => {
      const event = createEvent.paste(box(), {
        clipboardData: { getData: (type: string) => (type === 'text/plain' ? text : '') },
      });
      fireEvent(box(), event);
      return event;
    };

    function Caller({
      onValueChange,
      initial = '',
      maxBytes,
    }: {
      readonly onValueChange: (value: string) => void;
      readonly initial?: string;
      readonly maxBytes?: number;
    }) {
      const [value, setValue] = useState(initial);
      return (
        <TextArea
          label="Certificate"
          value={value}
          maxBytes={maxBytes}
          onValueChange={(next) => {
            onValueChange(next);
            setValue(next);
          }}
        />
      );
    }

    it('puts in a paste that fits, up to the last byte, and says nothing of it', () => {
      const onValueChange = vi.fn();
      render(<Caller onValueChange={onValueChange} maxBytes={6} />);
      paste('abc\nde');
      expect(box().value).toBe('abc\nde');
      expect(onValueChange).toHaveBeenCalledWith('abc\nde');
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('refuses a paste that would pass the limit: nothing goes in, nothing is reported to the owner, and the words say the size of the paste and by how much', () => {
      const onValueChange = vi.fn();
      render(<Caller onValueChange={onValueChange} initial="abc" maxBytes={6} />);
      box().setSelectionRange(3, 3);
      const event = paste('defgh');
      expect(event.defaultPrevented).toBe(true);
      expect(box().value).toBe('abc');
      expect(onValueChange).not.toHaveBeenCalled();
      expect(screen.getByRole('alert').textContent).toBe(
        'Paste refused: 5 bytes would make 8 of 6 bytes, 2 over. Nothing was pasted.',
      );
    });

    it('counts what the paste replaces, bytes and not characters, and a line ending as the one line feed a textarea holds', () => {
      const onValueChange = vi.fn();
      render(<Caller onValueChange={onValueChange} initial="abcdef" maxBytes={6} />);
      box().setSelectionRange(0, 6);
      paste('a\r\nb\rc');
      expect(box().value).toBe('a\nb\nc');
      box().setSelectionRange(0, 5);
      paste('€€x');
      expect(screen.getByRole('alert').textContent).toContain('7 bytes would make 7 of 6');
      expect(box().value).toBe('a\nb\nc');
    });

    it('goes when the text changes, and a refusal is not an error of the field', () => {
      render(<Caller onValueChange={() => undefined} initial="abc" maxBytes={4} />);
      paste('zzzz');
      expect(box().getAttribute('aria-invalid')).toBeNull();
      expect(screen.getByRole('alert')).toBeTruthy();
      fireEvent.change(box(), { target: { value: 'abcd' } });
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('does not let a carriage return at the end of a paste join a line feed already in the text into one break: line endings are line feeds before the paste goes in', () => {
      const onValueChange = vi.fn();
      render(<Caller onValueChange={onValueChange} initial={'\nb'} />);
      box().setSelectionRange(0, 0);
      paste('a\r');
      expect(box().value).toBe('a\n\nb');
      expect(onValueChange).toHaveBeenLastCalledWith('a\n\nb');
    });

    it('goes when the text or the limit changes under it, and stays while a refused paste leaves both as they were', () => {
      const props = { label: 'Certificate', onValueChange: () => undefined };
      const { rerender } = render(<TextArea {...props} value="abc" maxBytes={4} />);
      paste('zzzz');
      expect(screen.getByRole('alert')).toBeTruthy();
      rerender(<TextArea {...props} value="abc" maxBytes={4} placeholder="x" />);
      expect(screen.getByRole('alert')).toBeTruthy();
      rerender(<TextArea {...props} value="" maxBytes={4} />);
      expect(screen.queryByRole('alert')).toBeNull();
      paste('zzzzz');
      expect(screen.getByRole('alert')).toBeTruthy();
      rerender(<TextArea {...props} value="" maxBytes={10} />);
      expect(screen.queryByRole('alert')).toBeNull();
      paste('z'.repeat(11));
      rerender(<TextArea {...props} value="" />);
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('has no limit to refuse for when it is given none', () => {
      render(<Caller onValueChange={() => undefined} />);
      paste('x'.repeat(100000));
      expect(box().value).toHaveLength(100000);
      expect(screen.queryByRole('alert')).toBeNull();
    });
  });

  describe('the size line', () => {
    it('is drawn only for a field that has a limit, and says the lines and the bytes against it', () => {
      const { container, rerender } = render(area({ value: 'a\nb\n' }));
      expect(container.querySelector('[data-ov-part="size"]')).toBeNull();
      rerender(area({ value: 'a\nb\n', maxBytes: 65536 }));
      expect(container.querySelector('[data-ov-part="size"]')?.textContent).toBe(
        '2 lines, 4 of 65,536 bytes',
      );
    });

    it('counts UTF-8 bytes, not characters', () => {
      const { container } = render(area({ value: '€😀', maxBytes: 100 }));
      expect(container.querySelector('[data-ov-part="size"]')?.textContent).toBe(
        '1 line, 7 of 100 bytes',
      );
    });

    it('describes the field, so that its size is read with it', () => {
      render(area({ value: 'abc', maxBytes: 10 }));
      expect(description(box())).toBe('1 line, 3 of 10 bytes');
    });

    it('is a limit of the field and never a cut: past it the text stays whole, the line says by how much and the field is invalid', () => {
      const onValueChange = vi.fn();
      const { container, rerender } = render(
        area({ value: 'abcdefghij', maxBytes: 10, onValueChange }),
      );
      expect(box().getAttribute('aria-invalid')).toBeNull();
      rerender(area({ value: 'abcdefghijk', maxBytes: 10, onValueChange }));
      expect(box().value).toBe('abcdefghijk');
      expect(box().getAttribute('aria-invalid')).toBe('true');
      const line = container.querySelector('[data-ov-part="size"]');
      expect(line?.textContent).toBe('1 line, 11 of 10 bytes, 1 over');
      expect(line?.getAttribute('data-ov-over')).toBe('true');
    });
  });

  describe('a warning and an error', () => {
    const warned = (props: Partial<TextAreaProps> = {}) => (
      <Field label="Certificate" message={{ kind: 'warning', text: 'Looks unusual.' }}>
        <TextArea value="abcdef" onValueChange={() => undefined} {...props} />
      </Field>
    );

    it('paints a warning that is only a warning, and lets the error of a text past its limit take the paint', () => {
      const { rerender } = render(warned({ maxBytes: 10 }));
      expect(box().getAttribute('data-ov-validation')).toBe('warning');
      expect(box().getAttribute('aria-invalid')).toBeNull();
      rerender(warned({ maxBytes: 5 }));
      expect(box().getAttribute('aria-invalid')).toBe('true');
      expect(box().hasAttribute('data-ov-validation')).toBe(false);
    });
  });

  describe('invalid', () => {
    it('is marked invalid for assistive technology when it is told so, and not otherwise', () => {
      const { rerender } = render(area());
      expect(box().getAttribute('aria-invalid')).toBeNull();
      rerender(area({ invalid: true }));
      expect(box().getAttribute('aria-invalid')).toBe('true');
    });

    it('is marked invalid by the error of its field, and says it in the lane', () => {
      render(
        <Field label="Certificate" message={{ kind: 'error', text: 'Not a PEM block.' }}>
          <TextArea value="x" onValueChange={() => undefined} />
        </Field>,
      );
      expect(box().getAttribute('aria-invalid')).toBe('true');
      expect(description(box())).toContain('Not a PEM block.');
    });
  });

  describe('the keyboard', () => {
    it('leaves a plain Enter to the field: it is a line break, and commits nothing', () => {
      const onCommit = vi.fn();
      render(area({ onCommit }));
      const enter = createEvent.keyDown(box(), { key: 'Enter' });
      fireEvent(box(), enter);
      expect(enter.defaultPrevented).toBe(false);
      expect(onCommit).not.toHaveBeenCalled();
    });

    it('commits on Ctrl+Enter and on Cmd+Enter, with what the field holds', () => {
      const onCommit = vi.fn();
      render(area({ value: 'a\nb', onCommit }));
      const ctrl = createEvent.keyDown(box(), { key: 'Enter', ctrlKey: true });
      fireEvent(box(), ctrl);
      fireEvent.keyDown(box(), { key: 'Enter', metaKey: true });
      expect(ctrl.defaultPrevented).toBe(true);
      expect(onCommit.mock.calls).toEqual([['a\nb'], ['a\nb']]);
    });

    it('does not commit an Enter that confirms a composition, nor one with Shift or Alt', () => {
      const onCommit = vi.fn();
      render(area({ onCommit }));
      fireEvent.keyDown(box(), { key: 'Enter', ctrlKey: true, isComposing: true });
      fireEvent.keyDown(box(), { key: 'Enter', ctrlKey: true, shiftKey: true });
      fireEvent.keyDown(box(), { key: 'Enter', metaKey: true, altKey: true });
      expect(onCommit).not.toHaveBeenCalled();
    });

    it('reports that focus left, once, and never while a composition is open', () => {
      const onBlur = vi.fn();
      render(area({ onBlur }));
      fireEvent.compositionStart(box());
      fireEvent.blur(box());
      expect(onBlur).not.toHaveBeenCalled();
      fireEvent.compositionEnd(box());
      fireEvent.blur(box());
      expect(onBlur).toHaveBeenCalledTimes(1);
    });

    it('puts the applied value back on Escape when there is a draft, and keeps the key from reaching anything that would close the dialog or page', () => {
      const onRevert = vi.fn();
      const outside = vi.fn();
      render(<div onKeyDown={outside}>{area({ dirty: true, onRevert })}</div>);
      const escape = createEvent.keyDown(box(), { key: 'Escape' });
      fireEvent(box(), escape);
      expect(onRevert).toHaveBeenCalledTimes(1);
      expect(escape.defaultPrevented).toBe(true);
      expect(outside).not.toHaveBeenCalled();
    });

    it('lets Escape through when there is nothing to put back, and does not revert on one of a composition or of a chord', () => {
      const onRevert = vi.fn();
      const outside = vi.fn();
      const { rerender } = render(
        <div onKeyDown={outside}>{area({ dirty: false, onRevert })}</div>,
      );
      fireEvent.keyDown(box(), { key: 'Escape' });
      expect(onRevert).not.toHaveBeenCalled();
      expect(outside).toHaveBeenCalledTimes(1);
      rerender(<div onKeyDown={outside}>{area({ dirty: true, onRevert })}</div>);
      fireEvent.keyDown(box(), { key: 'Escape', isComposing: true });
      fireEvent.keyDown(box(), { key: 'Escape', ctrlKey: true });
      expect(onRevert).not.toHaveBeenCalled();
    });

    it('works end to end with a caller that owns the draft and the applied value', () => {
      function Caller() {
        const [applied, setApplied] = useState('one\ntwo');
        const [draft, setDraft] = useState(applied);
        return (
          <TextArea
            label="Notes"
            value={draft}
            dirty={draft !== applied}
            onValueChange={setDraft}
            onCommit={setApplied}
            onRevert={() => {
              setDraft(applied);
            }}
          />
        );
      }

      render(<Caller />);
      fireEvent.change(box(), { target: { value: 'one\ntwo\nthree' } });
      fireEvent.keyDown(box(), { key: 'Escape' });
      expect(box().value).toBe('one\ntwo');
      fireEvent.change(box(), { target: { value: 'one\ntwo\nthree' } });
      fireEvent.keyDown(box(), { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(box(), { key: 'Escape' });
      expect(box().value).toBe('one\ntwo\nthree');
    });
  });

  describe('unavailable for a reason (design P2, DR1)', () => {
    it('stays focusable and selectable, says it is unavailable, and has the reason as its description', () => {
      render(area({ value: 'x', disabledReason: 'Start the plugin to change this.' }));
      const control = box();
      expect(control.getAttribute('aria-disabled')).toBe('true');
      expect(control.readOnly).toBe(true);
      expect(control.disabled).toBe(false);
      expect(control.tabIndex).not.toBe(-1);
      expect(description(control)).toBe('Start the plugin to change this.');
    });

    it('changes nothing and commits nothing', () => {
      const onValueChange = vi.fn();
      const onCommit = vi.fn();
      const onRevert = vi.fn();
      const onBlur = vi.fn();
      render(
        area({ dirty: true, disabledReason: 'Why.', onValueChange, onCommit, onRevert, onBlur }),
      );
      fireEvent.change(box(), { target: { value: 'x' } });
      fireEvent.keyDown(box(), { key: 'Enter', ctrlKey: true });
      fireEvent.keyDown(box(), { key: 'Escape' });
      fireEvent.blur(box());
      expect(onValueChange).not.toHaveBeenCalled();
      expect(onCommit).not.toHaveBeenCalled();
      expect(onRevert).not.toHaveBeenCalled();
      expect(onBlur).not.toHaveBeenCalled();
    });

    it('is told by its field, which prints the reason itself: the control adds no second description', () => {
      render(
        <Field label="Notes" disabledReason="Start the plugin to change this.">
          <TextArea value="x" onValueChange={() => undefined} />
        </Field>,
      );
      expect(box().getAttribute('aria-disabled')).toBe('true');
      expect(description(box()).match(/Start the plugin to change this\./g)).toHaveLength(1);
    });
  });

  describe('read-only (design F-4)', () => {
    it('is a read-only textarea that is not marked unavailable and is still a tab stop, and changes nothing', () => {
      const onValueChange = vi.fn();
      const onBlur = vi.fn();
      render(area({ value: 'x', readOnly: true, onValueChange, onBlur }));
      expect(box().readOnly).toBe(true);
      expect(box().hasAttribute('aria-disabled')).toBe(false);
      expect(box().tabIndex).not.toBe(-1);
      fireEvent.change(box(), { target: { value: 'y' } });
      fireEvent.blur(box());
      expect(onValueChange).not.toHaveBeenCalled();
      expect(onBlur).not.toHaveBeenCalled();
    });
  });

  describe('a name', () => {
    it('is taken from the label of its field and never from an aria-label of its own', () => {
      render(
        <Field label="Certificate chain">
          <TextArea value="" onValueChange={() => undefined} />
        </Field>,
      );
      expect(screen.getByLabelText('Certificate chain')).toBe(box());
      expect(box().hasAttribute('aria-label')).toBe(false);
    });
  });
});

describe('the examples of TextArea', () => {
  const entries = Object.entries(examples) as Array<[string, ComponentType]>;

  it('has an example for every state of a field: idle, dirty, over its limit, invalid, unavailable for a reason, and read-only and not supported', () => {
    expect(entries.map(([name]) => name).sort()).toEqual(
      [
        'Idle',
        'Dirty',
        'OverLimit',
        'Invalid',
        'DisabledWithReason',
        'ReadOnlyNotSupported',
      ].sort(),
    );
  });

  for (const [name, Example] of entries) {
    it(`renders ${name} with a named textarea, no title and no inline style`, () => {
      const { container } = render(<Example />);
      expect(screen.getByRole('textbox', { name: /./ })).toBeTruthy();
      expect(container.querySelector('[title], [style]')).toBeNull();
    });
  }

  it('shows the dirty example with its draft, and puts the applied value back on Escape', () => {
    render(<examples.Dirty />);
    expect(box().value).toBe('First line\nSecond line, edited');
    fireEvent.keyDown(box(), { key: 'Escape' });
    expect(box().value).toBe('First line\nSecond line');
  });

  it('applies the dirty example on blur, and Escape then keeps what was applied', () => {
    render(<examples.Dirty />);
    fireEvent.blur(box());
    fireEvent.keyDown(box(), { key: 'Escape' });
    expect(box().value).toBe('First line\nSecond line, edited');
  });

  it('shows the over-limit example invalid, with its size line', () => {
    const { container } = render(<examples.OverLimit />);
    expect(box().getAttribute('aria-invalid')).toBe('true');
    expect(container.querySelector('[data-ov-part="size"]')?.textContent).toBe(
      '3 lines, 32 of 24 bytes, 8 over',
    );
  });
});

const own = await readFile(path.join(import.meta.dirname, 'TextArea.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(own, selector);

describe('the TextArea stylesheet', () => {
  it('sits in the components layer, and only there', () => {
    expect(own.trimStart()).toMatch(/^(?:\/\*[\s\S]*?\*\/\s*)?@layer ov\.components \{/);
    for (const entry of cssRules(own)) {
      expect(entry.context[0], entry.selector).toBe('@layer ov.components');
    }
  });

  it("gives the field the mock's three widths and the width of its place, never wider than that place", () => {
    expect(rule(".root[data-ov-width='short']").width).toBe('var(--ov-field-width-short)');
    expect(rule(".root[data-ov-width='normal']").width).toBe('var(--ov-field-width-normal)');
    expect(rule(".root[data-ov-width='wide']").width).toBe('var(--ov-field-width-wide)');
    expect(rule(".root[data-ov-width='fill']").width).toBe('100%');
    expect(rule('.root')['max-width']).toBe('100%');
  });

  it('lets the person pull the lower edge and never the width', () => {
    expect(rule('.area').resize).toBe('vertical');
  });

  it('paints a size line that is past its limit in the error colour', () => {
    expect(rule(".size[data-ov-over='true']").color).toBe('var(--ov-error-fg)');
  });
});
