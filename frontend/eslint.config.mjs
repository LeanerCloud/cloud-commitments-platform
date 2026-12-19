import tsPlugin from '@typescript-eslint/eslint-plugin';
import tsParser from '@typescript-eslint/parser';
import globals from 'globals';

export default [
  { linterOptions: { reportUnusedDisableDirectives: 'off' } },
  { ignores: ['dist/', 'node_modules/', 'webpack.config.js'] },
  ...tsPlugin.configs['flat/recommended'],
  {
    files: ['src/**/*.ts'],
    languageOptions: {
      parser: tsParser,
      ecmaVersion: 2020,
      sourceType: 'module',
      globals: { ...globals.browser, ...globals.jest, ...globals.es2020 },
    },
    rules: {
      '@typescript-eslint/no-explicit-any': 'warn',
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_' }],
      'no-restricted-syntax': ['error', {
        selector: "CallExpression[callee.property.name='replaceState']",
        message: 'Use replaceHistoryUrl (src/utils.ts): a raw replaceState can reset the history entry id that Back/Forward rely on.',
      }],
    },
  },
  {
    files: ['src/utils.ts'],
    rules: { 'no-restricted-syntax': 'off' },
  },
  {
    // Same custom rules as src (recommended defaults would make `any` an error
    // and flag `_x`); the Playwright specs and config run in node, so no
    // browser globals.
    files: ['tests-e2e/**/*.ts', 'playwright.config.ts'],
    languageOptions: { parser: tsParser, ecmaVersion: 2020, sourceType: 'module' },
    rules: {
      '@typescript-eslint/no-explicit-any': 'warn',
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_' }],
    },
  },
  {
    files: ['src/__tests__/**/*.ts'],
    rules: {
      '@typescript-eslint/no-var-requires': 'off',
      '@typescript-eslint/no-require-imports': 'off',
      'no-restricted-syntax': 'off',
    },
  },
];
