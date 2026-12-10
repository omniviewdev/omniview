import { createContext, useCallback, useMemo, useState, type ReactElement, type ReactNode } from 'react';
import type { EditorCommand, EditorControls, EditorScope } from '../CodeEditor/editorState';
import editorStyles from '../CodeEditor/Editor.module.css';
import { EditorProblemIndicator } from '../CodeEditor/EditorStatus';
import type { IconName } from '../Icon';
import { IconButton } from '../IconButton';
import { menuTrigger, useMenu, type MenuItem } from '../Menu';

export type EditorView = 'source' | 'form' | 'review';

export type EditorViewOption = {
  readonly value: EditorView;
  readonly label: string;
  readonly disabledReason?: string | undefined;
};

export type EditorWorkspaceProps = {
  /** Selected view. The caller owns the draft and when a view change is allowed. */
  readonly view: EditorView;
  readonly views: readonly EditorViewOption[];
  readonly onViewChange: (view: EditorView) => void;
  /** Keep the source child mounted and hidden during review to retain selection and undo. */
  readonly children: ReactNode;
  /** A caller-owned command at the start of the toolbar, ahead of the document identity. */
  readonly leading?: ReactNode;
  /** A document label, or an interactive identity and status that can shrink with the toolbar. */
  readonly identity?: string | ReactElement | undefined;
  /** Opens the same document in a sheet, if the caller can do so. */
  readonly onOpenInSheet?: (() => void) | undefined;
  /** Essential caller-owned controls that must remain reachable at narrow widths. */
  readonly actions?: ReactNode;
  /** Caller-owned commands and settings kept in More editor actions. */
  readonly moreActions?: readonly MenuItem[] | undefined;
};

type Slot = 'source' | 'review';
type Registration = { owner: string; controls: EditorControls };
type WorkspaceLink = {
  readonly view: EditorView;
  readonly scope: EditorScope;
  readonly publish: (slot: Slot, owner: string, controls: EditorControls | null) => void;
};

export const EditorWorkspaceContext = createContext<WorkspaceLink | null>(null);

const viewIcon = { source: 'code', form: 'layout-list', review: 'split' } as const satisfies Record<EditorView, IconName>;
const descriptions = {
  find: { label: 'Find', icon: 'search' },
  symbols: { label: 'Symbols', icon: 'list-ordered' },
  previous: { label: 'Previous change', icon: 'arrow-up' },
  next: { label: 'Next change', icon: 'arrow-down' },
  line: { label: 'Go to line or column', icon: 'list-ordered' },
  fold: { label: 'Fold region', icon: 'chevron-right' },
  unfold: { label: 'Unfold region', icon: 'chevron-down' },
  wrap: { label: 'Wrap lines', icon: 'wrap-text' },
  annotations: { label: 'Line annotations', icon: 'status-info' },
  commands: { label: 'Editor commands', icon: 'square-terminal' },
} as const satisfies Record<EditorCommand, { label: string; icon: IconName }>;

