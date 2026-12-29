/** How the engine names a service of its own. */
type ServiceId<Service> = { readonly __service?: Service };

declare module 'monaco-editor/esm/vs/editor/edcore.main.js';
declare module 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js';
declare module 'monaco-editor/esm/vs/language/json/monaco.contribution.js' {
  import type { languages } from 'monaco-editor';
  export const jsonDefaults: typeof languages.json.jsonDefaults;
}
declare module 'monaco-editor/esm/vs/base/browser/pixelRatio.js' {
  export const PixelRatio: { getInstance(target: Window): { readonly value: number } };
}
declare module 'monaco-editor/esm/vs/editor/common/config/editorOptions.js' {
  import type { editor } from 'monaco-editor';
  export const editorOptionsRegistry: Record<
    editor.EditorOption,
    { readonly name: keyof editor.IEditorOptions; validate(value: unknown): unknown }
  >;
}
declare module 'monaco-editor/esm/vs/editor/common/config/fontInfo.js' {
  import type { editor } from 'monaco-editor';
  export const BareFontInfo: {
    createFromValidatedSettings(
      options: { get(id: editor.EditorOption): unknown },
      pixelRatio: number,
      ignoreEditorZoom: boolean,
    ): editor.BareFontInfo;
  };
}
declare module 'monaco-editor/esm/vs/editor/browser/config/fontMeasurements.js' {
  import type { editor } from 'monaco-editor';
  export const FontMeasurements: {
    readFontInfo(target: Window, font: editor.BareFontInfo): editor.FontInfo;
  };
}
declare module 'monaco-editor/esm/vs/editor/standalone/browser/standaloneServices.js' {
  export const StandaloneServices: { get<Service>(id: ServiceId<Service>): Service };
}
declare module 'monaco-editor/esm/vs/platform/undoRedo/common/undoRedo.js' {
  import type { Uri } from 'monaco-editor';
  // oxlint-disable-next-line conventions/naming-convention -- the engine's name of its service
  export const IUndoRedoService: ServiceId<{ removeElements(resource: Uri): void }>;
}
declare module 'monaco-editor/esm/vs/editor/browser/stableEditorScroll.js' {
  import type { editor } from 'monaco-editor';
  export const StableEditorScrollState: {
    capture(widget: editor.ICodeEditor): { restore(widget: editor.ICodeEditor): void };
  };
}
declare module 'monaco-editor/esm/vs/editor/contrib/folding/browser/foldingRanges.js' {
  import type { FoldingRegions as Regions } from 'monaco-editor/esm/vs/editor/contrib/folding/browser/folding.js';
  export const FoldingRegions: { fromFoldRanges(ranges: readonly never[]): Regions };
}
declare module 'monaco-editor/esm/vs/editor/contrib/folding/browser/folding.js' {
  import type { editor, IRange } from 'monaco-editor';
  export type FoldingRegion = {
    readonly startLineNumber: number;
    readonly endLineNumber: number;
    readonly isCollapsed: boolean;
  };
  export type FoldingRegions = { readonly length: number };
  export type FoldingModel = {
    readonly regions: FoldingRegions;
    update(regions: FoldingRegions): void;
    getRegionAtLine(lineNumber: number): FoldingRegion | null;
    toggleCollapseState(regions: FoldingRegion[]): void;
    getMemento(): readonly FoldingRegion[] | undefined;
  };
  export const FoldingController: {
    get(
      widget: editor.ICodeEditor,
    ): {
      readonly hiddenRangeModel: { readonly hiddenRanges: readonly IRange[] } | null;
      readonly foldingModel: FoldingModel | null;
      restoreViewState(state: {
        collapsedRegions: ReadonlyArray<{
          startLineNumber: number;
          endLineNumber: number;
          source: 1;
        }>;
      }): void;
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
      renderElement(
        this: unknown,
        element: { readonly completion: languages.CompletionItem },
        index: number,
        data: SuggestRow,
      ): void;
    };
  };
}
