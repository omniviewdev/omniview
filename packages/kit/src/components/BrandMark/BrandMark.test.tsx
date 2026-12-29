// @vitest-environment jsdom
import { createHash } from 'node:crypto';
import { readdir, readFile } from 'node:fs/promises';
import path from 'node:path';
import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { THEMES } from '../../generated/tokenNames';
import { THEME_DEFINITIONS } from '../../../tokens/themes.ts';
import { BrandMark } from './BrandMark';
import * as examples from './BrandMark.examples';
import {
  BRAND_MARK_IDS,
  BRAND_MARKS,
  BRAND_PLATE,
  brandMarkOfIconName,
  isBrandMarkId,
  type BrandMarkId,
} from './marks';

const here = import.meta.dirname;
const kitRoot = path.resolve(here, '../../..');
const docsRoot = path.resolve(kitRoot, '../../docs/ui-next/brand-marks');
const read = async (file: string) => readFile(file, 'utf8');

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

const surfaces = (scheme: 'light' | 'dark') =>
  THEME_DEFINITIONS.filter((theme) => theme.scheme === scheme).map(
    (theme) => theme.colors['bg-island'],
  );
/** The fills of the drawing a data URL holds (the plate\'s own rectangle is not one of the mark\'s). */
const fillsOf = (url: string) =>
  [
    ...decodeURIComponent(url.slice('data:image/svg+xml,'.length)).matchAll(
      / fill="(#[0-9A-Fa-f]{6})"/g,
    ),
  ].map((match) => (match[1] ?? '').toUpperCase());

/**
 * The files of each mark, the sha256 of each, where the artwork comes from and where the brand states how its mark may be used, and the note in `docs/ui-next/brand-marks/` that holds them. Kubernetes and PostgreSQL are the owner's files, byte for byte;
 * the others are Simple Icons drawings (the path as published) filled with the brand's colour. A mark's artwork is never edited: a changed file fails here.
 */
const ARTWORK: Readonly<
  Record<
    BrandMarkId,
    {
      readonly source: string;
      readonly guideline: string;
      readonly note: string;
      readonly files: Readonly<Record<string, string>>;
    }
  >
