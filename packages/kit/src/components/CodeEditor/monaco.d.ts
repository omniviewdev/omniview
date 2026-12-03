declare module 'monaco-editor/esm/vs/editor/edcore.main.js';
declare module 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js';
declare module 'monaco-editor/esm/vs/language/json/monaco.contribution.js' {
  import type { languages } from 'monaco-editor';
  export const jsonDefaults: typeof languages.json.jsonDefaults;
}
