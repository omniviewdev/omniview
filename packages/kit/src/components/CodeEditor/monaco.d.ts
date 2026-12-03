declare module 'monaco-editor/esm/vs/editor/edcore.main.js';
declare module 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js';
declare module 'monaco-editor/esm/vs/language/json/monaco.contribution.js' {
  import type { languages } from 'monaco-editor';
  export const jsonDefaults: typeof languages.json.jsonDefaults;
}
declare module 'monaco-editor/esm/vs/editor/contrib/folding/browser/folding.js' {
  import type { editor, IRange } from 'monaco-editor';
  export type FoldingRegion = {
    readonly startLineNumber: number;
    readonly endLineNumber: number;
    readonly isCollapsed: boolean;
  };
  export type FoldingModel = {
    getRegionAtLine(lineNumber: number): FoldingRegion | null;
    toggleCollapseState(regions: FoldingRegion[]): void;
    getMemento(): readonly FoldingRegion[] | undefined;
  };
  export const FoldingController: {
    get(widget: editor.ICodeEditor): {
      readonly hiddenRangeModel: { readonly hiddenRanges: readonly IRange[] } | null;
      getFoldingModel(): Promise<FoldingModel | null> | null;
    } | null;
  };
}
declare module 'monaco-editor/esm/vs/editor/contrib/find/browser/findController.js' {
  import type { editor } from 'monaco-editor';
  export const CommonFindController: {
    get(widget: editor.ICodeEditor): { getState(): { readonly isRevealed: boolean } } | null;
  };
}
