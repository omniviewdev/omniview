// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { TestSteps, type TestStep, type TestStepState } from './TestSteps';

afterEach(cleanup);

const step = (state: TestStepState): TestStep => ({ id: 'sign-in', state, passed: 'The sign-in is accepted', failed: 'The sign-in is refused', detail: 'Read token' });

const draw = (state: TestStepState) => {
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

  it('says in words that a step was not checked, or is being checked, so that the state is never the glyph alone', () => {
    const skipped = draw('unchecked');
    expect(skipped.textContent).toBe('The sign-in is acceptedNot checked');
    expect(glyph(skipped)).toBe('circle-dashed');
    const running = draw('running');
    expect(running.textContent).toBe('The sign-in is acceptedChecking');
    expect(glyph(running)).toBe('loader-circle');
  });

  it('keeps the whole of a server\'s long detail in the document, cut with a tip where it does not fit', () => {
    const detail = `${'host.'.repeat(60)}example, 34 ms`;
    render(<TestSteps label="Test" steps={[{ ...step('passed'), detail }]} />);
    expect(screen.getByRole('list', { name: 'Test' }).querySelector('[data-ov-clip]')?.textContent).toBe(detail);
  });

  it('keeps the steps in the order given', () => {
    render(<TestSteps label="Test" steps={[{ ...step('passed'), id: 'a', passed: 'One' }, { ...step('passed'), id: 'b', passed: 'Two' }]} />);
    expect(screen.getAllByRole('listitem').map((item) => item.textContent?.slice(0, 3))).toEqual(['One', 'Two']);
  });
});
