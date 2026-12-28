import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { THEME_DEFINITIONS } from '../../../../packages/kit/tokens/themes';
import { sourceMarkImage } from './marks';

const root = path.resolve(import.meta.dirname, '../../../..');
const read = async (file: string) => readFile(path.join(root, file), 'utf8');

const luminance = (hex: string) => {
  const [r = 0, g = 0, b = 0] = [1, 3, 5]
    .map((at) => parseInt(hex.slice(at, at + 2), 16) / 255)
    .map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};

const contrast = (a: string, b: string) => {
  const [high = 0, low = 0] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (high + 0.05) / (low + 0.05);
};

const MARKS = [
  {
    name: 'SiGrafana',
    file: 'grafana.svg',
    sha256: '199f0070a0dcbc303859df756295e029886ca3b5f80e02370ff9b3544a3a87be',
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/grafana.svg',
    guideline: 'https://grafana.com/trademark-policy/',
  },
  {
    name: 'SiPrometheus',
    file: 'prometheus.svg',
    sha256: '29cc5c6fd8edbe14f3c3fb3b443b72d18b9485f83099e5e026458aabb38e8341',
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/prometheus.svg',
    guideline: 'https://www.linuxfoundation.org/legal/trademark-usage',
  },
];

describe('the marks of the Data sources page', () => {
  it.each(MARKS)(
    '$file is the pinned artwork, with its note and its notice',
    async ({ file, sha256, source, guideline }) => {
      const bytes = await readFile(path.join(import.meta.dirname, 'marks', file));
      expect(createHash('sha256').update(bytes).digest('hex')).toBe(sha256);
      for (const text of [
        await read('docs/ui-next/brand-marks/simple-icons.md'),
        await read('packages/kit/NOTICE'),
      ]) {
        expect(text).toContain(source);
        expect(text).toContain(guideline);
        expect(text).toContain(file);
        expect(text).toContain(sha256);
      }
    },
  );

  // One version serves every theme, so its colour must show on the island of each of them.
  it.each(MARKS)(
    '$file keeps a contrast of 1.9 or more with the island of every theme',
    async ({ file }) => {
      const fill =
        /fill="(#[0-9A-F]{6})"/.exec(
          await readFile(path.join(import.meta.dirname, 'marks', file), 'utf8'),
        )?.[1] ?? '';
      for (const theme of THEME_DEFINITIONS) {
        expect(contrast(fill, theme.colors['bg-island']), theme.id).toBeGreaterThanOrEqual(1.9);
      }
    },
  );

  it('are found by the name a plugin gives, and no other name', () => {
    for (const { name, file } of MARKS) {
      expect(sourceMarkImage(name)).toContain(file.slice(0, -4));
    }

    for (const name of ['sigrafana', 'Grafana', 'constructor', '__proto__', 'toString', '']) {
      expect(sourceMarkImage(name), name).toBeUndefined();
    }
  });
});
