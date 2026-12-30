import {
  exactBody,
  type HostRecord,
  type ResourceType,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import { FormActions, LoadingRegion, Notice, Sheet } from '@omniviewdev/kit';
import {
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useInsertionEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentType,
  type ReactNode,
} from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import { lastingTabDraft } from '../../../shell/core/drafts';
import type { TabId, TabsStore } from '../../../shell/core/tabs';
import type { PageTab } from '../../../shell/tabs/PageHost';
import { useMaybeNotices } from '../../../shell/notices/context';
import { componentOf, lazyPart } from '../pages/lazyPart';
import type * as EditModule from './edit';
import type { EditSheetProps } from './edit';

// The edit of the object of one page, held above everything that the page is drawn through: the plugin's state, its catalog, the connection's target and the object's own read. A plugin that recovers or a connection that drops takes the page away
// and brings it back; the draft, and what the last write came to, stay. The page is of one object, and goes with the draft when the tab goes elsewhere. All of it is in memory.

const UNSURE = 'The change may have been saved. Check the object before you try again.';

/** The object as the page reads it now. */
export type LiveObject = {
  readonly record: HostRecord | undefined;
  /** The host answered that there is no object at the address. */
  readonly gone: boolean;
  readonly type: ResourceType;
  readonly refresh: () => Promise<void>;
};

/** What an edit begins with. */
export type EditTarget = {
  readonly plugin: string;
  readonly connection: string;
  readonly name: string;
  readonly type: ResourceType;
  readonly base: HostRecord;
};

type Came =
  | {
      readonly kind: 'saved';
      /** The revision the write was fenced by. */ readonly from: string;
      readonly elsewise: (stored: Value) => string | undefined;
    }
  | { readonly kind: 'unsure' };

export type ObjectEditor = {
  /** What of the last edit stays to be said: that it may have been saved, or that the server holds something else than was sent. */
  readonly came: string | undefined;
  /** The object shown may be from before a write, which is being read: no edit of it is offered meanwhile. */
  readonly held: boolean;
  readonly open: (target: EditTarget) => void;
  /** The page tells what it reads, and nothing when it is taken away. */
  readonly read: (live: LiveObject | undefined) => void;
};

const Context = createContext<ObjectEditor | undefined>(undefined);

export function useObjectEditor(): ObjectEditor {
  const editor = useContext(Context);
  if (editor === undefined) {
    throw new Error('A schema object page is drawn under its editor.');
  }

  return editor;
}

/** The tab the page of the object is drawn in. */
export type EditorTab = {
  readonly store: TabsStore;
  readonly id: TabId;
  readonly location: PageTab['location'];
};

/**
 * The draft of the sheet is the tab's (`flags.unsaved`), which the page does not know of: marked while it is there, and taken back once. A plugin that is loaded anew takes the marks of its tabs;
 * this draft outlives that, also on a tab behind another one, and its plugin's end does not drop it. A tab that went elsewhere is not marked for what it left.
 */
function useTabDraft(tab: EditorTab | undefined, unsaved: boolean): void {
  const { store: tabs, id: tabId } = tab ?? {};
  const { key, generation } = tab?.location ?? {};
  const marked = useRef(false);
  const mark = useCallback((): void => {
    if (tabs === undefined || tabId === undefined) {
      return;
    }

    const now = tabs.getSnapshot().tabs[tabId]?.location;
    if (now?.key === key && now?.generation === generation) {
      tabs.setUnsaved(tabId, true);
    }
  }, [tabs, tabId, key, generation]);
  // An insertion effect: `Activity` releases the layout effects of a tab behind another one, and its mark has to be set again there too.
  useInsertionEffect(() => {
    if (!unsaved || tabs === undefined || tabId === undefined) {
      return undefined;
    }

    const outlives = lastingTabDraft(tabId);
    const unsubscribe = tabs.subscribe(mark);
    return () => {
      unsubscribe();
      outlives();
    };
  }, [tabs, tabId, unsaved, mark]);
  // Behind another tab, too, where a save may end: after the commit, for it draws the strip again, and not once the draft holds a change again.
  useInsertionEffect(() => {
    if (unsaved || !marked.current || tabs === undefined || tabId === undefined) {
      return undefined;
    }

    let live = true;
    queueMicrotask(() => {
      if (live && marked.current) {
        marked.current = false;
        tabs.setUnsaved(tabId, false);
      }
    });
    return () => {
      live = false;
    };
  }, [tabs, tabId, unsaved]);
  // On screen it is marked and taken back at once.
  useLayoutEffect(() => {
    if (unsaved) {
      marked.current = true;
      mark();
    } else if (marked.current && tabs !== undefined && tabId !== undefined) {
      marked.current = false;
      tabs.setUnsaved(tabId, false);
    }
  }, [tabs, tabId, unsaved, mark]);
}

/** `retry` forgets an editor that did not load, so that it is asked for again. */
type PartProps = EditSheetProps & { readonly retry: () => void };

/** The editor that did not load says so; nothing was changed. */
function Unloaded({ name, onClose, retry }: PartProps) {
  const close = () => {
    // The next edit asks for the editor again.
    retry();
    onClose(false);
  };

  return (
    <Sheet
      title="Editor not opened"
      size="narrow"
      onClose={close}
      footer={
        <FormActions
          cancel={{ label: 'Close editor', onSelect: close }}
          primary={{ label: 'Try again', onSelect: retry }}
          autoFocus="cancel"
        />
      }
    >
      <Notice tone="error" live="alert">{`${name} cannot be edited now.`}</Notice>
    </Sheet>
  );
}

/** What stands while the editor loads: that it is coming, and the way to call it off. */
function Coming({ onClose }: { readonly onClose: () => void }) {
  return (
    <Sheet
      title="Opening editor"
      size="narrow"
      onClose={onClose}
      footer={<FormActions cancel={{ label: 'Cancel', onSelect: onClose }} autoFocus="cancel" />}
    >
      <LoadingRegion label="Loading the editor" />
    </Sheet>
  );
}

// The editor, its draft and its form load with the first edit: nothing of a dialog is in the entry but what opens it.
const loadEditor = lazyPart(async () => import('./edit'));
const editPart = () =>
  lazy(
    componentOf<typeof EditModule, ComponentType<PartProps>>(
      loadEditor,
      (module) => module.EditSheet,
      Unloaded,
    ),
  );
let shared = editPart();

/** Asked where Edit is offered, so that the editor is there when it is chosen. A load that failed is asked for anew by the next. */
export async function preloadEditor(): Promise<void> {
  await loadEditor().catch(() => undefined);
}

export function ObjectEditorHold({
  children,
  tab,
}: {
  readonly children: ReactNode;
  readonly tab?: EditorTab | undefined;
}) {
  const [live, setLive] = useState<LiveObject>();
  // The type as the page last read it: what the draft is drawn by while the page is away.
  const [seen, setSeen] = useState<ResourceType>();
  const [editing, setEditing] = useState<EditTarget>();
  const [came, setCame] = useState<Came>();
  const [released, setReleased] = useState(false);
  // The sheet holds what a person changed.
  const [drafted, setDrafted] = useState(false);
  useTabDraft(tab, editing !== undefined && drafted);
  // The editor's part is the module's, held in state so that a new one is drawn.
  const [EditSheet, setEditSheet] = useState(() => shared);
  // Only a read at another revision is of the object with the write in it: the write was fenced, so nothing else is between the two.
  const fresh =
    came?.kind === 'saved' &&
    live?.record !== undefined &&
    live.record.record.sourceRevision !== came.from;
  const held = came?.kind === 'saved' && !fresh && !released;
  const elsewise =
    came?.kind === 'saved' && fresh ? came.elsewise(exactBody(live.record.record)) : undefined;
  const sentence =
    came?.kind === 'unsure'
      ? UNSURE
      : elsewise === undefined
        ? undefined
        : `The server stored something else: ${elsewise}.`;
  const notices = useMaybeNotices();
  const editor = useMemo<ObjectEditor>(
    () => ({
      came: sentence,
      held,
      open: (target) => {
        setCame(undefined);
        setReleased(false);
        setDrafted(false);
        setEditing(target);
      },
      read: (next) => {
        setLive(next);
        if (next !== undefined) {
          setSeen(next.type);
        }
      },
    }),
    [sentence, held],
  );

  return (
    <Context.Provider value={editor}>
      {children}
      {editing === undefined ? null : (
        <PlacementBoundary
          placement="object edit"
          resetKey={editing.base.record.reference.incarnation ?? ''}
          fallback={() => null}
        >
          <Suspense
            fallback={
              <Coming
                onClose={() => {
                  setEditing(undefined);
                }}
              />
            }
          >
            <EditSheet
              retry={() => {
                shared = editPart();
                setEditSheet(() => shared);
              }}
              key={editing.base.record.reference.incarnation}
              plugin={editing.plugin}
              connection={editing.connection}
              name={editing.name}
              type={live?.type ?? seen ?? editing.type}
              base={editing.base}
              latest={live?.record}
              gone={live?.gone ?? false}
              refresh={() => {
                void live?.refresh();
              }}
              onDraft={setDrafted}
              onClose={(unsure) => {
                setDrafted(false);
                setEditing(undefined);
                if (unsure) {
                  setCame({ kind: 'unsure' });
                  void live?.refresh();
                }
              }}
              onSaved={(from, differs) => {
                setDrafted(false);
                setEditing(undefined);
                setCame({ kind: 'saved', from, elsewise: differs });
                setReleased(false);
                notices?.store.notify({ severity: 'success', title: 'Saved', initiator: 'user' });
                // The read may fail or bring nothing new: the write was fenced, so Edit comes back either way.
                void (live?.refresh() ?? Promise.resolve()).finally(() => {
                  setReleased(true);
                });
              }}
            />
          </Suspense>
        </PlacementBoundary>
      )}
    </Context.Provider>
  );
}