> = {
  amazonwebservices: {
    source: 'https://github.com/simple-icons/simple-icons/blob/14.15.0/icons/amazonwebservices.svg',
    guideline: 'https://aws.amazon.com/trademark-guidelines/',
    note: 'simple-icons.md',
    files: {
      'amazonwebservices-light.svg':
        'adf19eba121ba32cafffe6d9363182c5b8e9361dce1f0e9b25ed5affe4bfa287',
      'amazonwebservices-dark.svg':
        '996cc70ee6126dcc8cc83aea82185741132d4329e4c5e6dda41c2d45c24ead5d',
    },
  },
  bitbucket: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/bitbucket.svg',
    guideline: 'https://www.atlassian.com/legal/trademark',
    note: 'simple-icons.md',
    files: {
      'bitbucket-light.svg': 'b9cce8ed464148f079ead3c009722cb29a8493405201db32432e6b9882311936',
      'bitbucket-dark.svg': 'ce80a0ba7b843617ce0996fe9951148c1ea454c331d2909bdccb9bdcd88525f0',
    },
  },
  cloudflare: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/cloudflare.svg',
    guideline: 'https://www.cloudflare.com/trademark/',
    note: 'simple-icons.md',
    files: { 'cloudflare.svg': '696470e1f30270f8ee10020f31325cfe0b47b99e0ec725c30253d2d80d3b607b' },
  },
  digitalocean: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/digitalocean.svg',
    guideline: 'https://www.digitalocean.com/legal/trademark-usage-guidelines',
    note: 'simple-icons.md',
    files: {
      'digitalocean.svg': 'cb54407c10ecd32ba8455bd3c49a2fed4576618cd1cbf348d7258819a5721f04',
    },
  },
  docker: {
    source: 'https://github.com/simple-icons/simple-icons/blob/15.0.0/icons/docker.svg',
    guideline: 'https://www.docker.com/legal/trademark-guidelines/',
    note: 'simple-icons.md',
    files: { 'docker.svg': '1a0c7118737297f3e4e9fe2cedde4651aa7be358b53f0a72d58d3cdada4854a7' },
  },
  git: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/git.svg',
    guideline: 'https://git-scm.com/about/trademark',
    note: 'simple-icons.md',
    files: { 'git.svg': 'ff9dd7003a5f06c7122871bbdb0c64a2f8a0778cc77258156c3b9cf243318e8b' },
  },
  github: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/github.svg',
    guideline: 'https://brand.github.com/foundations/logo',
    note: 'simple-icons.md',
    files: {
      'github-light.svg': 'd9faea51afcd8fcea4c4ce6cedad47ed3cd28ee2a80b80d88083b27dd4ef7f83',
      'github-dark.svg': '343cf3c4b8029304c267eb3d90025e739abffd6c4fbeca83c559bb9bb5abbd5d',
    },
  },
  gitlab: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/gitlab.svg',
    guideline:
      'https://handbook.gitlab.com/handbook/marketing/brand-experience/trademark-guidelines/',
    note: 'simple-icons.md',
    files: { 'gitlab.svg': 'c0c1c49b2525cc0496f9343300dbb3e2abd3ae0bb2ef66504e59f55a432a5646' },
  },
  googlecloud: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/googlecloud.svg',
    guideline:
      'https://services.google.com/fh/files/misc/external_customer_co_branding_eligibility.pdf',
    note: 'simple-icons.md',
    files: {
      'googlecloud.svg': '870de3026e13979bba41f47193dd0e58f81f47a9981f8b2923c729f5dbb60759',
    },
  },
  heroku: {
    source: 'https://github.com/simple-icons/simple-icons/blob/15.0.0/icons/heroku.svg',
    guideline: 'https://www.heroku.com/policy/trademark/',
    note: 'simple-icons.md',
    files: {
      'heroku-light.svg': '1d2f3321a74557e65beb421b55b5f1c56b91fea32acacbcb545d114c782cdf6a',
      'heroku-dark.svg': '14a3fe88028fb9cf5efb714431fbe46efe674974c1f0fc29c3576eec5106f786',
    },
  },
  linode: {
    source: 'https://github.com/simple-icons/simple-icons/blob/8.15.0/icons/linode.svg',
    guideline: 'https://www.akamai.com/newsroom/media-resources',
    note: 'simple-icons.md',
    files: { 'linode.svg': '4e84b818ae55d7ef875a87e80f4b9b6c9086b73d42c6eacd8b5dd20b36791d75' },
  },
  microsoftazure: {
    source: 'https://github.com/simple-icons/simple-icons/blob/9.21.0/icons/microsoftazure.svg',
    guideline: 'https://www.microsoft.com/legal/intellectualproperty/Trademarks',
    note: 'simple-icons.md',
    files: {
      'microsoftazure.svg': '7f4366691cd1a09c10245dbe908aa53ecd92ae8b4d56d01555ed7efc87451b15',
    },
  },
  microsoftsqlserver: {
    source: 'https://github.com/simple-icons/simple-icons/blob/9.21.0/icons/microsoftsqlserver.svg',
    guideline: 'https://www.microsoft.com/legal/intellectualproperty/Trademarks',
    note: 'simple-icons.md',
    files: {
      'microsoftsqlserver-light.svg':
        '225c743328cba1049bf579acafd017b7b17073953df8b112b25e2213b9bc5dde',
      'microsoftsqlserver-dark.svg':
        '686b259fa6176a81c01672f251927fe5822af6750c99d4238ed075dcd39592a2',
    },
  },
  mongodb: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/mongodb.svg',
    guideline: 'https://www.mongodb.com/legal/trademark-usage-guidelines',
    note: 'simple-icons.md',
    files: { 'mongodb.svg': 'e2d8dea13d78a744a862ca27e210754ebe9424ba30788f4c19ea6623f63c9d52' },
  },
  mysql: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/mysql.svg',
    guideline: 'https://www.mysql.com/about/legal/logos.html',
    note: 'simple-icons.md',
    files: { 'mysql.svg': '27b60ef74ac7888416e13ec43eff283130eab2cffb2ff830a30b5f979022fa0e' },
  },
  redis: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/redis.svg',
    guideline: 'https://redis.io/legal/trademark-policy/',
    note: 'simple-icons.md',
    files: { 'redis.svg': 'ed4d09fdf98f4eb16da8f3f8ec3ecf52474185fd9278e57fb9d8e5fcc22991cb' },
  },
  vault: {
    source: 'https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/vault.svg',
    guideline: 'https://www.hashicorp.com/trademark-policy',
    note: 'simple-icons.md',
    files: {
      'vault-light.svg': '7d49e12288f774e94b3557e2c52829b79360e19717868b5a5453806b71bb7174',
      'vault-dark.svg': 'a610d1e25a5d6ff4a373d079a93f8501aa968bfc4a7e72201811ff8dd13c0b7d',
    },
  },
  kubernetes: {
    source: 'https://github.com/cncf/artwork/tree/main/projects/kubernetes',
    guideline: 'https://github.com/kubernetes/kubernetes/blob/master/logo/usage_guidelines.md',
    note: 'kubernetes.md',
    files: {
      'kubernetes-icon-color.svg':
        'ff5427cfeeff39e82834ab1b4fe3ed61fc08596225a17eed56adc04f7cc1f712',
    },
  },
  postgresql: {
    source: 'https://wiki.postgresql.org/wiki/Logo',
    guideline: 'https://www.postgresql.org/about/policies/trademarks/',
    note: 'postgresql.md',
    files: {
      'PostgreSQL_logo.1color_blue.svg':
        'ecb961c8aa4a3c70a1ebdcc538992c13c3874aec00baa5598e0421f3d632f6c0',
      'PostgreSQL_logo.1color_white.svg':
        '485f67262d0ed5938878e84fa36b55d2a8683b7acdd0344f9211d71f8e0b7eff',
    },
  },
};

