import { describe, expect, it } from 'vitest';
import { between, within as inside } from './geometry';
import { canvasPixels, fitEdge, inspect } from './inspect';

function png(width: number, height: number, ...chunks: string[]): Uint8Array {
  const out: number[] = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];
  const chunk = (kind: string, data: number[]) => {
    out.push(
      (data.length >>> 24) & 255,
      (data.length >>> 16) & 255,
      (data.length >>> 8) & 255,
      data.length & 255,
      ...[...kind].map((c) => c.charCodeAt(0)),
      ...data,
      0,
      0,
      0,
      0,
    );
  };

  const be = (n: number) => [(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255];
  chunk('IHDR', [...be(width), ...be(height), 8, 6, 0, 0, 0]);
  for (const kind of chunks) {
    chunk(kind, [0, 0, 0, 0, 0, 0, 0, 0]);
  }

  chunk('IDAT', [0]);
  chunk('IEND', []);
  return Uint8Array.from(out);
}

function jpeg(width: number, height: number): Uint8Array {
  return Uint8Array.from([
    0xff,
    0xd8,
    0xff,
    0xe0,
    0,
    4,
    0,
    0,
    0xff,
    0xc0,
    0,
    11,
    8,
    height >> 8,
    height & 255,
    width >> 8,
    width & 255,
    1,
    1,
    0x11,
    0,
    0xff,
    0xda,
    0,
    2,
  ]);
}

describe('canvas output', () => {
  it('removes native WebKit metadata but keeps transparency and pixel chunks intact', () => {
    const encoded = png(360, 90, 'eXIf', 'tRNS', 'iCCP', 'iTXt');
    expect(canvasPixels(encoded, 'image/png')).toEqual(png(360, 90, 'tRNS'));
    expect(() => canvasPixels(png(1, 1).subarray(0, -1), 'image/png')).toThrow();
  });

  it('drops JPEG application and comment headers without scanning entropy-coded pixels', () => {
    const scan = [...jpeg(360, 90).subarray(8), 0xff, 0x00, 0xe1, 0xff, 0xd9];
    const encoded = Uint8Array.from([
      0xff,
      0xd8,
      0xff,
      0xe1,
      0,
      4,
      1,
      2,
      0xff,
      0xfe,
      0,
      3,
      3,
      ...scan,
    ]);
    expect(canvasPixels(encoded, 'image/jpeg')).toEqual(Uint8Array.from([0xff, 0xd8, ...scan]));
  });
});

describe('inspect', () => {
  it('reads PNG and JPEG dimensions from the header', () => {
    expect(inspect(png(640, 480))).toEqual({
      ok: true,
      image: { mediaType: 'image/png', width: 640, height: 480 },
    });
    expect(inspect(jpeg(800, 600))).toEqual({
      ok: true,
      image: { mediaType: 'image/jpeg', width: 800, height: 600 },
    });
  });

  it('refuses an animated PNG, other formats, and too many pixels before decoding', () => {
    expect(inspect(png(10, 10, 'acTL'))).toMatchObject({
      ok: false,
      reason: expect.stringContaining('Animated'),
    });
    expect(
      inspect(new TextEncoder().encode('<svg xmlns="http://www.w3.org/2000/svg"/>')),
    ).toMatchObject({ ok: false });
    expect(
      inspect(Uint8Array.from([0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 1, 0, 1, 0])),
    ).toMatchObject({ ok: false });
    expect(inspect(png(4001, 4000))).toMatchObject({
      ok: false,
      reason: expect.stringContaining('16 megapixels'),
    });
    expect(inspect(png(4000, 4000))).toMatchObject({ ok: true });
    expect(inspect(png(0, 10))).toMatchObject({ ok: false });
  });

  it('refuses a file over 10 MiB', () => {
    expect(inspect(new Uint8Array(10 * 1024 * 1024 + 1))).toMatchObject({
      ok: false,
      reason: expect.stringContaining('10 MiB'),
    });
  });
});

describe('fitEdge', () => {
  it('caps the long edge at 2560 and keeps the ratio', () => {
    expect(fitEdge(5120, 2560)).toEqual({ width: 2560, height: 1280 });
    expect(fitEdge(1000, 3000)).toEqual({ width: 853, height: 2560 });
    expect(fitEdge(2560, 100)).toEqual({ width: 2560, height: 100 });
  });
});

describe('geometry', () => {
  it('builds a rectangle from two corners in any order, inside the image', () => {
    expect(between(50, 40, 10, -5, { width: 100, height: 100 })).toEqual({
      x: 10,
      y: 0,
      width: 40,
      height: 40,
    });
    expect(between(90, 90, 200, 200, { width: 100, height: 100 })).toEqual({
      x: 90,
      y: 90,
      width: 10,
      height: 10,
    });
  });

  it('cuts a typed rectangle to the image', () => {
    expect(inside({ x: 90, y: 0, width: 50, height: 20 }, { width: 100, height: 100 })).toEqual({
      x: 90,
      y: 0,
      width: 10,
      height: 20,
    });
  });
});
