// @vitest-environment jsdom
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { THEMES } from '../../generated/tokenNames';
import { BrandMark } from './BrandMark';
import * as examples from './BrandMark.examples';
import { BRAND_MARK_IDS, BRAND_MARKS, brandMarkOfIconName, isBrandMarkId, type BrandMarkId } from './marks';

const here = import.meta.dirname;
const kitRoot = path.resolve(here, '../../..');
const docsRoot = path.resolve(kitRoot, '../../docs/ui-next/brand-marks');
const read = async (file: string) => readFile(file, 'utf8');

/** The files of each mark, the sha256 of each as the owner publishes it, and where the owner publishes it. A mark's artwork is never edited: a changed file fails here. */
const ARTWORK: Readonly<Record<BrandMarkId, { readonly source: string; readonly guideline: string; readonly files: Readonly<Record<string, string>> }>> = {
  kubernetes: {
    source: 'https://github.com/cncf/artwork/tree/main/projects/kubernetes',
    guideline: 'https://github.com/kubernetes/kubernetes/blob/master/logo/usage_guidelines.md',
    files: {
      'kubernetes-icon-color.svg': 'ff5427cfeeff39e82834ab1b4fe3ed61fc08596225a17eed56adc04f7cc1f712',
    },
  },
  postgresql: {
    source: 'https://wiki.postgresql.org/wiki/Logo',
    guideline: 'https://www.postgresql.org/about/policies/trademarks/',
    files: {
      'PostgreSQL_logo.1color_blue.svg': 'ecb961c8aa4a3c70a1ebdcc538992c13c3874aec00baa5598e0421f3d632f6c0',
      'PostgreSQL_logo.1color_white.svg': '485f67262d0ed5938878e84fa36b55d2a8683b7acdd0344f9211d71f8e0b7eff',
    },
  },
};

const sha256 = (bytes: Uint8Array) => createHash('sha256').update(bytes).digest('hex');

