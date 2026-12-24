import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Status } from '../Status';
import { Pending, type PendingProps } from './Pending';
import * as examples from './Pending.examples';

describe('Pending', () => {
  it('is one span that holds what it is given, marked as the part, with nothing else on it', () => {
    const { container } = render(<Pending>Reading connections…</Pending>);
    const span = container.firstElementChild as HTMLElement;
    expect(container.children).toHaveLength(1);
    expect(span.tagName).toBe('SPAN');
    expect(span.getAttribute('data-ov-part')).toBe('pending');
    expect(span.textContent).toBe('Reading connections…');
    for (const attribute of ['role', 'tabindex', 'style', 'title', 'aria-live', 'aria-hidden']) {
      expect(span.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('holds a part as well as text: the word is in the page from the start, and the stylesheet shows it later', () => {
    render(
      <Pending>
        <Status role="progress">Loading</Status>
      </Pending>,
    );
    expect(screen.getByText('Loading')).toBeDefined();
  });

  it('passes data-* through and nothing else', () => {
    const { container } = render(<Pending data-probe="x">Loading</Pending>);
    expect(container.firstElementChild?.getAttribute('data-probe')).toBe('x');
  });

  it('has closed props: children and data-*; no className, no style', () => {
    const accepted: PendingProps = { children: 'x', 'data-probe': 'x' };
    // @ts-expect-error a class name is not a prop
    const withClass: PendingProps = { children: 'x', className: 'x' };
    // @ts-expect-error a style is not a prop
    const withStyle: PendingProps = { children: 'x', style: { color: 'red' } };
    expect([accepted, withClass, withStyle]).toHaveLength(3);
  });
});

describe('the examples of Pending', () => {
  it('has a word and a status', () => {
    expect(Object.keys(examples).sort()).toEqual(['WithStatus', 'Word']);
  });
});