const sha256 = (bytes: Uint8Array) => createHash('sha256').update(bytes).digest('hex');

describe('BrandMark', () => {
  it("draws the mark of a known brand: a hidden box with the owner's two versions, whatever the glyph and the tone it is given", () => {
    const { container } = render(<BrandMark brand="postgresql" icon="database" tone="teal" />);
    const box = container.firstElementChild as HTMLElement;
    expect(box.tagName).toBe('SPAN');
    expect(box.getAttribute('aria-hidden')).toBe('true');
    expect(box.dataset.ovBrand).toBe('postgresql');
    expect(box.dataset.ovSize).toBe('20');
    expect(box.querySelector('svg')).toBeNull();
    const images = [...box.querySelectorAll('img')];
    expect(images.map((image) => image.getAttribute('src'))).toEqual([
      BRAND_MARKS.postgresql.onDark,
      BRAND_MARKS.postgresql.onLight,
    ]);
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
    for (const [size, side] of [
      [16, '16'],
      [20, '16'],
      [24, '20'],
    ] as const) {
      const { container, unmount } = render(
        <BrandMark brand="postgresql" icon="database" size={size} />,
      );
      expect((container.firstElementChild as HTMLElement).dataset.ovSize).toBe(String(size));
      expect(container.querySelector('img')?.getAttribute('width')).toBe(side);
      unmount();
    }
  });

  it('draws the tile of the glyph, in its hue and size, for a brand the kit has no mark of and for no brand', () => {
    for (const brand of ['unlisted-brand', 'POSTGRESQL', '', 'toString', undefined]) {
      const { container, unmount } = render(
        <BrandMark brand={brand} icon="database" tone="teal" size={24} />,
      );
      const tile = container.firstElementChild as HTMLElement;
      expect(tile.querySelector('img'), String(brand)).toBeNull();
      expect(tile.querySelector('svg')?.getAttribute('data-ov-glyph'), String(brand)).toBe(
        'database',
      );
      expect(tile.dataset.ovTone, String(brand)).toBe('teal');
      expect(tile.dataset.ovSize, String(brand)).toBe('24');
      unmount();
    }
  });

  it('passes data-* attributes and nothing else to the element', () => {
    const props = {
      'data-testid': 'mark',
      className: 'x',
      style: { color: 'red' },
    } as unknown as Record<`data-${string}`, string>;
    for (const brand of ['postgresql', undefined]) {
      const { getByTestId, unmount } = render(
        <BrandMark brand={brand} icon="database" {...props} />,
      );
      const element = getByTestId('mark');
      expect(element.getAttribute('style')).toBeNull();
      expect(element.className).not.toContain('x');
      unmount();
    }
  });

  it('knows its ids: every registered id, and no other string', () => {
    expect([...BRAND_MARK_IDS].sort()).toEqual([...Object.keys(ARTWORK)].sort());
    for (const id of BRAND_MARK_IDS) {
      expect(isBrandMarkId(id)).toBe(true);
    }

    for (const id of [
      '',
      'unlisted-brand',
      'Postgresql',
      'toString',
      'constructor',
      '__proto__',
      1,
      undefined,
      null,
    ]) {
      expect(isBrandMarkId(id), String(id)).toBe(false);
    }
  });

  it('has an example for each state the docs show', () => {
    expect(Object.keys(examples).sort()).toEqual(['Mark', 'Marks', 'Sizes', 'WithoutMark']);
  });
});

