import { describe, it } from "node:test";
import { RuleTester } from "eslint";
import { noNativeSelect } from "./native-select.cjs";

RuleTester.describe = describe;
RuleTester.it = it;
new RuleTester({ languageOptions: { parserOptions: { ecmaFeatures: { jsx: true } } } }).run("no-native-select-in-plugin-views", noNativeSelect, {
  valid: ["<Select />", "<kit.select />", "<input type='search' />"],
  invalid: ["<select />", "<select multiple><option>Pods</option></select>"].map(code => ({ code, errors: [{ messageId: "native", column: 2, endColumn: 8 }] })),
});
