// The guards of a plugin's views, as an Oxlint JS plugin. `../oxlint.json` loads it and turns both rules on.
import { noBackgroundFetchContentReset } from './background-fetch.mjs';
import { noNativeSelect } from './native-select.mjs';

export default {
  meta: { name: 'plugin-view' },
  rules: {
    'no-background-fetch-content-reset': noBackgroundFetchContentReset,
    'no-native-select-in-plugin-views': noNativeSelect,
  },
};
