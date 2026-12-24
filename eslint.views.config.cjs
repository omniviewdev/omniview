'use strict';

const { viewGuards } = require('./packages/omniviewdev-vite-plugin/eslint/index.cjs');

module.exports = [{
  ...viewGuards({
    files: ['ui-next/**/*.{js,jsx,ts,tsx}'],
    ignores: ['**/*.test.*', '**/*.spec.*', '**/*.stories.*', '**/__tests__/**'],
  }),
  languageOptions: { parser: require('@typescript-eslint/parser'), parserOptions: { ecmaFeatures: { jsx: true } } },
}];
