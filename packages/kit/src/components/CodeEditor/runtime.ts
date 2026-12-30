import {
  editor,
  KeyCode,
  KeyMod,
  MarkerSeverity,
  type IDisposable,
} from 'monaco-editor/esm/vs/editor/editor.api.js';
import type { VisualRef } from '../../shared/visualRef';
import type {
  CodeEditorMarker,
  CodeEditorProps,
  CodeEditorSelection,
  DiffEditorProps,
  EditorCommand,
  EditorControls,
  EditorLanguage,
  EditorLanguageDefinition,
  EditorProblems,
  EditorScope,
  EditorSurface,
} from './editorState';
import { languageOf } from './languages';
import { diagnosticsOf, drawMarkers } from './markers';
import type { ModelLease } from './models';
import { followOuterScroll } from './outerScroll';
import { initialFont, models, mountAppearance, sharedOptions } from './platform';
import { attachSurface } from './surfaces';
export { yieldKeys } from './yieldKeys';
import { createPresentation, type SourcePresentation } from './presentation';

export { waitForStyles } from './platform';

type ControlsListener = (controls: EditorControls) => void;

const actionIDs = {
  find: 'actions.find',
  symbols: 'editor.action.quickOutline',
  line: 'editor.action.gotoLine',
  fold: 'editor.fold',
  unfold: 'editor.unfold',
  commands: 'editor.action.quickCommand',
} as const satisfies Partial<Record<EditorCommand, string>>;

function runAction(widget: editor.ICodeEditor, command: keyof typeof actionIDs) {
  const action = widget.getAction(actionIDs[command]);
  if (action?.isSupported()) {
    widget.focus();
    void action.run();
  }
}

const canDismiss =
  'editorTextFocus && !isComposing && !inQuickInput && !findWidgetVisible && !suggestWidgetVisible && !inSnippetMode && !inlineSuggestionVisible && !parameterHintsVisible && !renameInputVisible && !referenceSearchVisible && !markersNavigationVisible && !editorHoverVisible && !messageVisible';

function bindRegionKeys(container: HTMLElement) {
  const keydown = (event: KeyboardEvent) => {
    if (event.key !== 'F6' || event.altKey || event.ctrlKey || event.metaKey || event.isComposing) {
      return;
    }

    const toolbar = container
      .closest('[data-ov-editor-workspace]')
      ?.querySelector('[data-ov-editor-toolbar]');
    const controls = toolbar?.querySelectorAll<HTMLButtonElement>(
      'button:not([disabled]):not([tabindex="-1"])',
    );
    let target: HTMLButtonElement | undefined;
    for (const control of controls ?? []) {
      if (control.getClientRects().length) {
        target = control;
        if (!event.shiftKey) {
          break;
        }
      }
    }

    if (target) {
      event.preventDefault();
      event.stopPropagation();
      target.focus();
    }
  };

  container.addEventListener('keydown', keydown, true);
  return () => {
    container.removeEventListener('keydown', keydown, true);
  };
}

/** Escape, and Tab as the next key, leaves the editor, where Tab alone writes. The engine never sees that Tab, so the browser moves the focus by it. An Escape that closes a list or the search is for that. */
function bindWayOut(container: HTMLElement) {
  let leaving = false;
  const stay = () => {
    leaving = false;
  };

  const keydown = (event: KeyboardEvent) => {
    if (event.key === 'Shift') {
      return;
    }

    const plain = !event.altKey && !event.ctrlKey && !event.metaKey && !event.isComposing;
    if (event.key === 'Tab' && plain && leaving) {
      event.stopPropagation();
    }

    // A comparison is two editors, and each closes its own alone.
    const own = event.target instanceof Element ? event.target.closest('.monaco-editor') : null;
    leaving =
      event.key === 'Escape' &&
      plain &&
      !event.shiftKey &&
      !own?.querySelector(
        '.suggest-widget.visible, .parameter-hints-widget.visible, .find-widget.visible',
      );
  };

  container.addEventListener('keydown', keydown, true);
  container.addEventListener('pointerdown', stay, true);
  container.addEventListener('focusout', stay);
  return () => {
    container.removeEventListener('keydown', keydown, true);
    container.removeEventListener('pointerdown', stay, true);
    container.removeEventListener('focusout', stay);
  };
}

