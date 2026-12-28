import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { MiddleEllipsis } from './MiddleEllipsis';

// What stays whole of a path when it is cut: its last segments from a slash, never part of a word.

const halves = (container: HTMLElement) =>
  Array.from(container.querySelectorAll('[data-ov-text]'), (half) =>
    half.getAttribute('data-ov-text'),
  );

describe('MiddleEllipsis for a path', () => {
  it('keeps the last segment and the one before it while the two are not longer than 24 characters', () => {
    const { container } = render(
      <MiddleEllipsis path>/etc/ssl/orders/certificates/chain</MiddleEllipsis>,
    );
    expect(halves(container)).toEqual(['/etc/ssl/orders', '/certificates/chain']);
  });

  it('does not count the slash of a directory as a boundary', () => {
    const { container } = render(
      <MiddleEllipsis path>/var/lib/postgresql/data/pgdata-backups/</MiddleEllipsis>,
    );
    expect(halves(container)).toEqual(['/var/lib/postgresql', '/data/pgdata-backups/']);
  });

  it('keeps the last segment whole even when it alone is longer than that', () => {
    const { container } = render(
      <MiddleEllipsis path>/srv/a-segment-that-is-longer-than-twenty-four</MiddleEllipsis>,
    );
    expect(halves(container)).toEqual(['/srv', '/a-segment-that-is-longer-than-twenty-four']);
  });

  it('gives way to a tail that is given', () => {
    const { container } = render(
      <MiddleEllipsis path tail={5}>
        /etc/ssl/orders/certificates/chain
      </MiddleEllipsis>,
    );
    expect(halves(container)[1]).toBe('chain');
  });

  it('has the default tail for a name with no slash to cut at', () => {
    const withPath = render(
      <MiddleEllipsis path>a-long-name-with-no-tail-rule-at-all-1234567</MiddleEllipsis>,
    );
    const plain = render(
      <MiddleEllipsis>a-long-name-with-no-tail-rule-at-all-1234567</MiddleEllipsis>,
    );
    expect(halves(withPath.container)).toEqual(halves(plain.container));
  });

  it('is announced once, whole', () => {
    const { container } = render(
      <MiddleEllipsis path>/etc/ssl/orders/certificates/chain</MiddleEllipsis>,
    );
    expect(container.textContent).toBe('/etc/ssl/orders/certificates/chain');
  });
});
