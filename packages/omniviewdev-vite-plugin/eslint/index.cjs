const { noBackgroundFetchContentReset } = require("./background-fetch.cjs");
const { noNativeSelect } = require("./native-select.cjs");

const rules = {
  "no-background-fetch-content-reset": noBackgroundFetchContentReset,
  "no-native-select-in-plugin-views": noNativeSelect,
};

exports.viewGuards = function viewGuards({ files, ignores = [] }) {
  return {
    name: "plugin-view-guards",
    files,
    ignores,
    plugins: { "plugin-view": { rules } },
    rules: Object.fromEntries(Object.keys(rules).map((name) => [`plugin-view/${name}`, "error"])),
  };
};