/** Writes a text that changed outside the view, and leaves the caret, each end of a selection and the first line in view on the line they were on. */
function keepingPlace(widget: editor.ICodeEditor, model: editor.ITextModel, write: () => void) {
  const selections = widget.getSelections() ?? [];
  const scrollTop = widget.getScrollTop();
  // At the very top nothing is held: what is added there is seen.
  const first = scrollTop > 0 ? widget.getVisibleRanges()[0]?.startLineNumber : undefined;
  const lines = selections.flatMap((selection) => [
    selection.selectionStartLineNumber,
    selection.positionLineNumber,
  ]);
  if (first !== undefined) {
    lines.push(first);
  }

  if (!lines.length) {
    write();
    return;
  }

  const firstTop = first === undefined ? 0 : widget.getTopForLineNumber(first);
  const held = widget.createDecorationsCollection(
    lines.map((line) => ({
      range: {
        startLineNumber: line,
        startColumn: 1,
        endLineNumber: line,
        endColumn: model.getLineMaxColumn(line),
      },
      options: {
        description: 'ov-held-line',
        stickiness: editor.TrackedRangeStickiness.NeverGrowsWhenTypingAtEdges,
      },
    })),
  );
  write();
  const now = held.getRanges();
  held.clear();
  // A text that was replaced whole holds nothing of what was tracked in it.
  if (now.length !== lines.length) {
    return;
  }

  if (selections.length) {
    widget.setSelections(
      selections.map((selection, index) => ({
        selectionStartLineNumber: now[2 * index]!.startLineNumber,
        selectionStartColumn: selection.selectionStartColumn,
        positionLineNumber: now[2 * index + 1]!.startLineNumber,
        positionColumn: selection.positionColumn,
      })),
    );
  }

  if (first !== undefined) {
    widget.setScrollTop(
      scrollTop + widget.getTopForLineNumber(now.at(-1)!.startLineNumber) - firstTop,
      editor.ScrollType.Immediate,
    );
  }
}

/** The name the engine knows a language by: a language of the kit is its own name, and a definition is registered first. */
const nameOf = (language: EditorLanguage | EditorLanguageDefinition): string =>
  typeof language === 'string' ? language : languageOf(language);

/** The suggestions of an editor whose caller offers completions: the list opens as a word is typed, and Enter takes a row only when that changes the text, so that a line break stays a line break. */
const COMPLETING = {
  quickSuggestions: { other: 'on', comments: 'off', strings: 'off' },
  acceptSuggestionOnEnter: 'smart',
} as const;
/** What the editor does without them: the kit's own, which opens the list only for the person who asks. */
const QUIET = {
  quickSuggestions: sharedOptions.quickSuggestions,
  acceptSuggestionOnEnter: 'on',
} as const;
/** What `suggestions="chosen"` asks for. With no row marked, Enter and Tab are the editor's own. The plain text of YAML is a string to the engine. */
const CHOSEN = {
  quickSuggestions: { other: 'on', comments: 'off', strings: 'on' },
  acceptSuggestionOnEnter: 'on',
  suggest: { selectionMode: 'never' },
} as const;
const MARKED = { suggest: { selectionMode: 'always' } } as const;
/** The keys that mark the first row of a list, the engine's command for each, and what each does where there is no list. The engine tells the systems apart by the same word. */
const listKeysOf = (
  mac: boolean,
): ReadonlyArray<readonly [keys: number, mark: string, move: string | undefined]> => [
  [KeyCode.DownArrow, 'selectNextSuggestion', 'cursorDown'],
  [KeyCode.UpArrow, 'selectPrevSuggestion', 'cursorUp'],
  [KeyCode.PageDown, 'selectNextPageSuggestion', 'cursorPageDown'],
  [KeyCode.PageUp, 'selectPrevPageSuggestion', 'cursorPageUp'],
  [
    KeyMod.CtrlCmd | KeyCode.DownArrow,
    'selectNextSuggestion',
    mac ? 'cursorBottom' : 'scrollLineDown',
  ],
  [KeyMod.CtrlCmd | KeyCode.UpArrow, 'selectPrevSuggestion', mac ? 'cursorTop' : 'scrollLineUp'],
  [
    KeyMod.CtrlCmd | KeyCode.PageDown,
    'selectNextPageSuggestion',
    mac ? 'scrollPageDown' : undefined,
  ],
  [KeyMod.CtrlCmd | KeyCode.PageUp, 'selectPrevPageSuggestion', mac ? 'scrollPageUp' : undefined],
  ...(mac
    ? ([
        [KeyMod.WinCtrl | KeyCode.KeyN, 'selectNextSuggestion', 'cursorDown'],
        [KeyMod.WinCtrl | KeyCode.KeyP, 'selectPrevSuggestion', 'cursorUp'],
      ] as const)
    : []),
];

