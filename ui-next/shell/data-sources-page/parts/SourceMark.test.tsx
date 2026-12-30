// @vitest-environment jsdom
import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { SourceMark } from './SourceMark';

afterEach(cleanup);

const draw = (props: Parameters<typeof SourceMark>[0]) =>
  render(<SourceMark {...props} />).container.firstElementChild as HTMLElement;
const glyphOf = (mark: HTMLElement) =>
  mark.querySelector('[data-ov-face="glyph"] svg')?.getAttribute('data-ov-glyph');

describe('SourceMark', () => {
  it('draws the image of a mark the page holds for the name the plugin gives', () => {
    for (const name of ['SiPrometheus', 'SiGrafana']) {
      const mark = draw({ icon: name });
      expect(mark.querySelector('img')?.getAttribute('src'), name).toMatch(
        new RegExp(`${name.slice(2).toLowerCase()}[^/]*\\.svg(\\?|$)`),
      );
      cleanup();
    }
  });

  it("draws the kit's own mark for a brand the kit holds", () => {
    expect(
      draw({ icon: 'SiPostgresql' }).querySelector('[data-ov-brand="postgresql"]'),
    ).not.toBeNull();
  });

  it('shows the glyph of a mark with no brand', () => {
    const mark = draw({ icon: 'database' });
    expect(mark.querySelector('img')).toBeNull();
    expect(glyphOf(mark)).toBe('database');
  });

  it('draws a plain box for a name it does not know, also a name every object has', () => {
    for (const name of [
      'SiUnlisted',
      'no-such-glyph',
      'constructor',
      '__proto__',
      'toString',
      '',
    ]) {
      const mark = draw({ icon: name });
      expect(mark.querySelector('img'), name).toBeNull();
      expect(glyphOf(mark), name).toBe('box');
      cleanup();
    }
  });

  it('draws no badge for a state it does not know', () => {
    for (const status of ['broken', 'constructor', '__proto__', '']) {
      const mark = draw({ icon: 'database', status: status as 'error' });
      expect(mark.querySelector('[data-ov-role]'), status).toBeNull();
      expect(glyphOf(mark), status).toBe('database');
      cleanup();
    }
  });

  it('puts the state on the corner as a glyph that is not announced', () => {
    const mark = draw({ icon: 'SiGrafana', status: 'error' });
    expect(mark.querySelector('[data-ov-role="error"] svg')?.getAttribute('data-ov-glyph')).toBe(
      'status-error',
    );
    expect(mark.querySelector('[aria-label], [role="img"]:not(svg)')).toBeNull();
    expect(mark.querySelector('[aria-hidden="true"]')).not.toBeNull();
  });
});
