import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { it } from "node:test";
import parser from "@typescript-eslint/parser";
import { Linter } from "eslint";
import { viewGuards } from "@omniviewdev/vite-plugin/eslint";

const code = `import { useQuery } from '@tanstack/react-query';
  export function View({ id }: { id: string }) {
    const query = useQuery({ queryKey: [id] });
    if (query.isFetching) return null;
    return <select />;
  }`;
const regressions = [
  "plugin-view/no-background-fetch-content-reset",
  "plugin-view/no-native-select-in-plugin-views",
];

function lint(factory, filename) {
  return new Linter().verify(code, [
    { files: ["**/*.tsx"], languageOptions: { parser } },
    factory({ files: ["views/**/*.tsx"], ignores: ["views/generated/**"] }),
  ], filename).map(({ ruleId }) => ruleId);
}

it("reports both regressions through the ESM export without project type information", () => {
  assert.deepEqual(lint(viewGuards, "views/example.tsx"), regressions);
});

it("honors the caller's file scope and ignores through the CommonJS export", () => {
  const { viewGuards: requireViewGuards } = createRequire(import.meta.url)("@omniviewdev/vite-plugin/eslint");
  assert.deepEqual(lint(requireViewGuards, "views/example.tsx"), regressions);
  assert.deepEqual(lint(requireViewGuards, "views/generated/example.tsx"), []);
  assert.deepEqual(lint(requireViewGuards, "out-of-scope/example.tsx"), []);
});
