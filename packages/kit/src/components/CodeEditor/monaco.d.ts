declare module 'monaco-editor/esm/vs/editor/edcore.main.js';
declare module 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js';
declare module 'monaco-editor/esm/vs/language/json/monaco.contribution.js' {
  import type { languages } from 'monaco-editor';
  export const jsonDefaults: typeof languages.json.jsonDefaults;
}
declare module 'monaco-editor/esm/vs/editor/contrib/folding/browser/folding.js' {
  import type { editor } from 'monaco-editor';
  type Region = {
    readonly startLineNumber: number;
    readonly endLineNumber: number;
    readonly isCollapsed: boolean;
  };
  export type FoldingModel = { getRegionAtLine(lineNumber: number): Region | null };
  export const FoldingController: {
    get(widget: editor.ICodeEditor): { getFoldingModel(): Promise<FoldingModel | null> | null } | null;
  };
}
declare module 'monaco-editor/esm/vs/editor/contrib/find/browser/findController.js' {
  import type { editor } from 'monaco-editor';
  export const CommonFindController: {
    get(widget: editor.ICodeEditor): { getState(): { readonly isRevealed: boolean } } | null;
  };
}
declare module 'monaco-editor/esm/vs/editor/contrib/message/browser/messageController.js' {
  import type { editor, IPosition } from 'monaco-editor';
  export type MessageController = {
    showMessage(message: string, position: IPosition): void;
    closeMessage(): void;
  };
  export const MessageController: { get(widget: editor.ICodeEditor): MessageController | null };
}
