import js from '@eslint/js';
import globals from 'globals';

// ESLint nie widzi użycia komponentu w JSX, więc no-unused-vars zgłaszałby je jako nieużywane.
const jsxPlugin = {
  rules: {
    'uses-vars': {
      create: (context) => ({
        JSXOpeningElement(node) {
          let name = node.name;
          while (name.type === 'JSXMemberExpression') name = name.object;
          if (name.type === 'JSXIdentifier') context.sourceCode.markVariableAsUsed(name.name, node);
        }
      })
    }
  }
};

export default [
  js.configs.recommended,
  {
    files: ['web/src/**/*.{js,jsx}'],
    plugins: { jsx: jsxPlugin },
    languageOptions: {
      parserOptions: { ecmaFeatures: { jsx: true } },
      ecmaVersion: 2022,
      sourceType: 'module',
      globals: {
        ...globals.browser,
        ...globals.worker
      }
    },
    rules: {
      'no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrorsIgnorePattern: '^_' }],
      'no-empty': ['error', { allowEmptyCatch: true }],
      'no-undef': 'error',
      'eqeqeq': ['warn', 'smart'],
      'jsx/uses-vars': 'error'
    }
  },
  {
    files: ['tests/unit/**/*.js'],
    languageOptions: {
      ecmaVersion: 2022,
      sourceType: 'module',
      globals: {
        ...globals.browser,
        ...globals.node
      }
    },
    rules: {
      'no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrorsIgnorePattern: '^_' }]
    }
  }
];
