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
declare module 'monaco-editor/esm/vs/editor/contrib/suggest/browser/suggestWidgetRenderer.js' {
  import type { languages } from 'monaco-editor';
  /** The parts of a row of the list of completions that the kit reaches: the icon slot (a colour or a file's icon) and the icon of the row's kind. */
  export type SuggestRow = { readonly icon: HTMLElement; readonly iconContainer: HTMLElement };
  export const ItemRenderer: {
    readonly prototype: {
      renderElement(this: unknown, element: { readonly completion: languages.CompletionItem }, index: number, data: SuggestRow): void;
    };
  };
}
