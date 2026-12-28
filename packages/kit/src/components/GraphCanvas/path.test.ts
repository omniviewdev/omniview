import { describe, expect, it } from 'vitest';
import type { GraphPoint, GraphScenePath } from './engine';
import { cubicRange, pathArrow, pathData, pathPoint, pathPolyline } from './path';

const start = { x: 0, y: 0 };
const corner = { x: 40, y: 0 };
const end = { x: 40, y: 20 };

function arrowBase(path: GraphScenePath): GraphPoint {
  const [, a, b] = pathArrow(path);
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
}

describe('scene paths', () => {
  it('keeps straight ring lines exact and locates their words along the line', () => {
    const path: GraphScenePath = { kind: 'straight', points: [start, end] };
    expect(pathData(path)).toBe('M0,0L40,20');
    expect(pathPolyline(path)).toEqual([start, end]);
    expect(pathPoint(path, 0.75)).toEqual({ x: 30, y: 15 });
    const base = arrowBase(path);
    expect(base.x).toBeLessThan(end.x);
    expect(base.y * 2).toBeCloseTo(base.x);
  });

  it('picks the rounded bend, not the sharp corner or the chord between the ends', () => {
    const path: GraphScenePath = { kind: 'elbow', points: [start, corner, corner, end] };
    expect(pathData(path)).toBe('M0,0L32,0Q40,0 40,8L40,20');
    const points = pathPolyline(path);
    expect(points).toContainEqual({ x: 38, y: 2 });
    expect(points).not.toContainEqual(corner);
    expect(pathPoint(path, 0.5).y).toBe(0);
    expect(arrowBase(path)).toEqual({ x: 40, y: 11 });
    expect(pathPolyline(path)).toBe(points);
  });

  it('shortens both bends on a short shared leg without doubling back', () => {
    const path: GraphScenePath = {
      kind: 'elbow',
      radius: 12,
      points: [start, corner, { x: 40, y: 4 }, { x: 80, y: 4 }],
    };
    const points = pathPolyline(path);
    expect(points).toContainEqual({ x: 40, y: 2 });
    for (let i = 1; i < points.length; i += 1) {
      expect(points.at(i)!.x).toBeGreaterThanOrEqual(points.at(i - 1)!.x);
      expect(points.at(i)!.y).toBeGreaterThanOrEqual(points.at(i - 1)!.y);
    }

    expect(pathPoint(path, 0.5).x).toBeCloseTo(40);
    expect(pathPoint(path, 0.5).y).toBeCloseTo(2);
  });

  it('measures along unequal legs, including sharp bends and repeated ends', () => {
    const path: GraphScenePath = { kind: 'elbow', radius: 0, points: [start, corner, end, end] };
    expect(pathData(path)).not.toContain('Q');
    expect(pathPoint(path, 0.5)).toEqual({ x: 30, y: 0 });
    expect(pathPoint(path, 0.75)).toEqual({ x: 40, y: 5 });
    expect(arrowBase(path)).toEqual({ x: 40, y: 11 });
  });

  it('uses both cubic controls, with an exact endpoint tangent rather than the final sampled chord', () => {
    const path: GraphScenePath = {
      kind: 'curve',
      points: [start, { x: 0, y: 100 }, { x: 40, y: 100 }, corner],
    };
    expect(pathData(path)).toBe('M0,0C0,100 40,100 40,0');
    const points = pathPolyline(path);
    expect(points.at(0)).toEqual(start);
    expect(points).toContainEqual({ x: 20, y: 75 });
    expect(points.at(-1)).toEqual(corner);
    expect(pathPoint(path, 0.5).x).toBeCloseTo(20);
    expect(pathPoint(path, 0.5).y).toBeCloseTo(75);
    expect(arrowBase(path)).toEqual({ x: 40, y: 9 });
  });

  it('uses distance rather than cubic parameter and handles a vanishing end derivative', () => {
    const path: GraphScenePath = { kind: 'curve', points: [start, corner, corner, corner] };
    expect(pathPoint(path, 0.5).x).toBeCloseTo(20);
    expect(arrowBase(path)).toEqual({ x: 31, y: 0 });
  });

  it('does not collapse a curve that returns to its own start', () => {
    const loop: GraphScenePath = { kind: 'curve', points: [start, corner, end, start] };
    expect(pathPoint(loop, 0.5).x).toBeGreaterThan(25);
    expect(arrowBase(loop).x).toBeGreaterThan(0);
  });

  it('collapses a stationary line and its arrow without dividing by zero', () => {
    const paths: GraphScenePath[] = [
      { kind: 'straight', points: [end, end] },
      { kind: 'elbow', points: [end] },
      { kind: 'elbow', points: [end, end, end] },
      { kind: 'curve', points: [end, end, end, end] },
    ];
    for (const path of paths) {
      expect(pathPoint(path, 0.5)).toEqual(end);
      expect(pathArrow(path)).toEqual([end, end, end]);
      expect(pathData(path)).not.toMatch(/NaN|Infinity/);
    }
  });

  it('measures how far a painted cubic reaches, not its controls', () => {
    const cubics = [
      [0, 100, 100, 0],
      [0, -400, -400, 90],
      [0, 300, -300, 0],
      [10, 20, 30, 40],
      [5, 5, 5, 5],
      [0, 90, 10, 100],
      [0, 120, 40, 60],
      [0, 0, 100, 0],
      [0, 200, 0, 0],
    ] as const;
    for (const [a, b, c, d] of cubics) {
      const painted = Array.from({ length: 2001 }, (_, i) => {
        const t = i / 2000;
        const s = 1 - t;
        return s * s * s * a + 3 * s * s * t * b + 3 * s * t * t * c + t * t * t * d;
      });
      const [low, high] = cubicRange(a, b, c, d);
      expect(low, `least of ${[a, b, c, d].join(', ')}`).toBeCloseTo(Math.min(...painted), 2);
      expect(high, `most of ${[a, b, c, d].join(', ')}`).toBeCloseTo(Math.max(...painted), 2);
    }

    expect(cubicRange(0, 100, 100, 0)).toEqual([0, 75]);
  });
});
