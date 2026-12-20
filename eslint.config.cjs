'use strict';

// Names that are not plain identifiers have their shape set by something else:
// HTTP headers (`Retry-After`), Monaco theme tokens (`editor.foreground`),
// resource keys (`core::v1::Pod`), OTel attributes (`service.name`), module
// specifiers (`@omniviewdev/runtime`), regex lookup tables. Skip them.
const identifierOnly = {
  regex: '[^A-Za-z0-9_$]|^[0-9]',
  match: false,
};

const namingConventionRule = {
  '@typescript-eslint/naming-convention': [
    'error',
    {
      /// selector: ['variableLike', 'memberLike', 'property', 'method'],
      // Note: Leaving out `parameter` and `typeProperty` because of the mentioned known issues.
      // Note: We are intentionally leaving out `enumMember` as it's usually pascal-case or upper-snake-case.
      selector: [
        'variable',
        'function',
        'classProperty',
        'parameterProperty',
        'classMethod',
        'objectLiteralMethod',
        'typeMethod',
        'accessor',
      ],
      // StrictPascalCase covers React components and contexts, which also
      // live in .ts files.
      format: ['camelCase', 'UPPER_CASE', 'StrictPascalCase'],
      // We allow double underscore because of GraphQL type names and some React names.
      leadingUnderscore: 'allowSingleOrDouble',
      trailingUnderscore: 'allow',
      filter: identifierOnly,
    },
    {
      // Object literals also build wire payloads for the Go backend, whose
      // JSON fields are snake_case (`resource_key`, `tail_lines`).
      selector: 'objectLiteralProperty',
      format: ['camelCase', 'UPPER_CASE', 'StrictPascalCase', 'snake_case'],
      leadingUnderscore: 'allowSingleOrDouble',
      trailingUnderscore: 'allow',
      filter: identifierOnly,
    },
    {
      selector: 'typeLike',
      format: ['StrictPascalCase'],
    },
    {
      // Interface name should not be prefixed with `I`.
      selector: 'interface',
      filter: /^(?!I)[A-Z]/.source,
      format: ['StrictPascalCase'],
    },
    {
      // Type parameter name should either be `T` or a descriptive name
      // (`TValue`, `TContext`).
      selector: 'typeParameter',
      filter: /^T$|^[A-Z][a-zA-Z]+$/.source,
      format: ['PascalCase'],
    },
  ],
};