describe('BrandMark', () => {
  it('draws the mark of a known brand: a hidden box with the owner\'s two versions, whatever the glyph and the tone it is given', () => {
    const { container } = render(<BrandMark brand="postgresql" icon="database" tone="teal" />);
    const box = container.firstElementChild as HTMLElement;
    expect(box.tagName).toBe('SPAN');
    expect(box.getAttribute('aria-hidden')).toBe('true');
    expect(box.dataset.ovBrand).toBe('postgresql');
    expect(box.dataset.ovSize).toBe('20');
    expect(box.querySelector('svg')).toBeNull();
    const images = [...box.querySelectorAll('img')];
    expect(images.map((image) => image.getAttribute('src'))).toEqual([BRAND_MARKS.postgresql.onDark, BRAND_MARKS.postgresql.onLight]);
    for (const image of images) {
      expect(image.getAttribute('alt')).toBe('');
      expect(image.getAttribute('width')).toBe('16');
      expect(image.getAttribute('height')).toBe('16');
    }

    for (const attribute of ['role', 'aria-label', 'title', 'tabindex', 'style']) {
      expect(box.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('draws the mark at 20 px in a tile of 24 and at 16 px in the other two, as a glyph is drawn', () => {
    for (const [size, side] of [[16, '16'], [20, '16'], [24, '20']] as const) {
      const { container, unmount } = render(<BrandMark brand="postgresql" icon="database" size={size} />);
      expect((container.firstElementChild as HTMLElement).dataset.ovSize).toBe(String(size));
      expect(container.querySelector('img')?.getAttribute('width')).toBe(side);
      unmount();
    }
  });

  it('draws the tile of the glyph, in its hue and size, for a brand the kit has no mark of and for no brand', () => {
    for (const brand of ['unlisted-brand', 'POSTGRESQL', '', 'toString', undefined]) {
      const { container, unmount } = render(<BrandMark brand={brand} icon="database" tone="teal" size={24} />);
      const tile = container.firstElementChild as HTMLElement;
      expect(tile.querySelector('img'), String(brand)).toBeNull();
      expect(tile.querySelector('svg')?.getAttribute('data-ov-glyph'), String(brand)).toBe('database');
      expect(tile.dataset.ovTone, String(brand)).toBe('teal');
      expect(tile.dataset.ovSize, String(brand)).toBe('24');
      unmount();
    }
  });

  it('passes data-* attributes and nothing else to the element', () => {
    const props = { 'data-testid': 'mark', className: 'x', style: { color: 'red' } } as unknown as Record<`data-${string}`, string>;
    for (const brand of ['postgresql', undefined]) {
      const { getByTestId, unmount } = render(<BrandMark brand={brand} icon="database" {...props} />);
      const element = getByTestId('mark');
      expect(element.getAttribute('style')).toBeNull();
      expect(element.className).not.toContain('x');
      unmount();
    }
  });

  it('knows its ids: every registered id, and no other string', () => {
    expect([...BRAND_MARK_IDS].sort()).toEqual(['kubernetes', 'postgresql']);
    for (const id of BRAND_MARK_IDS) {
      expect(isBrandMarkId(id)).toBe(true);
    }

    for (const id of ['', 'unlisted-brand', 'Postgresql', 'toString', 'constructor', '__proto__', 1, undefined, null]) {
      expect(isBrandMarkId(id), String(id)).toBe(false);
    }
  });

  it('has an example for each state the docs show', () => {
    expect(Object.keys(examples).sort()).toEqual(['Mark', 'Marks', 'Sizes', 'WithoutMark']);
  });
});

describe('the brand of a manifest\'s icon', () => {
  it('is the brand whose product the manifest names, by the Simple Icons name a plugin.yaml writes', () => {
    expect(brandMarkOfIconName('SiKubernetes')).toBe('kubernetes');
    expect(brandMarkOfIconName('SiPostgresql')).toBe('postgresql');
  });

  it('is none for a name of another brand, of another icon set, of another case, and for what is no name', () => {
    for (const name of ['SiDocker', 'LuBox', 'sikubernetes', 'SiKubernetes ', '', undefined, null, 7]) {
      expect(brandMarkOfIconName(name), String(name)).toBeUndefined();
    }
  });

  it('gives every registered mark a name: Si and the brand\'s own spelling, which no other mark has', () => {
    const names = BRAND_MARK_IDS.map((id) => `Si${id[0]?.toUpperCase() ?? ''}${id.slice(1)}`);
    expect(names.map(brandMarkOfIconName)).toEqual([...BRAND_MARK_IDS]);
  });
});

describe('the artwork', () => {
  it('has a record for every registered mark, and for no other', () => {
    expect(Object.keys(ARTWORK).sort()).toEqual([...BRAND_MARK_IDS].sort());
  });

  for (const id of Object.keys(ARTWORK) as BrandMarkId[]) {
    const { source, guideline, files } = ARTWORK[id];

    it(`${id}: every file is byte for byte the owner's, and the images draw exactly those files`, async () => {
      const images: string[] = [];
      for (const [file, hash] of Object.entries(files)) {
        const bytes = await readFile(path.join(here, 'artwork', file));
        expect(sha256(bytes), file).toBe(hash);
        images.push(`data:image/svg+xml,${encodeURIComponent(bytes.toString('utf8'))}`);
      }

      expect([...new Set(images)].sort()).toEqual([...new Set([BRAND_MARKS[id].onLight, BRAND_MARKS[id].onDark])].sort());
    });

    it(`${id}: the NOTICE names the source, the guideline and the sha256 of each file, and carries the owner's attribution`, async () => {
      const notice = await read(path.join(kitRoot, 'NOTICE'));
      expect(notice).toContain(source);
      expect(notice).toContain(guideline);
      for (const [file, hash] of Object.entries(files)) {
        expect(notice, file).toContain(file);
        expect(notice, file).toContain(hash);
      }
    });

    it(`${id}: the docs note has the source, the guideline and the sha256 of each file, and the rules followed`, async () => {
      const note = await read(path.join(docsRoot, `${id}.md`));
      expect(note).toContain(source);
      expect(note).toContain(guideline);
      for (const [file, hash] of Object.entries(files)) {
        expect(note, file).toContain(file);
        expect(note, file).toContain(hash);
      }

      expect(note).toMatch(/^## Rules followed$/m);
    });
  }

  it('every docs note is of a registered mark: a brand is excluded in the README, never half-added', async () => {
    const { readdir } = await import('node:fs/promises');
    const notes = (await readdir(docsRoot)).filter((name) => name.endsWith('.md') && name !== 'README.md').map((name) => name.slice(0, -3));
    expect(notes.sort()).toEqual([...BRAND_MARK_IDS].sort());
  });
});

describe('the themes', () => {
  it('show the version for a light surface in exactly the themes whose colour scheme is light', async () => {
    const css = await read(path.join(here, 'BrandMark.module.css'));
    const shown = new Set([...css.matchAll(/\[data-ov-theme='([a-z-]+)'\]/g)].map((match) => match[1]));
    expect([...shown].sort()).toEqual(THEMES.filter((theme) => theme.scheme === 'light').map((theme) => theme.id).sort());
  });
});
