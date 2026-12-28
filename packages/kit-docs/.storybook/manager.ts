import { createElement } from 'react';
import { Button } from 'storybook/internal/components';
import { addons, types, useParameter } from 'storybook/manager-api';
import { create } from 'storybook/theming/create';

// Storybook is served from <site>/storybook/, at the root or under a preview's /pr-N/, so the docs are one level up.
const docs = '../';

// The mark of the docs header, in the accent of Void, Kit's default theme.
const mark =
  "<svg xmlns='http://www.w3.org/2000/svg' width='160' height='28' viewBox='0 0 160 28' fill='none'>" +
  "<path d='M4 7.5h20v13H4zM13.9 7.5v13M4 13.8h9.9' stroke='%233871E1' stroke-width='1.5' stroke-linejoin='round'/>" +
  "<text x='34' y='19' fill='%23D1D3D9' font-family='Inter, -apple-system, system-ui, sans-serif' font-size='15' font-weight='600'>Omniview Kit</text></svg>";

// Void's own values (packages/kit/tokens/themes.ts), so that the manager sits with the docs and the examples.
addons.setConfig({
  // No story has args, actions or a play function, so every panel of the bottom bar is empty: it stays closed (key A opens it).
  showPanel: false,
  theme: create({
    base: 'dark',
    brandTitle: 'Omniview Kit',
    brandUrl: docs,
    brandTarget: '_self',
    brandImage: `data:image/svg+xml,${mark}`,
    colorPrimary: '#3871E1',
    colorSecondary: '#3871E1',
    appBg: '#26282C',
    appContentBg: '#191A1C',
    appPreviewBg: '#191A1C',
    appBorderColor: '#33353B',
    barBg: '#212326',
    barTextColor: '#9FA2A8',
    barSelectedColor: '#D1D3D9',
    textColor: '#D1D3D9',
    textMutedColor: '#9FA2A8',
    inputBorder: '#707378',
    fontBase: "'Int UI Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif",
    fontCode: "'Int UI Mono', monospace",
  }),
});

interface KitDocs {
  slug: string;
}

/** The page of the docs for the part whose story is on screen; the stories of no part (there are none now) open the docs' home. */
function DocsLink() {
  const part = useParameter<KitDocs | undefined>('kitDocs', undefined);
  const href = part ? `${docs}components/${part.slug}/` : docs;
  return createElement(
    Button,
    { asChild: true, size: 'small', variant: 'ghost' },
    createElement('a', { href, target: '_self' }, 'Docs ↗'),
  );
}

addons.register('kit-docs', () => {
  addons.add('kit-docs/link', {
    type: types.TOOL,
    title: 'Docs',
    match: ({ viewMode }) => viewMode === 'story',
    render: DocsLink,
  });
});