describe("the brand of a manifest's icon", () => {
  it('is the brand whose product the manifest names, by the Simple Icons name a plugin.yaml writes', () => {
    expect(brandMarkOfIconName('SiKubernetes')).toBe('kubernetes');
    expect(brandMarkOfIconName('SiPostgresql')).toBe('postgresql');
    expect(brandMarkOfIconName('SiAmazonwebservices')).toBe('amazonwebservices');
    expect(brandMarkOfIconName('SiVault')).toBe('vault');
  });

  it('is none for a name of another brand, of another icon set, of another case, and for what is no name', () => {
    for (const name of [
      'SiAmazonaws',
      'SiTerraform',
      'LuBox',
      'sikubernetes',
      'SiKubernetes ',
      '',
      undefined,
      null,
      7,
    ]) {
      expect(brandMarkOfIconName(name), String(name)).toBeUndefined();
    }
  });

  it("gives every registered mark a name: Si and the brand's own spelling, which no other mark has", () => {
    const names = BRAND_MARK_IDS.map((id) => `Si${id[0]?.toUpperCase() ?? ''}${id.slice(1)}`);
    expect(names.map(brandMarkOfIconName)).toEqual([...BRAND_MARK_IDS]);
  });
});

describe('the artwork', () => {
  it('has a record for every registered mark, and for no other', () => {
    expect(Object.keys(ARTWORK).sort()).toEqual([...BRAND_MARK_IDS].sort());
  });

  for (const id of Object.keys(ARTWORK) as BrandMarkId[]) {
    const { source, guideline, note: noteFile, files } = ARTWORK[id];

    it(`${id}: every file is the pinned artwork, and the images draw exactly those files`, async () => {
      const images: string[] = [];
      for (const [file, hash] of Object.entries(files)) {
        const bytes = await readFile(path.join(here, 'artwork', file));
        expect(sha256(bytes), file).toBe(hash);
        images.push(`data:image/svg+xml,${encodeURIComponent(bytes.toString('utf8'))}`);
      }

      expect([...new Set(images)].sort()).toEqual(
        [...new Set([BRAND_MARKS[id].onLight, BRAND_MARKS[id].onDark])].sort(),
      );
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
      const note = await read(path.join(docsRoot, noteFile));
      expect(note).toContain(source);
      expect(note).toContain(guideline);
      for (const [file, hash] of Object.entries(files)) {
        expect(note, file).toContain(file);
        expect(note, file).toContain(hash);
      }

      expect(note).toMatch(/^## Rules followed$/m);
    });
  }

  it('every docs note is of a registered mark: a brand is never half-added', async () => {
    const notes = (await readdir(docsRoot))
      .filter((name) => name.endsWith('.md') && name !== 'README.md')
      .sort();
    expect(notes).toEqual([...new Set(Object.values(ARTWORK).map((record) => record.note))].sort());
  });

  it("draws the lettering of the Amazon mark by the theme and its smile in the brand's orange on both", () => {
    const fills = (url: string) =>
      [...decodeURIComponent(url).matchAll(/fill="(#[0-9A-F]{6})"/g)].map((match) => match[1]);
    expect(fills(BRAND_MARKS.amazonwebservices.onLight)).toEqual(['#232F3E', '#FF9900']);
    expect(fills(BRAND_MARKS.amazonwebservices.onDark)).toEqual(['#FFFFFF', '#FF9900']);
  });

  it('never draws a mark beside a name in a colour that disappears into the surface it is drawn on: each version keeps a contrast of 1.9 or more with the island of every theme of its scheme', () => {
    for (const [id, record] of Object.entries(ARTWORK)) {
      if (record.note !== 'simple-icons.md') {
        continue;
      }

      const artwork = BRAND_MARKS[id as BrandMarkId];
      for (const [scheme, url] of [
        ['light', artwork.onLight],
        ['dark', artwork.onDark],
      ] as const) {
        for (const fill of fillsOf(url)) {
          for (const surface of surfaces(scheme)) {
            expect(
              contrast(fill, surface),
              `${id} on ${scheme}: ${fill} on ${surface}`,
            ).toBeGreaterThanOrEqual(1.9);
          }
        }
      }
    }
  });

  it("keeps every mark of the icon-only rail at a contrast of 3 or more: it is drawn on a plate, and so meets neither the rail's fill, nor the pointer's, nor the accent fill of the open place, in any theme", () => {
    // The owners' own files carry their colours in classes: the colour of the Kubernetes heptagon and of the PostgreSQL square.
    const owners: Readonly<Record<string, readonly string[]>> = {
      kubernetes: ['#326CE5'],
      postgresql: ['#4169E1'],
    };
    for (const id of BRAND_MARK_IDS) {
      const fills = owners[id] ?? fillsOf(BRAND_MARKS[id].onDark);
      expect(fills.length, id).toBeGreaterThan(0);
      for (const fill of fills) {
        expect(contrast(fill, BRAND_PLATE), `${id}: ${fill} on the plate`).toBeGreaterThanOrEqual(
          3,
        );
      }

      const plate = decodeURIComponent(BRAND_MARKS[id].onPlate.slice('data:image/svg+xml,'.length));
      expect(plate, id).toContain(`fill="${BRAND_PLATE}"`);
      expect(plate, id).toContain(BRAND_MARKS[id].onDark);
    }
  });

  it('draws the white version of SQL Server on a dark surface and the dolphin alone for MySQL', () => {
    expect(fillsOf(BRAND_MARKS.microsoftsqlserver.onDark)).toEqual(['#FFFFFF']);
    expect(fillsOf(BRAND_MARKS.microsoftsqlserver.onLight)).toEqual(['#CC2927']);
    const dolphin = decodeURIComponent(
      BRAND_MARKS.mysql.onLight.slice('data:image/svg+xml,'.length),
    );
    expect(dolphin.match(/ d="/g)).toHaveLength(1);
    expect(dolphin).toContain('viewBox="14.15 3.75 9.95 9.95"');
  });
});

describe('the themes', () => {
  it('show the version for a light surface in exactly the themes whose colour scheme is light', async () => {
    const css = await read(path.join(here, 'BrandMark.module.css'));
    const shown = new Set(
      [...css.matchAll(/\[data-ov-theme='([a-z-]+)'\]/g)].map((match) => match[1]),
    );
    expect([...shown].sort()).toEqual(
      THEMES.filter((theme) => theme.scheme === 'light')
        .map((theme) => theme.id)
        .sort(),
    );
  });
});
