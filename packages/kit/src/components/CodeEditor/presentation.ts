import { editor, type IDisposable, type IRange } from 'monaco-editor/esm/vs/editor/editor.api.js';
import { StableEditorScrollState } from 'monaco-editor/esm/vs/editor/browser/stableEditorScroll.js';
import { CommonFindController } from 'monaco-editor/esm/vs/editor/contrib/find/browser/findController.js';
import {
  FoldingController,
  type FoldingModel,
  type FoldingRegion,
} from 'monaco-editor/esm/vs/editor/contrib/folding/browser/folding.js';
import { FoldingRegions } from 'monaco-editor/esm/vs/editor/contrib/folding/browser/foldingRanges.js';
import { closeAfterBlur } from '../../shared/closeAfterBlur';
import type { CodeEditorInitialFold, CodeEditorPresentation } from './editorState';
import type { ModelLease } from './models';
import styles from './Presentation.module.css';

export type SourcePresentation = {
  update(
    input: CodeEditorPresentation | undefined,
    lease: ModelLease | undefined,
    canFold: boolean,
  ): void;
  invalidate(): void;
  detach(carryFolds: boolean): void;
  cancelFolds(): void;
  showDetails(): void;
};

type PendingFolds = {
  readonly model: editor.ITextModel;
  readonly version: number;
  readonly folds: readonly CodeEditorInitialFold[];
};

function knownLines(start: number, end: number, lineCount: number) {
  return (
    Number.isInteger(start) &&
    Number.isInteger(end) &&
    start >= 1 &&
    start <= end &&
    end <= lineCount
  );
}

function firstHiddenRange(hidden: readonly IRange[], line: number) {
  let low = 0;
  let high = hidden.length;
  while (low < high) {
    const middle = (low + high) >>> 1;
    if (hidden.at(middle)!.endLineNumber < line) {
      low = middle + 1;
    } else {
      high = middle;
    }
  }

  return low;
}

function visibleMarks(
  marks: editor.IModelDeltaDecoration[],
  hidden: readonly IRange[] | undefined,
) {
  if (!hidden?.length) {
    return marks;
  }

  let visible: editor.IModelDeltaDecoration[] | undefined;
  for (const [index, mark] of marks.entries()) {
    const { range, options } = mark;
    const end = range.endLineNumber;
    let start = range.startLineNumber;
    let hiddenIndex = firstHiddenRange(hidden, start);
    let block = hidden[hiddenIndex];
    if (!block || block.startLineNumber > end) {
      visible?.push(mark);
      continue;
    }

    // Wrapped view lines can otherwise make Monaco project a hidden mark onto a fold header.
    visible ??= marks.slice(0, index);
    while (block && block.startLineNumber <= end) {
      if (start < block.startLineNumber) {
        visible.push({
          range: { ...range, startLineNumber: start, endLineNumber: block.startLineNumber - 1 },
          options,
        });
      }

      start = block.endLineNumber + 1;
      block = hidden[++hiddenIndex];
    }

    if (start <= end) {
      visible.push({ range: { ...range, startLineNumber: start }, options });
    }
  }

  return visible ?? marks;
}

