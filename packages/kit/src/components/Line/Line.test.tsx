import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Line } from './Line';

describe('Line', () => {
  it('is a span, and the element it is told to be: a div where a block may stand, an item where it is in a list', () => {
    const { container, rerender } = render(<Line>words</Line>);
    expect(container.firstElementChild?.tagName).toBe('SPAN');
    rerender(<Line as="div">words</Line>);
    expect(container.firstElementChild?.tagName).toBe('DIV');
    rerender(
      <ul>
        <Line as="li">words</Line>
      </ul>,
    );
    expect(container.querySelector('li')?.textContent).toBe('words');
  });

  it('keeps its parts in the order they are given, whatever they are', () => {
    const { container } = render(
      <Line gap={4}>
        <b>one</b>
        <i>two</i>
        <span>three</span>
      </Line>,
    );
    expect(
      Array.from(container.firstElementChild?.children ?? [], (part) => part.textContent),
    ).toEqual(['one', 'two', 'three']);
  });

  it('says its gap as data when it has one and passes data attributes through, with no class and no style to take from a caller', () => {
    const { container } = render(
      <>
        <Line gap={8} data-example="a">
          a
        </Line>
        <Line>b</Line>
      </>,
    );
    const [spaced, bare] = Array.from(container.children);
    expect(spaced?.getAttribute('data-ov-gap')).toBe('8');
    expect(spaced?.getAttribute('data-example')).toBe('a');
    expect(spaced?.hasAttribute('style')).toBe(false);
    expect(bare?.hasAttribute('data-ov-gap')).toBe(false);
  });
});
