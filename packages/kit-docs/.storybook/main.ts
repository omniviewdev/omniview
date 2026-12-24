import type { StorybookConfig } from '@storybook/react-vite';
import { writeStories } from '../scripts/stories.ts';

writeStories(new URL('../', import.meta.url));

const config: StorybookConfig = {
  framework: { name: '@storybook/react-vite', options: { builder: { configLoader: 'runner' } } },
  stories: ['../stories/generated/*.stories.ts'],
  typescript: { reactDocgen: false },
  viteFinal(config, { configType }) {
    if (configType === 'PRODUCTION') config.base = './';
    // The stories use nothing of public/, which is the docs' data (tens of MB); without this the build copies it into every deploy of Storybook.
    config.publicDir = false;
    return config;
  },
};

export default config;
