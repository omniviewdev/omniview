import { describe, expect, it, vi } from 'vitest';
import { createPasteGuard } from './pasteGuard';

// The question a paste asks (#697 step 5): ONE question is on screen at a time, and the person's answer is for it. The text is held until the person says Paste, Paste as one line or Cancel; what is sent goes through the callback
// the terminal gave, which is the emulator's one paste path. A question that comes while another is on screen waits, in the order it came; one whose terminal was closed meanwhile is dropped.

const ask = (
  guard: ReturnType<typeof createPasteGuard>,
  text: string,
  send = vi.fn(),
  name = 'zsh',
) => {
  guard.ask({ text, name, of: undefined, send });
  return send;
};

describe('the paste question', () => {
  it('is nothing until asked, then the preview of the text and whose it is', () => {
    const guard = createPasteGuard();
    expect(guard.getSnapshot()).toBeNull();
    ask(guard, 'one\ntwo\nthree\nfour');
    expect(guard.getSnapshot()).toMatchObject({
      name: 'zsh',
      preview: { lines: ['one', 'two', 'three'], more: 1, total: 4 },
    });
  });

  it('sends the text as it was for Paste, and the question is gone', () => {
    const guard = createPasteGuard();
    const send = ask(guard, 'one\ntwo');
    guard.paste();
    expect(send).toHaveBeenCalledExactlyOnceWith('one\ntwo');
    expect(guard.getSnapshot()).toBeNull();
  });

  it('sends one line for Paste as one line', () => {
    const guard = createPasteGuard();
    const send = ask(guard, 'one\ntwo\n');
    guard.pasteAsOneLine();
    expect(send).toHaveBeenCalledExactlyOnceWith('one two');
  });

  it('sends nothing for Cancel', () => {
    const guard = createPasteGuard();
    const send = ask(guard, 'one\ntwo');
    guard.cancel();
    expect(send).not.toHaveBeenCalled();
    expect(guard.getSnapshot()).toBeNull();
  });

  it('answers each question once: a second press of an answer sends nothing more', () => {
    const guard = createPasteGuard();
    const send = ask(guard, 'one\ntwo');
    guard.paste();
    guard.paste();
    guard.pasteAsOneLine();
    expect(send).toHaveBeenCalledTimes(1);
  });

  it('asks the questions that wait in the order they came, one at a time, and each answer is for its own', () => {
    const guard = createPasteGuard();
    const first = ask(guard, 'a\nb', vi.fn(), 'one');
    const second = ask(guard, 'c\nd', vi.fn(), 'two');
    expect(guard.getSnapshot()?.name).toBe('one');
    guard.cancel();
    expect(first).not.toHaveBeenCalled();
    expect(guard.getSnapshot()?.name).toBe('two');
    guard.pasteAsOneLine();
    expect(second).toHaveBeenCalledExactlyOnceWith('c d');
    expect(guard.getSnapshot()).toBeNull();
  });

  it('drops the questions of a terminal that is gone, the one on screen included', () => {
    const guard = createPasteGuard();
    const gone = vi.fn();
    const stays = vi.fn();
    guard.ask({ text: 'a\nb', name: 'gone', of: undefined, send: gone, owner: 'g' });
    guard.ask({ text: 'c\nd', name: 'stays', of: undefined, send: stays, owner: 's' });
    guard.drop('g');
    expect(guard.getSnapshot()?.name).toBe('stays');
    guard.paste();
    expect(gone).not.toHaveBeenCalled();
    expect(stays).toHaveBeenCalledTimes(1);
  });

  it('tells its listeners for each change of the question, and the snapshot is the same object while it stands', () => {
    const guard = createPasteGuard();
    const heard = vi.fn();
    guard.subscribe(heard);
    ask(guard, 'a\nb');
    const before = guard.getSnapshot();
    expect(guard.getSnapshot()).toBe(before);
    guard.cancel();
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('shows a bounded preview for a paste of a megabyte, whatever it holds', () => {
    const guard = createPasteGuard();
    ask(guard, Array.from({ length: 20_000 }, () => 'q'.repeat(50)).join('\n'));
    const shown = guard.getSnapshot()?.preview;
    expect(shown?.lines).toHaveLength(3);
    expect(shown?.total).toBe(20_000);
  });
});