/** `glyph` draws the glyph of a completion that has one, as a node (none: the row keeps the icon of its kind). */
export function createSource(
  container: HTMLElement,
  scope: EditorScope,
  onControls: ControlsListener,
  glyph: (ref: VisualRef) => ChildNode | undefined = () => undefined,
): EditorSurface<CodeEditorProps> {
  const widget = editor.create(container, { ...sharedOptions, ...initialFont(), model: null });
  const stopFollowing = followOuterScroll(container, widget);
  const disposeAppearance = mountAppearance((font) => {
    widget.updateOptions(font);
  });
  const disposeKeys = bindRegionKeys(container);
  const disposeWayOut = bindWayOut(container);
  let input: CodeEditorProps | undefined;
  let active = false;
  let lease: ModelLease | undefined;
  let content: IDisposable | undefined;
  let markers: IDisposable | undefined;
  let escape: IDisposable | undefined;
  let runKey: IDisposable | undefined;
  let listKeys: readonly IDisposable[] = [];
  /** The markers the caller supplied that are drawn now, by identity: a user edit clears them, and the caller's next array is drawn in their place. */
  let drawn: readonly CodeEditorMarker[] | undefined;
  let wrapping = false;
  let composing = false;
  /** A text that arrived while the person composed, which is written once they are done. */
  let waiting: string | undefined;
  let rejected = false;
  let problems: EditorProblems | undefined;
  let presentation: SourcePresentation | undefined;
  let hasAnnotations = false;
  let automaticFolds = false;
  let edited = false;
  let openingText = '';
  let disposed = false;
  let suggesting: typeof CHOSEN | typeof COMPLETING | typeof QUIET = QUIET;
  let detachSurface: (() => void) | undefined;

  function run(command: EditorCommand) {
    if (disposed || !active) {
      return;
    }

    if (command === 'wrap') {
      wrapping = !wrapping;
      widget.updateOptions({ wordWrap: wrapping ? 'on' : 'off' });
      publish();
    } else if (command === 'annotations') {
      presentation?.showDetails();
    } else if (command !== 'next' && command !== 'previous') {
      runAction(widget, command);
    }
  }

  /** Opens the list with no row marked. */
  function openList() {
    widget.trigger('ov-editor', 'editor.action.triggerSuggest', { auto: true });
  }

  function publish() {
    onControls({ run, wrapping, hasChanges: false, composing, problems, hasAnnotations });
  }

  function bring(value: string) {
    const current = lease;
    if (current && value !== current.text()) {
      keepingPlace(widget, current.model, () => {
        current.sync(value, input?.readOnly !== true && input?.undoRestarts !== true);
      });
    }
  }

  /** A range of offsets of the text the editor holds, as the editor's own: one past either end of the text is that end. */
  function placeOf(range: CodeEditorSelection) {
    const end = lease?.model.getValueLength() ?? 0;
    const from = lease?.model.getPositionAt(Math.min(Math.max(range.start, 0), end)) ?? {
      lineNumber: 1,
      column: 1,
    };
    const to = lease?.model.getPositionAt(Math.min(Math.max(range.end, 0), end)) ?? from;
    return {
      startLineNumber: from.lineNumber,
      startColumn: from.column,
      endLineNumber: to.lineNumber,
      endColumn: to.column,
    };
  }

  /** Selects what the caller points at, in the text the editor holds, shows it, and takes the focus. */
  function select(range: CodeEditorSelection) {
    if (disposed || !active || !lease) {
      return;
    }

    const selection = placeOf(range);
    widget.setSelection(selection);
    widget.revealRangeInCenterIfOutsideViewport(selection);
    widget.focus();
  }

  /** Tells the caller where the caret or the selection is, as offsets of the text the editor holds: from the earlier end to the later. */
  function reportSelection() {
    const selection =
      disposed || !active || !lease || !input?.onSelectionChange ? null : widget.getSelection();
    if (selection && lease) {
      const { model } = lease;
      input?.onSelectionChange?.({
        start: model.getOffsetAt(selection.getStartPosition()),
        end: model.getOffsetAt(selection.getEndPosition()),
      });
    }
  }

  function publishProblems() {
    const enabled = input !== undefined && diagnosticsOf(input);
    if (!lease || (!enabled && !rejected)) {
      if (problems) {
        problems = undefined;
        publish();
      }

      return;
    }

    const current = enabled ? editor.getModelMarkers({ resource: lease.model.uri }) : [];
    let errors = 0;
    let warnings = 0;
    for (const marker of current) {
      if (marker.severity === MarkerSeverity.Error) {
        errors++;
      }

      if (marker.severity === MarkerSeverity.Warning) {
        warnings++;
      }
    }

    if (
      errors !== problems?.errors ||
      warnings !== problems.warnings ||
      rejected !== problems.schemaUnavailable
    ) {
      problems = { errors, warnings, schemaUnavailable: rejected, goToFirst };
      publish();
    }
  }

  function goToFirst() {
    if (disposed || !active || !lease) {
      return;
    }

    const problems = editor.getModelMarkers({ resource: lease.model.uri });
    const first =
      problems.find(({ severity }) => severity === MarkerSeverity.Error) ??
      problems.find(({ severity }) => severity === MarkerSeverity.Warning);
    if (!first) {
      return;
    }

    const position = { lineNumber: first.startLineNumber, column: first.startColumn };
    widget.setPosition(position);
    widget.revealPositionInCenter(position);
    widget.focus();
    const action = widget.getAction('editor.action.marker.next');
    if (action?.isSupported()) {
      void action.run();
    }
  }

  function detach() {
    content?.dispose();
    presentation?.detach(!composing && !disposed && (!edited || lease?.text() === openingText));
    detachSurface?.();
    detachSurface = undefined;
    if (lease && drawn !== undefined) {
      drawMarkers(lease.model, undefined);
    }

    drawn = undefined;
    widget.setModel(null);
    lease?.release();
    lease = undefined;
  }

  // A page can enter this viewport before Monaco loads or return later. Only a direct focus on the viewport
  // asks for the text; focus inside Monaco's own tools must stay there.
  function enter() {
    if (
      active &&
      (input?.autoFocus === true || (input?.onChange !== undefined && !input.readOnly))
    ) {
      widget.focus();
    }
  }

  container.addEventListener('focus', enter);
  const start = widget.onDidCompositionStart(() => {
    composing = true;
    edited = true;
    presentation?.cancelFolds();
    publish();
  });
  const end = widget.onDidCompositionEnd(() => {
    composing = false;
    if (waiting !== undefined) {
      const value = waiting;
      waiting = undefined;
      bring(value);
    }

    publish();
  });
  const moved = widget.onDidChangeCursorSelection(reportSelection);
  publish();

  return {
    update(next, visible, canFocus) {
      const previous = input;
      input = next;
      const language = nameOf(next.language);
      const before = previous === undefined ? undefined : nameOf(previous.language);
      if (active !== visible) {
        active = visible;
        if (active) {
          widget.layout();
        } else {
          lease?.model.pushStackElement();
        }
      }

      const nextDiagnostics = diagnosticsOf(next);
      const previousDiagnostics = previous === undefined ? undefined : diagnosticsOf(previous);
      if (
        next.accessibleLabel !== previous?.accessibleLabel ||
        next.readOnly !== previous?.readOnly ||
        nextDiagnostics !== previousDiagnostics
      ) {
        widget.updateOptions({
          ariaLabel: next.accessibleLabel,
          readOnly: next.readOnly ?? false,
          domReadOnly: next.readOnly ?? false,
          renderValidationDecorations: nextDiagnostics ? 'on' : 'off',
        });
      }

      // Wrapping is the caller's default and the person's own to switch: the toolbar's command flips it, and it is set again only when the caller asks for the other.
      if ((next.wrap ?? false) !== (previous?.wrap ?? false)) {
        wrapping = next.wrap ?? false;
        widget.updateOptions({ wordWrap: wrapping ? 'on' : 'off' });
        publish();
      }

      if (Boolean(next.onDismiss) !== Boolean(previous?.onDismiss)) {
        escape?.dispose();
        escape = next.onDismiss
          ? widget.addAction({
              id: 'ov-editor-dismiss',
              label: 'Close editor surface',
              keybindings: [KeyCode.Escape],
              precondition: canDismiss,
              run: () => {
                if (active && !composing) {
                  input?.onDismiss?.();
                }
              },
            })
          : undefined;
      }

      if (Boolean(next.onRun) !== Boolean(previous?.onRun)) {
        runKey?.dispose();
        runKey = next.onRun
          ? widget.addAction({
              id: 'ov-editor-run',
              label: 'Run',
              keybindings: [KeyMod.CtrlCmd | KeyCode.Enter],
              precondition: 'editorTextFocus && !isComposing',
              run: () => {
                if (active && !composing) {
                  input?.onRun?.();
                }
              },
            })
          : undefined;
      }

      const wanted = next.suggestions === 'chosen' ? CHOSEN : next.completion ? COMPLETING : QUIET;
      if (wanted !== suggesting) {
        widget.updateOptions(suggesting === CHOSEN ? { ...wanted, ...MARKED } : wanted);
        suggesting = wanted;
        // The engine marks the first row of a list that is asked for by its own command, whatever its options say.
        listKeys.forEach((key) => {
          key.dispose();
        });
        listKeys =
          wanted === CHOSEN
            ? [
                widget.addAction({
                  id: 'ov-editor-suggest',
                  label: 'Trigger Suggest',
                  keybindings: [
                    KeyMod.CtrlCmd | KeyCode.Space,
                    KeyMod.WinCtrl | KeyCode.Space,
                    KeyMod.CtrlCmd | KeyCode.KeyI,
                    KeyMod.Alt | KeyCode.Escape,
                  ],
                  // While the list is open with no row marked the engine has another command on these keys, which marks the first.
                  precondition:
                    'editorTextFocus && !editorReadonly && !suggestWidgetHasFocusedSuggestion',
                  run: openList,
                }),
                ...listKeysOf(navigator.userAgent.includes('Macintosh')).map(([keys, mark, move]) =>
                  widget.addAction({
                    id: `ov-editor-list-${keys}`,
                    label: mark,
                    keybindings: [keys],
                    precondition:
                      'editorTextFocus && suggestWidgetVisible && !suggestWidgetHasFocusedSuggestion',
                    // The engine takes these keys some frames before it shows the list, and Enter would then write a row that nobody saw.
                    run: () => {
                      const command = container.querySelector('.suggest-widget.visible')
                        ? mark
                        : move;
                      if (command) {
                        widget.trigger('ov-editor', command, {});
                      }
                    },
                  }),
                ),
              ]
            : [];
      }

      if (nextDiagnostics !== previousDiagnostics) {
        markers?.dispose();
        markers = nextDiagnostics
          ? editor.onDidChangeMarkers((resources) => {
              const uri = lease?.model.uri;
              if (uri && resources.some((resource) => resource.toString() === uri.toString())) {
                publishProblems();
              }
            })
          : undefined;
      }

      let fresh = false;
      if (!lease || next.uri !== previous?.uri) {
        fresh = true;
        detach();
        edited = false;
        openingText = next.value;
        const current = models.acquire(scope, 'source', next.uri, language, next.value);
        lease = current;
        detachSurface = attachSurface(current.model, {
          completion: () => input?.completion,
          chosen: () => suggesting === CHOSEN,
          get hover() {
            return input?.hover;
          },
          get signature() {
            return input?.signature;
          },
          glyph,
        });
        widget.setModel(current.model);
        content = current.model.onDidChangeContent((event) => {
          if (!current.muted) {
            edited = true;
            // The caller is told what the person wrote: that is newer than a text that waits.
            if (input?.onChange) {
              waiting = undefined;
            }

            // The markers describe the text as it was: the first edit of a person clears them.
            if (drawn !== undefined) {
              drawMarkers(current.model, undefined);
              drawn = undefined;
            }
          }

          presentation?.invalidate();
          if (active && !current.muted && !input?.readOnly && input?.onChange) {
            input.onChange(current.text(), { history: event.isUndoing || event.isRedoing });
          }
        });
      }

      if (next.uri !== previous?.uri || language !== before || next.schema !== previous.schema) {
        rejected = !lease.configure(language, next.schema);
        publishProblems();
      } else if (nextDiagnostics !== previousDiagnostics) {
        publishProblems();
      }

      if (next.value !== previous?.value || next.uri !== previous?.uri) {
        waiting = undefined;
        if (fresh) {
          lease.sync(next.value, next.readOnly !== true && next.undoRestarts !== true);
        } else if (composing) {
          waiting = next.value;
        } else {
          bring(next.value);
        }
      }

      // A document that is opened has a place of its own, the one the caller says when it does (the focus is not taken): the caller is told it, as it is told each move after it.
      if (fresh) {
        if (next.openAt !== undefined) {
          widget.setSelection(placeOf(next.openAt));
        }

        reportSelection();
      }

      if (next.markers !== previous?.markers || (fresh && next.markers !== undefined)) {
        drawMarkers(lease.model, next.markers);
        drawn = next.markers;
      }

      // What the caller points at is in the text as it is now: the text is in sync before the range is read, and a request that is the one made before is not made again.
      if (next.select !== undefined && next.select !== previous?.select) {
        select(next.select);
      }

      if (!presentation && next.presentation) {
        presentation = createPresentation(widget, (marked) => {
          hasAnnotations = marked;
          if (!disposed) {
            publish();
          }
        });
      }

      const snapshot = next.presentation;
      // Keep automatic folds distinct from selections. Leave ordinary editor views alone.
      if (
        fresh ||
        (!automaticFolds && snapshot?.initialFolds !== previous?.presentation?.initialFolds)
      ) {
        const automatic =
          snapshot?.value === next.value &&
          snapshot.initialFolds?.some((fold) => fold.verified) === true;
        if (automatic !== automaticFolds) {
          automaticFolds = automatic;
          widget.updateOptions({ foldingHighlight: !automatic });
        }
      }

      presentation?.update(
        snapshot,
        active && snapshot?.value === next.value ? lease : undefined,
        !edited && !composing,
      );
      if (!previous && active && automaticFolds) {
        // Language setup and the verified fold run in preceding microtasks. Flush the
        // pending view once, without forcing a redraw or advancing a hidden surface.
        const opening = lease;
        queueMicrotask(() => {
          if (!disposed && active && lease === opening) {
            widget.render();
          }
        });
      }

      if (
        !previous &&
        (container.ownerDocument.activeElement === container ||
          (canFocus && next.autoFocus && container.getClientRects().length))
      ) {
        enter();
      }
    },
    dispose() {
      disposed = true;
      container.removeEventListener('focus', enter);
      escape?.dispose();
      runKey?.dispose();
      listKeys.forEach((key) => {
        key.dispose();
      });
      markers?.dispose();
      start.dispose();
      end.dispose();
      moved.dispose();
      disposeKeys();
      disposeWayOut();
      disposeAppearance();
      stopFollowing();
      detach();
      widget.dispose();
    },
  };
}

