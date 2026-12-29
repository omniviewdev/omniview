import { afterEach, describe, expect, it, vi } from 'vitest';
import { CENTRED, held, isBlank, placed, zoomed } from './crop';

const wide = { width: 400, height: 200 };

describe('the crop of a picture', () => {
  it('covers the square from the middle of the picture', () => {
    expect(placed(wide, CENTRED, 100)).toEqual({ width: 200, height: 100, left: -50, top: 0 });
  });

  it('never leaves a part of the square empty, however far it is dragged', () => {
    const dragged = held(wide, { ...CENTRED, x: 9, y: 9 });
    expect(dragged).toMatchObject({ x: 0.5, y: 0 });
    expect(placed(wide, dragged, 100).left).toBe(0);
    expect(placed(wide, { ...CENTRED, zoom: 2, x: -9, y: -9 }, 100)).toEqual({
      width: 400,
      height: 200,
      left: -300,
      top: -100,
    });
  });

  it('shows the whole picture in the middle of the square when it fits', () => {
    expect(placed(wide, { fit: 'fit', zoom: 3, x: 1, y: 1 }, 100)).toEqual({
      width: 100,
      height: 50,
      left: 0,
      top: 25,
    });
  });

  it('is the same crop at any size', () => {
    const crop = { ...CENTRED, zoom: 1.5, x: 0.2, y: -0.1 };
    const small = placed(wide, crop, 128);
    const large = placed(wide, crop, 256);
    expect(large.left).toBeCloseTo(small.left * 2);
    expect(large.top).toBeCloseTo(small.top * 2);
  });
});

describe('a zoom', () => {
  it('keeps what is at the centre there, and the square covered', () => {
    const wide = { width: 400, height: 100 };
    const at = zoomed(wide, { fit: 'fill', zoom: 2, x: 0.5, y: 0 }, 4);
    expect(at).toEqual({ fit: 'fill', zoom: 4, x: 1, y: 0 });
    expect(zoomed(wide, at, 9).zoom).toBe(4);
    expect(
      zoomed({ width: 100, height: 100 }, { fit: 'fill', zoom: 2, x: 0.5, y: 0.5 }, 0),
    ).toEqual(CENTRED);
  });
});

describe('a picture', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it.each([
    ['is blank where nothing of it shows', 0, true],
    ['is not where one point does', 1, false],
  ])('%s', (_name, alpha, blank) => {
    const data = new Uint8ClampedArray(64 * 64 * 4);
    data[data.length - 1] = alpha;
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
      drawImage: vi.fn(),
      getImageData: () => ({ data }),
    } as unknown as RenderingContext);
    expect(isBlank(new Image(10, 10))).toBe(blank);
  });
});
