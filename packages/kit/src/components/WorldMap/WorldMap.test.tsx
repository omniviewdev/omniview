import { act, fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { WorldMap, type WorldMapPin } from './WorldMap';

const pin = (id: string, latitude: number, longitude: number, value?: number): WorldMapPin => ({
  id,
  latitude,
  longitude,
  label: id,
  ...(value === undefined ? {} : { value, valueText: `${String(value)}%` }),
});

const circles = () => [...document.querySelectorAll<SVGCircleElement>('[data-ov-part="pin"]')];
const circle = (id: string) => document.querySelector(`[data-ov-part="pin"][data-ov-pin="${id}"]`)!;
/** The labels that found room, by their pin. */
const labels = () =>
  [...document.querySelectorAll('[data-ov-part="pin-label"]')]
    .filter((text) => text.getAttribute('visibility') !== 'hidden')
    .map((text) => [text.getAttribute('data-ov-pin'), text.getAttribute('text-anchor')]);

describe('WorldMap', () => {
  it('is a group named by its label with every pin as a picture of its words, said once', () => {
    render(<WorldMap label="Where requests enter" pins={[pin('north', 50, 10, 31)]} />);
    expect(screen.getByRole('group', { name: 'Where requests enter' })).toBeTruthy();
    expect(screen.getAllByRole('img').map((each) => each.getAttribute('aria-label'))).toEqual([
      'north 31%',
    ]);
    expect(screen.queryByRole('list')).toBeNull();
  });

  it('reaches every pin by keyboard, the largest first, with one Tab stop and arrows', () => {
    render(<WorldMap label="Sites" pins={[pin('small', 0, -100, 1), pin('big', 0, 0, 9)]} />);
    const [big, small] = screen.getAllByRole('img') as [HTMLElement, HTMLElement];
    expect([big.tabIndex, small.tabIndex]).toEqual([0, -1]);
    expect(big.getAttribute('data-ov-tip-target')).toBe('');
    act(() => {
      big.focus();
    });
    fireEvent.keyDown(big, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(small);
  });

  it('draws left to right wherever it stands, since its places are measured from the left', () => {
    render(<WorldMap label="Sites" pins={[pin('a', 0, 0)]} />);
    expect(document.querySelector('[data-ov-part="world-map-picture"]')?.getAttribute('dir')).toBe(
      'ltr',
    );
  });

  it('keeps a pin that is off the map or not a number in the list, and does not draw it', () => {
    render(
      <WorldMap
        label="Sites"
        pins={[pin('ok', 0, 0), pin('nan', Number.NaN, 0), pin('pole', 89, 0), pin('east', 0, 181)]}
      />,
    );
    expect(circles().map((each) => each.getAttribute('data-ov-pin'))).toEqual(['ok']);
    expect(screen.getAllByRole('img').map((each) => each.getAttribute('aria-label'))).toEqual([
      'ok',
      'nan',
      'pole',
      'east',
    ]);
  });

  it('sizes a pin by the square root of its part of the largest value, between a floor and a cap', () => {
    render(
      <WorldMap
        label="Sites"
        pins={[
          pin('most', 0, -100, 100),
          pin('quarter', 0, 0, 49),
          pin('least', 0, 100, 1),
          pin('none', 0, 50),
        ]}
      />,
    );
    const radius = (id: string) => Number(circle(id).getAttribute('r'));
    expect(radius('most')).toBe(10);
    expect(radius('quarter')).toBe(7);
    expect(radius('least')).toBe(4);
    expect(radius('none')).toBe(4);
  });

  it('gives each pin its words as a tip and is blue unless a tone is given', () => {
    render(
      <WorldMap label="Sites" pins={[pin('a', 0, 0, 5), { ...pin('b', 0, 90), tone: 'error' }]} />,
    );
    expect(screen.getByRole('img', { name: 'a 5%' }).getAttribute('data-ov-tip')).toBe('a 5%');
    expect(circle('a').getAttribute('data-ov-tone')).toBe('blue');
    expect(circle('b').getAttribute('data-ov-tone')).toBe('error');
  });

  it('labels the largest pins only, as many as maxLabels', () => {
    const pins = [pin('small', 0, -100, 1), pin('big', 0, 0, 9), pin('mid', 0, 100, 5)];
    render(<WorldMap label="Sites" pins={pins} maxLabels={2} />);
    expect(labels().map(([id]) => id)).toEqual(['big', 'mid']);
  });

  it('puts a label on the left near the right edge', () => {
    render(<WorldMap label="Sites" pins={[pin('far-east', 0, 175, 1), pin('west', 0, -100, 1)]} />);
    expect(labels()).toEqual([
      ['far-east', 'end'],
      ['west', 'start'],
    ]);
  });

  it('gives no label to a pin that finds no room on either side', () => {
    // Three pins on one line, a few px apart: the middle one has a pin on each side of it.
    render(
      <WorldMap
        label="Sites"
        pins={[pin('left', 0, -6, 1), pin('middle', 0, 0, 100), pin('right', 0, 6, 1)]}
      />,
    );
    expect(labels().map(([id]) => id)).not.toContain('middle');
    expect(screen.getAllByRole('img')).toHaveLength(3);
  });

  it('is the map alone without pins', () => {
    render(<WorldMap label="Sites" pins={[]} />);
    expect(screen.getByRole('img', { name: 'Sites' })).toBeTruthy();
    expect(screen.queryByRole('group')).toBeNull();
    expect(document.querySelectorAll('path')).toHaveLength(1);
  });
});
