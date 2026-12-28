import { describe, it } from 'node:test';
import { RuleTester } from 'oxlint/plugins-dev';
import { noNativeSelect } from './native-select.mjs';

RuleTester.describe = describe;
RuleTester.it = it;
new RuleTester({ eslintCompat: true, languageOptions: { parserOptions: { lang: 'jsx' } } }).run(
  'no-native-select-in-plugin-views',
  noNativeSelect,
  {
    valid: ['<Select />', '<kit.select />', "<input type='search' />"],
    invalid: ['<select />', '<select multiple><option>Pods</option></select>'].map((code) => ({
      code,
      errors: [{ messageId: 'native', column: 2, endColumn: 8 }],
    })),
  },
);
