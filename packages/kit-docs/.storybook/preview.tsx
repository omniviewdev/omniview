import {
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  DEFAULT_THEME_ID,
  DENSITIES,
  MenuHost,
  TEXT_SIZES,
  THEMES,
  ThemeProvider,
  TooltipHost,
} from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import type { Preview } from '@storybook/react-vite';
import { createRoot } from 'react-dom/client';
import { Stage } from '../src/Stage';

const preview: Preview = {
  beforeAll: () => {
    // Docs pages can render several stories in the same preview document.
    const container = document.createElement('div');
    document.body.append(container);
    const root = createRoot(container);
    root.render(<TooltipHost />);

    function cleanup() {
      window.removeEventListener('pagehide', handlePageHide);
      root.unmount();
      container.remove();
    }

    function handlePageHide(event: PageTransitionEvent) {
      if (!event.persisted) cleanup();
    }

    window.addEventListener('pagehide', handlePageHide);
    return cleanup;
  },
  initialGlobals: {
    theme: DEFAULT_THEME_ID,
    density: DEFAULT_DENSITY,
    textSize: DEFAULT_TEXT_SIZE,
  },
  globalTypes: {
    theme: {
      description: 'Kit theme',
      toolbar: {
        title: 'Theme',
        dynamicTitle: true,
        items: THEMES.map(({ id, name }) => ({ value: id, title: name })),
      },
    },
    density: {
      description: 'Kit density',
      toolbar: {
        title: 'Density',
        dynamicTitle: true,
        items: DENSITIES.map((density) => ({
          value: density,
          title: density === 'comfortable' ? 'Comfortable' : 'Compact',
        })),
      },
    },
    textSize: {
      description: 'Kit text size',
      toolbar: {
        title: 'Text size',
        dynamicTitle: true,
        items: TEXT_SIZES.map((size) => ({ value: size, title: `${size}%` })),
      },
    },
  },
  parameters: {
    // The stage of each story sets how it sits (`parameters.stage`, from the example's layout), as in the page's frames; Storybook adds no padding or centring of its own.
    layout: 'fullscreen',
    // No story has args, so the panel would only say that it has no controls.
    controls: { disable: true },
    options: {
      // Storybook reads storySort statically, so the categories are listed here as content/nav.ts lists them
      // (the generator fails when one is missing). Parts then follow in file order, and QA comes last.
      storySort: {
        order: [
          'Kit',
          [
            'Theming',
            'Layout',
            'Page structure',
            'Text',
            'Actions',
            'Inputs',
            'Pickers',
            'Filters',
            'Tables & lists',
            'Logs & history',
            'Charts & metrics',
            'Status & feedback',
            'Chips & badges',
            'Icons & identity',
            'Navigation',
            'Overlays',
            'Editors',
            'Behaviors & hooks',
          ],
          'QA',
        ],
      },
    },
  },
  decorators: [
    (Story, { globals, parameters }) => (
      <ThemeProvider
        themeId={globals.theme}
        density={DENSITIES.find((density) => density === globals.density) ?? DEFAULT_DENSITY}
        textSize={TEXT_SIZES.find((size) => size === String(globals.textSize)) ?? DEFAULT_TEXT_SIZE}
      >
        <Stage layout={parameters.stage ?? 'centered'}>
          <MenuHost>
            <Story />
          </MenuHost>
        </Stage>
      </ThemeProvider>
    ),
  ],
};

export default preview;
