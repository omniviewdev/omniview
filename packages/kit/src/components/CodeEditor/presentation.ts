import type { editor } from 'monaco-editor/esm/vs/editor/editor.api.js';
import { CommonFindController } from 'monaco-editor/esm/vs/editor/contrib/find/browser/findController.js';
import { FoldingController, type FoldingModel } from 'monaco-editor/esm/vs/editor/contrib/folding/browser/folding.js';
import { MessageController } from 'monaco-editor/esm/vs/editor/contrib/message/browser/messageController.js';
import type { CodeEditorInitialFold, CodeEditorPresentation } from './editorState';
import type { ModelLease } from './models';
import styles from './Presentation.module.css';

export type SourcePresentation = {
  update(input: CodeEditorPresentation | undefined, lease: ModelLease | undefined, canFold: boolean): void;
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
  return Number.isInteger(start) && Number.isInteger(end) && start >= 1 && start <= end && end <= lineCount;
}

export function createPresentation(widget: editor.ICodeEditor, onMarked: (hasMarks: boolean) => void): SourcePresentation {
  let documentKey: string | undefined;
  const initialized = new Set<string>();
  const carried = new Set<string>();
  const tracked = new Map<string, CodeEditorInitialFold>();
  let foldView: FoldingModel | undefined;
  let pending: PendingFolds | undefined;
  let collection: editor.IEditorDecorationsCollection | undefined;
  let markInput: CodeEditorPresentation['marks'];
  let shown: readonly editor.IModelDeltaDecoration[] | undefined;
  let message: MessageController | undefined;

  function setMarks(next: CodeEditorPresentation['marks'], lineCount: number) {
    if (next === markInput) {
      return;
    }

    markInput = next;
    message?.closeMessage();
    message = undefined;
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
            linesDecorationsTooltip: mark.localChange ? `${mark.label}\nLocally changed` : mark.label,
          },
        });
      }
    }

    shown = decorations;
    if (decorations) {
      collection ??= widget.createDecorationsCollection();
      collection.set(decorations);
    } else {
      collection?.clear();
    }

    if (wasMarked !== (shown !== undefined)) {
      onMarked(shown !== undefined);
    }
  }

  async function initialize(request: PendingFolds) {
    const controller = FoldingController.get(widget);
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
        const lineCount = request.model.getLineCount();
        let lines: number[] | undefined;
        for (const fold of request.folds) {
          const { id, startLineNumber: start, endLineNumber: end } = fold;
          if ((initialized.has(id) && !carried.has(id)) || start === end || !knownLines(start, end, lineCount)) {
            continue;
          }

          // The fold command accepts start lines, not exact ranges. Check the widget's
          // resolved range first so it cannot target a containing region or hide siblings.
          const region = folding.getRegionAtLine(start);
          if (region?.startLineNumber !== start || region.endLineNumber !== end) {
            continue;
          }

          initialized.add(id);
          carried.delete(id);
          tracked.set(id, fold);
          foldView = folding;
          if (!region.isCollapsed && !finding && !selections?.some(({ startLineNumber, endLineNumber }) =>
            endLineNumber > start && startLineNumber <= end)) {
            (lines ??= []).push(start - 1);
          }
        }

        if (lines) {
          widget.trigger('ov-initial-fold', 'editor.fold', { direction: 'down', levels: 1, selectionLines: lines });
        }
      }

      break;
    }
    // Keep the resolved request to avoid retrying a mismatched range on unrelated prop updates.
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
      for (const [id, { startLineNumber, endLineNumber }] of tracked) {
        const region = foldView.getRegionAtLine(startLineNumber);
        if (region?.isCollapsed && region.startLineNumber === startLineNumber && region.endLineNumber === endLineNumber) {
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

      if (!lease || !input || input.value !== lease.text()) {
        invalidate();
        return;
      }

      setMarks(input.marks, lease.model.getLineCount());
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
        if (range.startLineNumber <= lineNumber && lineNumber <= range.endLineNumber && options.linesDecorationsTooltip) {
          detail += detail ? `\n${options.linesDecorationsTooltip}` : options.linesDecorationsTooltip;
        }
      }

      // Monaco's inline message announces plain text and closes on Escape or cursor movement.
      // It is independent of both source text and the schema hover.
      widget.focus();
      message = MessageController.get(widget) ?? undefined;
      message?.showMessage(detail || 'No annotation on this line.', position);
    },
  };
}