/** One command lane for source, optional form and review. Editor children publish only capabilities, never source. */
export function EditorWorkspace({ view, views, onViewChange, leading, identity, onOpenInSheet, actions, moreActions, children }: EditorWorkspaceProps) {
  const [scope] = useState<EditorScope>(() => ({}));
  const [registered, setRegistered] = useState<Record<Slot, readonly Registration[]>>(() => ({ source: [], review: [] }));
  const publish = useCallback<WorkspaceLink['publish']>((slot, owner, controls) => {
    setRegistered((current) => {
      const previous = current[slot];
      const index = previous.findIndex((registration) => registration.owner === owner);
      if (controls === null) {
        return index < 0 ? current : { ...current, [slot]: previous.filter((registration) => registration.owner !== owner) };
      }

      const next = previous.slice();
      // Publishing new diagnostics must not change which editor owns the toolbar.
      next[index < 0 ? next.length : index] = { owner, controls };
      return { ...current, [slot]: next };
    });
  }, []);
  const registration = view === 'form' ? undefined : registered[view].at(-1);
  const controls = registration?.controls;
  const composing = controls?.composing === true;
  const hasEditor = view !== 'form' || views.some(option => option.value !== 'form');
  const hasLeading = leading != null;
  const interactiveIdentity = identity !== undefined && typeof identity !== 'string';
  const size = interactiveIdentity ? 'row' : 'standard';
  const hasMoreActions = onOpenInSheet !== undefined || (moreActions?.length ?? 0) > 0;

  const mode = useMenu(() => [{
    kind: 'radio', id: 'view', value: view,
    options: views.map((option) => ({ id: option.value, label: option.label, disabled: option.disabledReason })),
    onChange(value) {
      const option = views.find((candidate) => candidate.value === value);
      if (option && !option.disabledReason && !composing) {
        onViewChange(option.value);
      }
    },
  }], `${view}:${composing}`);

  const disabledReason = (command: EditorCommand) => {
    if (!controls) {
      return view === 'form' ? 'Open an editor view to use this command.' : 'Editor is loading.';
    }

    if (command === 'previous' || command === 'next') {
      return controls.hasChanges ? undefined : 'There are no computed changes.';
    }

    return undefined;
  };

  const editorRevision = `${view}:${registration?.owner}:${controls?.hasChanges}:${controls?.wrapping}:${controls?.inline}:${controls?.toggleLayout !== undefined}:${controls?.hasAnnotations}`;
  const moreRevision = useMemo(() => ({ editorRevision, moreActions, onOpenInSheet }), [editorRevision, moreActions, onOpenInSheet]);
  const more = useMenu(() => {
    const items: MenuItem[] = [];
    const add = (command: EditorCommand) => {
      items.push({ kind: 'action', id: command, ...descriptions[command], disabled: disabledReason(command), onSelect: () => controls?.run(command) });
    };

    if (onOpenInSheet) {
      items.push({ kind: 'action', id: 'sheet', label: 'Open in sheet', icon: 'external-link', onSelect: onOpenInSheet });
    }

    if (view !== 'form') {
      if (view === 'source') {
        add('symbols');
      } else {
        add('previous');
        add('next');
      }

      add('line');
      if (view === 'source') {
        add('fold');
        add('unfold');
        if (controls?.hasAnnotations) {
          add('annotations');
        }
      }

      items.push({ kind: 'checkbox', id: 'wrap', ...descriptions.wrap, checked: controls?.wrapping ?? false, disabled: disabledReason('wrap'), onChange: () => controls?.run('wrap') });
      if (controls?.toggleLayout) {
        items.push({ kind: 'checkbox', id: 'layout', label: 'Show changes inline', icon: 'split', checked: controls.inline ?? false, onChange: controls.toggleLayout });
      }

      add('commands');
    }

    if (moreActions) {
      for (const item of moreActions) {
        items.push(item);
      }
    }

    return items;
  }, moreRevision);
  const picked = views.find((entry) => entry.value === view);
  const modeLabel = picked ? `Editor view: ${picked.label}` : '';
  return (
    <EditorWorkspaceContext.Provider value={{ view, scope, publish }}>
      <div className={editorStyles.workspace} data-ov-editor-workspace="">
        <div className={editorStyles.lane} role="group" aria-label="Editor toolbar" data-ov-editor-toolbar="" data-ov-editor-context={interactiveIdentity ? '' : undefined}>
          {hasLeading && <div className={editorStyles.laneGroup}>{leading}</div>}
          {interactiveIdentity && <div className={editorStyles.context}>{identity}</div>}
          <div className={editorStyles.laneGroup}>
            {views.length > 1 && picked && (
              <IconButton size={size} icon={viewIcon[view]} label={modeLabel} {...menuTrigger(mode)}
                data-ov-tip={modeLabel} data-ov-menu-label="Editor view"
                disabledReason={composing ? 'Finish text composition to change views.' : undefined} />
            )}
          </div>
          {typeof identity === 'string' && identity && <span className={editorStyles.identity} data-ov-tip={identity}>{identity}</span>}
          {hasEditor && <IconButton size={size} variant="ghost" icon={descriptions.find.icon} label={descriptions.find.label} data-ov-tip={descriptions.find.label}
            disabledReason={disabledReason('find')} onClick={() => controls?.run('find')} />}
          <div className={editorStyles.essentials}>
            {controls?.problems
              ? <EditorProblemIndicator problems={controls.problems} size={size} />
              : interactiveIdentity && hasEditor && <IconButton size={size} variant="ghost" icon="status-info" label="Document diagnostics"
                disabledReason={view === 'source' ? 'Editor is loading.' : 'Open YAML to inspect diagnostics.'} />}
            {actions}
          </div>
          {(hasEditor || hasMoreActions) && (
            <IconButton size={size} variant="ghost" icon="ellipsis" label="More editor actions" {...menuTrigger(more)} data-ov-tip="More editor actions"
              data-ov-menu-label="More editor actions" disabledReason={view === 'form' && !hasMoreActions ? 'There are no editor actions in this view.' : undefined} />
          )}
        </div>
        <div className={editorStyles.body}>{children}</div>
      </div>
    </EditorWorkspaceContext.Provider>
  );
}