export function createPresentation(
  widget: editor.ICodeEditor,
  onMarked: (hasMarks: boolean) => void,
): SourcePresentation {
  let documentKey: string | undefined;
  const initialized = new Set<string>();
  const carried = new Set<string>();
  const tracked = new Map<string, CodeEditorInitialFold>();
  let foldView: FoldingModel | undefined;
  let pending: PendingFolds | undefined;
  let collection: editor.IEditorDecorationsCollection | undefined;
  let markInput: CodeEditorPresentation['marks'];
  let shown: editor.IModelDeltaDecoration[] | undefined;
  let overlay: editor.IOverlayWidget | undefined;
  let resizeDetails: IDisposable | undefined;

  function closeDetails() {
    if (overlay) {
      const current = overlay;
      overlay = undefined;
      resizeDetails?.dispose();
      resizeDetails = undefined;
      widget.removeOverlayWidget(current);
    }
  }

  function paintMarks() {
    if (shown && collection) {
      const hidden = FoldingController.get(widget)?.hiddenRangeModel?.hiddenRanges;
      collection.set(visibleMarks(shown, hidden));
    }
  }

  function setMarks(next: CodeEditorPresentation['marks'], lineCount: number) {
    if (next === markInput) {
      return;
    }

    markInput = next;
    closeDetails();
    const wasMarked = shown !== undefined;
    let decorations: editor.IModelDeltaDecoration[] | undefined;
    if (next) {
      for (const mark of next) {
        const start = mark.startLineNumber;
        const end = mark.endLineNumber ?? start;
        if (!knownLines(start, end, lineCount)) {
          continue;
        }

        const variant = mark.variant === 'shared' ? ` ${styles.sharedAnnotation}` : '';
        const change = mark.localChange ? ` ${styles.changedAnnotation}` : '';
        (decorations ??= []).push({
          range: { startLineNumber: start, startColumn: 1, endLineNumber: end, endColumn: 1 },
          options: {
            linesDecorationsClassName: `${styles.annotation}${variant}${change}`,
            linesDecorationsTooltip: mark.localChange
              ? `${mark.label}\nLocally changed`
              : mark.label,
          },
        });
      }
    }

    shown = decorations;
    if (decorations) {
      if (!collection) {
        collection = widget.createDecorationsCollection();
        widget.onDidChangeHiddenAreas(paintMarks);
      }

      paintMarks();
    } else {
      collection?.clear();
    }

    if (wasMarked !== (shown !== undefined)) {
      onMarked(shown !== undefined);
    }
  }

  async function initialize(request: PendingFolds) {
    const controller = FoldingController.get(widget);
    // The language provider is debounced. Seed only parser-confirmed ranges on a fresh
    // view, before its first render. Never replay them after an early user expansion.
    const model = controller?.foldingModel;
    if (
      controller &&
      model?.regions.length === 0 &&
      widget.getScrollTop() === 0 &&
      !CommonFindController.get(widget)?.getState().isRevealed
    ) {
      const selections = widget.getSelections();
      const count = request.model.getLineCount();
      const regions = request.folds.filter(
        ({ id, verified, startLineNumber: start, endLineNumber: end }) =>
          verified &&
          (!initialized.has(id) || carried.has(id)) &&
          start !== end &&
          knownLines(start, end, count) &&
          !selections?.some(
            ({ startLineNumber, endLineNumber }) => endLineNumber > start && startLineNumber <= end,
          ),
      );
      if (regions.length) {
        regions.sort((a, b) => a.startLineNumber - b.startLineNumber);
        // FoldSource.userDefined keeps an exact range when a delayed language provider
        // reports a larger parent starting on the same line (e.g. a YAML list item).
        controller.restoreViewState({
          collapsedRegions: regions.map(({ startLineNumber, endLineNumber }) => ({
            startLineNumber,
            endLineNumber,
            source: 1,
          })),
        });
        for (const fold of regions) {
          const region = model.getRegionAtLine(fold.startLineNumber);
          if (
            region?.isCollapsed &&
            region.startLineNumber === fold.startLineNumber &&
            region.endLineNumber === fold.endLineNumber
          ) {
            initialized.add(fold.id);
            carried.delete(fold.id);
            tracked.set(fold.id, fold);
            foldView = model;
          }
        }

        if (request.folds.every(({ id }) => initialized.has(id) && !carried.has(id))) {
          return;
        }
      }
    }

    let ready = controller?.getFoldingModel();
    while (ready) {
      const folding = await ready;
      if (pending !== request || request.model.getVersionId() !== request.version) {
        return;
      }

      const latest = controller?.getFoldingModel();
      if (ready !== latest) {
        ready = latest;
        continue;
      }

      if (folding) {
        const finding = CommonFindController.get(widget)?.getState().isRevealed;
        const selections = widget.getSelections();
        const firstVisibleLine =
          widget.getScrollTop() > 0 ? widget.getVisibleRanges()[0]?.startLineNumber : undefined;
        const lineCount = request.model.getLineCount();
        let regions: FoldingRegion[] | undefined;
        for (const fold of request.folds) {
          const { id, startLineNumber: start, endLineNumber: end } = fold;
          if (
            (initialized.has(id) && !carried.has(id)) ||
            start === end ||
            !knownLines(start, end, lineCount)
          ) {
            continue;
          }

          // Check both ends: a folding region may contain this line but also hide siblings.
          const region = folding.getRegionAtLine(start);
          if (region?.startLineNumber !== start || region.endLineNumber !== end) {
            continue;
          }

          initialized.add(id);
          carried.delete(id);
          tracked.set(id, fold);
          foldView = folding;
          const readingInside =
            firstVisibleLine !== undefined && start < firstVisibleLine && firstVisibleLine <= end;
          if (
            !region.isCollapsed &&
            !finding &&
            !readingInside &&
            !selections?.some(
              ({ startLineNumber, endLineNumber }) =>
                endLineNumber > start && startLineNumber <= end,
            )
          ) {
            (regions ??= []).push(region);
          }
        }

        if (regions) {
          // Apply the view default without the interactive fold command's caret reveal.
          folding.toggleCollapseState(regions);
        }
      }

      break;
    }
    // Keep the resolved request to avoid retrying a mismatched range on unrelated prop updates.
  }

  /** A fold that was seeded keeps the end it was given: where a new text moved that end, a fold that is still collapsed takes the new one. */
  function renewFolds(folds: readonly CodeEditorInitialFold[]) {
    const controller = FoldingController.get(widget);
    const folding = controller?.foldingModel;
    if (!controller || !folding || folding !== foldView || !tracked.size) {
      return;
    }

    for (const fold of folds) {
      const { id, verified, startLineNumber: start, endLineNumber: end } = fold;
      if (
        !verified ||
        !tracked.has(id) ||
        widget
          .getSelections()
          ?.some(
            ({ startLineNumber, endLineNumber }) => endLineNumber > start && startLineNumber <= end,
          )
      ) {
        continue;
      }

      if (
        folding
          .getMemento()
          ?.some(
            (region) =>
              region.isCollapsed &&
              region.startLineNumber === start &&
              region.endLineNumber !== end,
          )
      ) {
        // What is in view stays there: lines above it that are hidden again take their height out from under it.
        const view = StableEditorScrollState.capture(widget);
        // The ranges are read again only once the language has parsed the text: brought to where their lines are now, the collapsed one takes the new end without ever being opened.
        folding.update(FoldingRegions.fromFoldRanges([]));
        controller.restoreViewState({
          collapsedRegions: [{ startLineNumber: start, endLineNumber: end, source: 1 }],
        });
        view.restore(widget);
        tracked.set(id, fold);
      }
    }
  }

  function setFolds(model: editor.ITextModel, folds: readonly CodeEditorInitialFold[] | undefined) {
    if (!folds?.some(({ id }) => !initialized.has(id) || carried.has(id))) {
      pending = undefined;
      return;
    }

    const version = model.getVersionId();
    if (pending?.model === model && pending.version === version && pending.folds === folds) {
      return;
    }

    const request = { model, version, folds };
    pending = request;
    // Model language changes are batched in a microtask. Observe its folding promise, not plaintext's.
    queueMicrotask(() => {
      if (pending === request) {
        void initialize(request);
      }
    });
  }

  function invalidate() {
    pending = undefined;
    setMarks(undefined, 0);
  }

  function detach(carryFolds: boolean) {
    if (carryFolds && foldView) {
      // Only transfer regions that are still collapsed. Never replay a default the
      // user expanded, even when a clean watch refresh replaces the whole model.
      const folded = foldView.getMemento();
      for (const [id, { startLineNumber, endLineNumber }] of tracked) {
        if (
          folded?.some(
            (region) =>
              region.isCollapsed &&
              region.startLineNumber === startLineNumber &&
              region.endLineNumber === endLineNumber,
          )
        ) {
          carried.add(id);
        }
      }
    }

    tracked.clear();
    foldView = undefined;
    invalidate();
  }

  return {
    update(input, lease, canFold) {
      if (input && documentKey !== input.documentKey) {
        documentKey = input.documentKey;
        initialized.clear();
        carried.clear();
        detach(false);
      }

      if (!input || input.value !== lease?.text()) {
        invalidate();
        return;
      }

      setMarks(input.marks, lease.model.getLineCount());
      if (input.initialFolds) {
        renewFolds(input.initialFolds);
      }

      setFolds(lease.model, canFold ? input.initialFolds : undefined);
    },
    invalidate,
    detach,
    cancelFolds() {
      pending = undefined;
    },
    showDetails() {
      const position = widget.getPosition();
      if (!position || !shown) {
        return;
      }

      const { lineNumber } = position;
      let detail = '';
      for (const { range, options } of shown) {
        if (
          range.startLineNumber <= lineNumber &&
          lineNumber <= range.endLineNumber &&
          options.linesDecorationsTooltip
        ) {
          detail += detail
            ? `\n${options.linesDecorationsTooltip}`
            : options.linesDecorationsTooltip;
        }
      }

      closeDetails();
      const node = document.createElement('div');
      node.className = styles.details ?? '';
      node.tabIndex = 0;
      node.setAttribute('data-ov-scroll-region', '');
      node.setAttribute('role', 'region');
      node.setAttribute('aria-label', 'Line annotations');
      const text = document.createElement('div');
      text.id = `ov-annotations-${widget.getId()}`;
      text.textContent = detail || 'No annotation on this line.';
      node.setAttribute('aria-describedby', text.id);
      node.append(text);

      const fit = ({ height }: editor.EditorLayoutInfo) => {
        node.style.maxBlockSize = `${Math.min(240, height - 16)}px`;
      };

      fit(widget.getLayoutInfo());
      resizeDetails = widget.onDidLayoutChange(fit);
      const shownNow: editor.IOverlayWidget = {
        getId: () => 'ov-line-annotations',
        getDomNode: () => node,
        getPosition: () => ({
          preference: editor.OverlayWidgetPositionPreference.BOTTOM_RIGHT_CORNER,
        }),
      };

      overlay = shownNow;
      node.addEventListener('blur', () => {
        closeAfterBlur({
          holdsFocus: () => document.activeElement === node,
          isOpen: () => overlay === shownNow,
          close: closeDetails,
        });
      });
      node.addEventListener('keydown', (event) => {
        if (event.key === 'Escape' && !event.isComposing) {
          event.preventDefault();
          event.stopPropagation();
          closeDetails();
          widget.focus();
        }
      });

      widget.addOverlayWidget(overlay);
      node.focus({ preventScroll: true });
    },
  };
}