const parser = require('@typescript-eslint/parser');
const ts = require('@typescript-eslint/eslint-plugin');
const app = [
  'ui/**/*.{ts,tsx}',
  'ui-next/**/*.{ts,tsx}',
  'consent-ui/**/*.{ts,tsx}',
  'packages/kit/{src,tokens,scripts}/**/*.{ts,tsx}',
  'packages/omniviewdev-runtime/pages-v1/**/*.d.ts',
];
const tools = ['packages/omniviewdev-vite-plugin/src/**/*.ts', 'e2e/tests/**/*.ts', 'e2e/playwright.config.ts'];
const syntax = [
  {
    // Linked plugins lint their compiler-owned source in their own repositories.
    files: [
      'ui/**/*.{js,jsx,ts,tsx,mjs,cjs,mts,cts}',
      'ui-next/**/*.{js,jsx,ts,tsx,mjs,cjs,mts,cts}',
      'consent-ui/**/*.{js,jsx,ts,tsx,mjs,cjs,mts,cts}',
      'bench/**/*.{js,jsx,ts,tsx,mjs,cjs,mts,cts}',
      'packages/*/src/**/*.{js,jsx,ts,tsx,mjs,cjs,mts,cts}',
    ],
    ignores: ['**/*.test.*', '**/*.spec.*', '**/*.stories.*', '**/test-setup.*', '**/__tests__/**'],
    languageOptions: {
      parser: require('@typescript-eslint/parser'),
      parserOptions: { ecmaFeatures: { jsx: true } },
    },
    plugins: { 'react-hooks': require('eslint-plugin-react-hooks') },
    rules: {
      // Keep the upstream hook analysis. Oxlint runs the compiler diagnostics
      // with fixed defaults; this project supplies no compiler or gating options.
      'react-hooks/rules-of-hooks': 'error',
      'react-hooks/exhaustive-deps': 'warn',
    },
  },
  {
    files: [...app, ...tools],
    languageOptions: { parser, parserOptions: { ecmaFeatures: { jsx: true } } },
    plugins: { '@typescript-eslint': ts, '@stylistic': require('@stylistic/eslint-plugin') },
    rules: {
      // Filtered identifier selectors take precedence over type selectors. Naming is file-local.
      ...namingConventionRule,
      '@stylistic/brace-style': [
        'error',
        '1tbs',
        {
          allowSingleLine: false,
        },
      ],
      '@stylistic/comma-dangle': ['error', 'always-multiline'],
      '@stylistic/comma-spacing': [
        'error',
        {
          before: false,
          after: true,
        },
      ],
      '@stylistic/function-call-spacing': ['error', 'never'],
      '@stylistic/indent': [
        'error',
        2,
        {
          SwitchCase: 1,
        },
      ],
      '@stylistic/keyword-spacing': 'error',
      '@stylistic/lines-between-class-members': [
        'error',
        'always',
        {
          // Workaround to allow class fields to not have lines between them.
          // TODO: Get ESLint to add an option to ignore class fields.
          exceptAfterSingleLine: true,
        },
      ],
      '@stylistic/member-delimiter-style': [
        'error',
        {
          multiline: {
            delimiter: 'semi',
            requireLast: true,
          },
          singleline: {
            delimiter: 'semi',
            requireLast: false,
          },
        },
      ],
      '@typescript-eslint/member-ordering': [
        'error',
        {
          default: [
            'signature',
  
            'public-static-field',
            'public-static-method',
  
            'protected-static-field',
            'protected-static-method',
  
            'private-static-field',
            'private-static-method',
  
            'static-field',
            'static-method',
  
            'public-decorated-field',
            'public-instance-field',
            'public-abstract-field',
            'public-field',
  
            'protected-decorated-field',
            'protected-instance-field',
            'protected-abstract-field',
            'protected-field',
  
            'private-decorated-field',
            'private-instance-field',
            'private-field',
  
            'instance-field',
            'abstract-field',
            'decorated-field',
            'field',
  
            'public-constructor',
            'protected-constructor',
            'private-constructor',
            'constructor',
  
            'public-decorated-method',
            'public-instance-method',
            'public-abstract-method',
            'public-method',
  
            'protected-decorated-method',
            'protected-instance-method',
            'protected-abstract-method',
            'protected-method',
  
            'private-decorated-method',
            'private-instance-method',
            'private-method',
  
            'instance-method',
            'abstract-method',
            'decorated-method',
            'method',
          ],
        },
      ],
      '@stylistic/no-extra-semi': 'error',
      '@stylistic/object-curly-spacing': ['error', 'always'],
      '@stylistic/padding-line-between-statements': [
        'error',
        {
          blankLine: 'always',
          prev: 'multiline-block-like',
          next: '*',
        },
      ],
      '@stylistic/quotes': ['error', 'single'],
      '@stylistic/space-before-function-paren': [
        'error',
        {
          anonymous: 'always',
          named: 'never',
          asyncArrow: 'always',
        },
      ],
      '@stylistic/space-infix-ops': 'error',
      '@stylistic/semi': ['error', 'always'],
      '@stylistic/space-before-blocks': ['error', 'always'],
      '@stylistic/type-annotation-spacing': 'error',
    },
  },
  {
    files: ['ui/features/builtinplugins/grafana/**/*.tsx'],
    ignores: ['**/*.test.*', '**/*.stories.*'],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector: 'JSXOpeningElement[name.type="JSXIdentifier"][name.name=/^(button|input|select|textarea|progress|meter)$/]',
          message: 'Compose @omniviewdev/base-ui controls. Add missing shared capability there instead of a native metrics-view substitute.',
        },
        {
          selector: 'JSXAttribute[name.name="type"][value.value=/^(datetime-local|date|time)$/]',
          message: 'Use the shared date/time components instead of browser-native temporal inputs.',
        },
      ],
    },
  },
  // Guards for the new trees: closed props, no static inline style, no old library, no run-time custom property writes.
  ...require('./packages/kit/eslint/config.cjs'),
  ...require('./eslint.views.config.cjs'),
];

module.exports = [
  { ignores: require('./.oxlintrc.json').ignorePatterns },
  { linterOptions: { reportUnusedDisableDirectives: 'error' } },
  ...syntax,
];
