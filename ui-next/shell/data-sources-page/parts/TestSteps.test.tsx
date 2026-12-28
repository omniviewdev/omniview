// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { TestSteps, type TestStep } from './TestSteps';

afterEach(cleanup);

const step = (state: string): TestStep => ({
  id: 'sign-in',
  state,
  name: 'Sign-in',
  passed: 'The sign-in is accepted',
  failed: 'The sign-in is refused',
  detail: 'Read token',
});

const draw = (state: string) => {
  cleanup();
  render(<TestSteps label="Test" steps={[step(state)]} />);
  return screen.getByRole('listitem');
};

const glyph = (item: HTMLElement) => item.querySelector('svg')?.getAttribute('data-ov-glyph');

describe('TestSteps', () => {
  it('never keeps the good words of a step that failed', () => {
    const item = draw('failed');
    expect(item.textContent).toBe('The sign-in is refusedRead token');
    expect(item.textContent).not.toContain('accepted');
    expect(glyph(item)).toBe('status-error');
  });

  it('says a passed step in its good words, with its detail', () => {
    const item = draw('passed');
    expect(item.textContent).toBe('The sign-in is acceptedRead token');
    expect(glyph(item)).toBe('status-success');
  });

  it('claims nothing of a step that is being checked or was not: its noun, and the state in words', () => {
    const running = draw('running');
    expect(running.textContent).toBe('Sign-inChecking');
    expect(glyph(running)).toBe('loader-circle');
    const skipped = draw('skipped');
    expect(skipped.textContent).toBe('Sign-inNot checked');
    expect(glyph(skipped)).toBe('circle-dashed');
  });

  // Only `passed` may use the good words: a plugin's process writes the state.
  it('reads a state it does not know as not checked, also an empty one and a name every object has', () => {
    for (const state of ['', 'unchecked', 'PASSED', 'constructor', '__proto__', 'toString']) {
      const item = draw(state);
      expect(item.textContent, state).toBe('Sign-inNot checked');
      expect(glyph(item), state).toBe('circle-dashed');
    }
  });

  it('announces a step that changes', () => {
    draw('running');
    expect(screen.getByRole('list', { name: 'Test' }).getAttribute('aria-live')).toBe('polite');
  });

  it("keeps the whole of a server's long detail in the document, cut with a tip where it does not fit", () => {
    const detail = `${'host.'.repeat(60)}example, 34 ms`;
    render(<TestSteps label="Test" steps={[{ ...step('passed'), detail }]} />);
    expect(
      screen.getByRole('list', { name: 'Test' }).querySelector('[data-ov-clip]')?.textContent,
    ).toBe(detail);
  });

  it('keeps the steps in the order given', () => {
    render(
      <TestSteps
        label="Test"
        steps={[
          { ...step('passed'), id: 'a', passed: 'One' },
          { ...step('passed'), id: 'b', passed: 'Two' },
        ]}
      />,
    );
    expect(screen.getAllByRole('listitem').map((item) => item.textContent?.slice(0, 3))).toEqual([
      'One',
      'Two',
    ]);
  });
});