type ReviewState = {
  readonly uri: string;
  readonly editable: boolean;
  readonly wrapping: boolean;
  readonly preferInline: boolean;
  readonly view: editor.IDiffEditorViewState;
};
// A comparison can unmount while the source is active. Retain only its view state, not the
// baseline or diff worker, and let the workspace scope own the snapshot's lifetime.
const reviewStates = new WeakMap<EditorScope, ReviewState>();

export function createDiff(
  container: HTMLElement,
  scope: EditorScope,
  onControls: ControlsListener,
): EditorSurface<DiffEditorProps> {
  const widget = editor.createDiffEditor(container, {
    ...sharedOptions,
    ...initialFont(),
    folding: false,
    readOnly: true,
    domReadOnly: true,
    originalEditable: false,
    renderOverviewRuler: false,
    renderMarginRevertIcon: false,
  });
  const originalEditor = widget.getOriginalEditor();
  const modifiedEditor = widget.getModifiedEditor();
  // A hover or a "read-only" message can stand over a comparison, in either side.
  const stopFollowing = followOuterScroll(container, {
    render: (forceRedraw) => {
      originalEditor.render(forceRedraw);
      modifiedEditor.render(forceRedraw);
    },
  });
  const disposeAppearance = mountAppearance((font) => {
    widget.updateOptions(font);
  });
  const disposeKeys = bindRegionKeys(container);
  const disposeWayOut = bindWayOut(container);
  let input: DiffEditorProps | undefined;
  let original: ModelLease | undefined;
  let modified: ModelLease | undefined;
  let originalContent: IDisposable | undefined;
  let modifiedContent: IDisposable | undefined;
  let active = false;
  let wrapping = false;
  let preferInline = false;
  let hasChanges = false;
  let disposed = false;
  let composing = false;
  /** A comparison that is opened anew is scrolled to its first change, once it is computed. */
  let reveal = false;

  function toggleLayout() {
    if (disposed || !active || input?.layout !== undefined) {
      return;
    }

    preferInline = !preferInline;
    widget.updateOptions({ renderSideBySide: !preferInline });
    publish();
  }

  function run(command: EditorCommand) {
    if (disposed || !active) {
      return;
    }

    if ((command === 'next' || command === 'previous') && hasChanges) {
      widget.goToDiff(command);
      modifiedEditor.focus();
    } else if (command === 'wrap') {
      wrapping = !wrapping;
      widget.updateOptions({ diffWordWrap: wrapping ? 'on' : 'off' });
      publish();
    } else if (command === 'find' || command === 'line' || command === 'commands') {
      runAction(originalEditor.hasWidgetFocus() ? originalEditor : modifiedEditor, command);
    }
  }

  function publish() {
    const layout = input?.layout;
    onControls({
      run,
      wrapping,
      hasChanges,
      composing,
      inline: layout === undefined ? preferInline : layout === 'inline',
      toggleLayout: layout === undefined ? toggleLayout : undefined,
    });
  }

  function invalidateDiff() {
    if (hasChanges) {
      hasChanges = false;
      publish();
    }
  }

  function releaseModels() {
    originalContent?.dispose();
    modifiedContent?.dispose();
    if (input?.onChange) {
      modified?.model.pushStackElement();
    }

    invalidateDiff();
    widget.setModel(null);
    original?.release();
    modified?.release();
  }

  const diffChanges = widget.onDidUpdateDiff(() => {
    const next = (widget.getLineChanges()?.length ?? 0) !== 0;
    if (next !== hasChanges) {
      hasChanges = next;
      publish();
    }

    if (reveal && widget.getLineChanges()) {
      reveal = false;
      if (next) {
        widget.revealFirstDiff();
      }
    }
  });

  function label(code: editor.ICodeEditor, side: string) {
    const ariaLabel = `${input?.accessibleLabel}, ${side}`;
    if (code.getOption(editor.EditorOption.ariaLabel) !== ariaLabel) {
      code.updateOptions({ ariaLabel });
    }
  }

  const originalLabel = originalEditor.onDidChangeConfiguration((change) => {
    if (input && change.hasChanged(editor.EditorOption.ariaLabel)) {
      label(originalEditor, 'baseline');
    }
  });
  const modifiedLabel = modifiedEditor.onDidChangeConfiguration((change) => {
    if (input && change.hasChanged(editor.EditorOption.ariaLabel)) {
      label(modifiedEditor, 'current');
    }
  });
  const start = modifiedEditor.onDidCompositionStart(() => {
    composing = true;
    publish();
  });
  const end = modifiedEditor.onDidCompositionEnd(() => {
    composing = false;
    publish();
  });
  publish();

  return {
    update(next, visible) {
      const previous = input;
      input = next;
      const editable = next.onChange !== undefined;
      const wasEditable = previous?.onChange !== undefined;
      if (
        !previous ||
        editable !== wasEditable ||
        Boolean(next.schema) !== Boolean(previous.schema)
      ) {
        widget.updateOptions({
          readOnly: !editable,
          domReadOnly: !editable,
          renderMarginRevertIcon: editable,
          renderValidationDecorations: editable && next.schema ? 'on' : 'off',
        });
        originalEditor.updateOptions({
          readOnly: true,
          domReadOnly: true,
          renderValidationDecorations: 'off',
        });
      }

      if (active !== visible) {
        active = visible;
        if (active) {
          widget.layout();
        }
      }

      const modelChanged =
        !original || !modified || next.uri !== previous?.uri || editable !== wasEditable;
      const state = modelChanged ? reviewStates.get(scope) : undefined;
      const restored = state?.uri === next.uri && state.editable === editable ? state : undefined;
      if (modelChanged && !restored) {
        reviewStates.delete(scope);
      }

      if (modelChanged || next.layout !== previous?.layout) {
        if (modelChanged) {
          wrapping = restored?.wrapping ?? false;
          preferInline = restored?.preferInline ?? false;
        }

        widget.updateOptions({
          renderSideBySide: next.layout === undefined ? !preferInline : next.layout === 'split',
          useInlineViewWhenSpaceIsLimited: next.layout === undefined,
          diffWordWrap: wrapping ? 'on' : 'off',
        });
        publish();
      }

      if (next.accessibleLabel !== previous?.accessibleLabel) {
        label(originalEditor, 'baseline');
        label(modifiedEditor, 'current');
      }

      if (modelChanged) {
        releaseModels();
        original = models.acquire(scope, 'original', next.uri, next.language, next.original);
        const current = models.acquire(
          scope,
          editable ? 'source' : 'modified',
          next.uri,
          next.language,
          next.modified,
        );
        modified = current;
        widget.setModel({ original: original.model, modified: current.model });
        originalContent = original.model.onDidChangeContent(invalidateDiff);
        modifiedContent = current.model.onDidChangeContent(() => {
          invalidateDiff();
          if (active && !current.muted) {
            input?.onChange?.(current.text());
          }
        });
      }

      if (modelChanged || next.language !== previous?.language || next.schema !== previous.schema) {
        original?.configure(next.language);
        modified?.configure(next.language, editable ? next.schema : undefined);
      }

      if (modelChanged || next.original !== previous?.original) {
        original?.sync(next.original, false);
      }

      if (modelChanged || next.modified !== previous?.modified) {
        modified?.sync(next.modified, editable);
      }

      if (restored) {
        widget.restoreViewState(restored.view);
      }

      if (modelChanged) {
        reveal = !restored;
      }
    },
    dispose() {
      const view = widget.saveViewState();
      if (input && view) {
        reviewStates.set(scope, {
          uri: input.uri,
          editable: input.onChange !== undefined,
          preferInline,
          wrapping,
          view,
        });
      }

      disposed = true;
      start.dispose();
      end.dispose();
      diffChanges.dispose();
      disposeKeys();
      disposeWayOut();
      originalLabel.dispose();
      modifiedLabel.dispose();
      disposeAppearance();
      stopFollowing();
      releaseModels();
      widget.dispose();
    },
  };
}
