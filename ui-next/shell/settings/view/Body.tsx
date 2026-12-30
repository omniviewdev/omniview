import { Button, Text, requestEntry } from '@omniviewdev/kit';
import {
  Activity,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import type { FormStore } from '../../core/fields';
import { useSuspendedModals } from '../../tabs/modals';
import { DraftScope } from '../../useHeldDraft';
import { SettingsJumpContext, SettingsWindowShown, type SettingsJump } from '../context';
import type { PageMemory } from '../host';
import type { SettingsModel } from '../model/adapter';
import type { SessionState, SettingsSession } from '../model/session';
import { preloadPages, SettingsSlots } from './coreSlots';
import { Nav, type NavNotice } from './Nav';
import { Page, type HeadingLevel, type PageView } from './Page';
import { sectionsOfPage } from './sectionTree';
import { focusSetting } from './SettingRow';
import styles from './Body.module.css';
import { addListener, tellAll } from '../../../listen';

type ReadyProps = {
  readonly headingLevel: HeadingLevel;
  readonly model: SettingsModel;
  readonly form: FormStore;
  readonly session: SettingsSession;
  readonly memory: PageMemory;
  readonly request: number;
};

/** Which pages hold a draft. Told after the commit that held one or let it go, because the holding is done where nothing may be drawn again (`useHeldDraft`). */
function createDraftingPages() {
  const counts = new Map<string, number>();
  const scopes = new Map<string, () => () => void>();
  const listeners = new Set<() => void>();
  const count = (page: string, by: number): void => {
    const next = (counts.get(page) ?? 0) + by;
    if (next > 0) {
      counts.set(page, next);
    } else {
      counts.delete(page);
    }

    queueMicrotask(() => {
      tellAll(listeners);
    });
  };

  return {
    subscribe: (listener: () => void) => addListener(listeners, listener),
    getSnapshot: (): string => [...counts.keys()].sort().join('\n'),
    /** What a draft of `page` is told to: one for the life of the body, so that a page's drafts are not taken anew at each draw. */
    scopeOf: (page: string): (() => () => void) => {
      let scope = scopes.get(page);
      if (scope === undefined) {
        scope = () => {
          count(page, 1);
          return () => {
            count(page, -1);
          };
        };

        scopes.set(page, scope);
      }

      return scope;
    },
  };
}

/** One page, on screen or kept out of sight with its draft. A modal dialog of a page that is out of sight would leave the window answering nothing: it waits, and is back with its page. */
function KeptPage({ shown, children }: { readonly shown: boolean; readonly children: ReactNode }) {
  const surface = useRef<HTMLDivElement>(null);
  useSuspendedModals(surface, shown);
  return (
    // The box stays outside `Activity`, which takes the refs of what it hides.
    <div
      ref={surface}
      className={styles.content}
      data-ov-area="content"
      data-settings-part="content"
      hidden={!shown}
    >
      <Activity mode={shown ? 'visible' : 'hidden'}>{children}</Activity>
    </div>
  );
}

/** A refused draft does not outlive its field (S125): the page being entered starts from what the host has applied, so a value the host refused when the page was left is not found waiting on the way back. */
function dropRefused(form: FormStore, ids: readonly string[]): void {
  for (const id of ids) {
    const field = form.field(id);
    // A secret the host refused is no validation: the field still holds the typed text in the form's vault and reads "Changed" over an input that looks empty. It never outlives its view: the text stays in the input while the person is on the page and is gone when the page is entered again.
    if (
      field !== undefined &&
      ((field.dirty && field.validation === 'invalid') || field.secret?.changed === true)
    ) {
      form.revert(id);
    }
  }
}

function clearSecrets(model: SettingsModel, form: FormStore): void {
  for (const page of model.pages) {
    for (const id of page.fields) {
      if (form.field(id)?.secret?.changed === true) {
        form.revert(id);
      }
    }
  }
}

/** The page's revert: how many of its settings the host holds differently than when this window opened Settings, and the way back. Re-read whenever the page's form changes. */
function PageWithRevert({
  page,
  ...rest
}: {
  readonly page: PageView;
  readonly pages: readonly PageView[];
  readonly onSelect: (id: string) => void;
  readonly headingLevel: HeadingLevel;
}) {
  const { form, session, fields } = page;
  const key = useSyncExternalStore(form.subscribe, () =>
    session.changedSinceOpen(fields).join('\n'),
  );
  const changes = key === '' ? 0 : key.split('\n').length;
  const [failed, setFailed] = useState(false);
  return (
    <Page
      page={page}
      {...rest}
      changes={changes}
      revertFailed={failed}
      onRevert={() => {
        setFailed(false);
        void session.revertToOpen(fields).then((reverted) => {
          setFailed(!reverted);
        });
      }}
    />
  );
}

function Ready({ headingLevel, model, form, session, memory, request }: ReadyProps) {
  const plugins = useSyncExternalStore(session.plugins.subscribe, session.plugins.getSnapshot);
  // A plugin that was reloaded, updated, stopped or removed invalidates what its views held: the slots' resolvers move that plugin's epoch, and no other's.
  const slots = useContext(SettingsSlots);
  useEffect(() => session.plugins.onReloaded(slots.fence), [session, slots]);
  const { pages, notices, loading, unavailable } = useMemo(() => {
    const pages: PageView[] = model.pages.map((page) => ({
      ...page,
      branch: 'core',
      sections: sectionsOfPage(model.schema.sections, page.fields),
      form,
      session,
    }));
    const notices: NavNotice[] = [];
    const unavailable = new Map<string, Exclude<SessionState, { phase: 'ready' }>>();
    let loading = plugins.phase === 'loading';
    if (plugins.phase === 'failed') {
      notices.push({
        id: 'notice:inventory',
        label: 'Couldn’t list plugins. Retry',
        retry: session.plugins.refresh,
      });
    }

    for (const plugin of plugins.entries) {
      const state = plugin.session.getState();
      if (state.phase !== 'ready') {
        unavailable.set(plugin.id, state);
      }

      if (state.phase === 'loading') {
        loading = true;
        if (state.warning) {
          notices.push({ id: `warning:${plugin.id}`, label: `${plugin.title}: ${state.warning}` });
        }
      } else if (state.phase === 'failed') {
        const message = state.warning
          ? `${plugin.title}: ${state.warning}`
          : `Couldn’t load settings for ${plugin.title}.`;
        notices.push({
          id: `retry:${plugin.id}`,
          label: `${message} Retry`,
          retry: plugin.session.load,
        });
      } else {
        // Every page the plugin declares: the root keeps the plugin's id and name, each other one nests under its declared parent.
        const root =
          state.model.pages.find((candidate) => candidate.parent === undefined) ??
          state.model.pages[0];
        const idOf = (declaredId: string): string =>
          declaredId === root?.id ? plugin.id : `${plugin.id}/${declaredId}`;
        for (const declared of state.model.pages) {
          const isRoot = declared === root;
          pages.push({
            id: idOf(declared.id),
            ...(isRoot
              ? {}
              : {
                  parent:
                    declared.parent !== undefined &&
                    state.model.pages.some((candidate) => candidate.id === declared.parent)
                      ? idOf(declared.parent)
                      : plugin.id,
                }),
            title: isRoot ? plugin.title : declared.title,
            description: isRoot ? plugin.description : declared.description,
            icon: isRoot ? plugin.icon : declared.icon,
            ...(isRoot ? { iconUrl: plugin.iconUrl } : {}),
            order: declared.order,
            keywords: declared.keywords,
            page: declared.page,
            pageOnly: declared.pageOnly,
            editors: declared.editors,
            fields: declared.fields,
            sections: sectionsOfPage(state.model.schema.sections, declared.fields),
            branch: 'plugins',
            pluginId: plugin.pluginId,
            declaredId: declared.id,
            form: state.form,
            session: plugin.session,
          });
        }
      }
    }

    if (loading) {
      notices.push({ id: 'notice:loading', label: 'Loading plugin settings…' });
    }

    return { pages, notices, loading, unavailable };
  }, [model, form, session, plugins]);

  const [selected, setSelected] = useState<string | undefined>(() => memory.get() ?? pages[0]?.id);
  const [jump, setJump] = useState<SettingsJump>();
  // A new native request names a page: it is gone to as by the sidebar, and what is being written on another page stays with it.
  const [answered, setAnswered] = useState(request);
  if (answered !== request) {
    setAnswered(request);
    setSelected(memory.get() ?? selected);
    setJump(undefined);
  }

  const wanted = pages.find((candidate) => candidate.id === selected);
  // A page nested under a plugin's page (`plugin/<id>/<page>`) belongs to the plugin whose id is the first two parts.
  const owner =
    selected?.startsWith('plugin/') === true ? selected.split('/', 2).join('/') : undefined;
  const selectedState =
    selected === undefined
      ? undefined
      : (unavailable.get(selected) ?? (owner === undefined ? undefined : unavailable.get(owner)));
  const warning = selectedState?.warning;
  // A discovered plugin with no exposed settings keeps its explicit target, and so does a page of a plugin that is not available now.
  const pluginTarget =
    owner !== undefined &&
    (plugins.phase !== 'ready' ||
      plugins.entries.some((plugin) => plugin.id === selected) ||
      (selected !== owner && unavailable.has(owner)));
  const page = wanted ?? (pluginTarget ? undefined : pages[0]);
  const pageId = page?.id;
  if (!pluginTarget && pageId !== selected) {
    setSelected(pageId);
  }

  useEffect(() => {
    if (pageId !== undefined) {
      memory.set(pageId);
    }
  }, [memory, pageId]);

  const layout = useRef<HTMLDivElement>(null);
  const shown = useContext(SettingsWindowShown);
  // The same search opens both the native window and the sheet, even before plugin discovery finishes, and again at each new native request. A window that was hidden has lost its focus: it goes there when it is shown.
  useEffect(() => {
    if (!shown) {
      return undefined;
    }

    const root = layout.current;
    const active = document.activeElement;
    const caption = root
      ?.closest('[data-window-part="settings"]')
      ?.querySelector('[data-window-part="caption"] button');
    if (
      root &&
      (active === document.body ||
        active === caption ||
        active === root.closest('dialog')?.querySelector('[data-ov-part="close"]'))
    ) {
      return requestEntry(root);
    }

    return undefined;
  }, [request, shown]);

  // A fresh Body, or a new native request, cannot inherit a secret from an input that no longer exists.
  useEffect(() => {
    clearSecrets(model, form);
    for (const plugin of session.plugins.getSnapshot().entries) {
      const state = plugin.session.getState();
      if (state.phase === 'ready') {
        clearSecrets(state.model, state.form);
      }
    }
  }, [form, model, session, request]);

  const select = (id: string) => {
    if (id === pageId) {
      return;
    }

    const entered = pages.find((candidate) => candidate.id === id);
    if (!entered) {
      return;
    }

    dropRefused(entered.form, entered.fields);
    setSelected(id);
    // A page entered from the sidebar is not a search result: the last result's jump does not come back with its page. A result sets its jump after this.
    setJump(undefined);
  };

  useLayoutEffect(() => {
    if (!jump || !layout.current) {
      return;
    }

    const pageItem = layout.current.querySelector<HTMLElement>(
      'nav [role="treeitem"][aria-selected="true"]',
    );
    if (pageItem?.dataset.ovId !== jump.page) {
      return;
    }

    pageItem.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    if (jump.field !== undefined) {
      // Plugin field IDs are opaque, so never interpolate one into a selector.
      // Of the page on screen: one that is kept out of sight can hold a row of the same name.
      const shown = [
        ...layout.current.querySelectorAll<HTMLElement>('[data-settings-part="content"]'),
      ].find((content) => !content.hidden);
      for (const row of shown?.querySelectorAll<HTMLElement>('[data-settings-row]') ?? []) {
        if (row.dataset.settingsRow === jump.field) {
          focusSetting(row);
          row.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
          return;
        }
      }
    }

    pageItem.focus({ preventScroll: true });
  }, [jump]);
  // The page on screen, and with it, out of sight, each page that holds a draft: whatever takes the person elsewhere, it is there when they return.
  const [drafting] = useState(createDraftingPages);
  const kept = useSyncExternalStore(drafting.subscribe, drafting.getSnapshot).split('\n');
  const drawn = pages.filter((candidate) => candidate.id === pageId || kept.includes(candidate.id));
  const announcements = (page?.session ?? session).announcements;
  const said = useSyncExternalStore(announcements.subscribe, announcements.getSnapshot);
  const pageState = pluginTarget
    ? selectedState?.phase === 'failed' || plugins.phase === 'failed'
      ? 'unavailable'
      : plugins.phase === 'loading' || selectedState?.phase === 'loading'
        ? 'loading'
        : 'empty'
    : loading
      ? 'loading'
      : notices.length > 0
        ? 'unavailable'
        : 'empty';

  return (
    <>
      <div ref={layout} className={styles.layout} data-settings-part="layout">
        {/* A new request starts the sidebar again: a search that was left there is not what was asked for. */}
        <Nav
          key={request}
          pages={pages}
          notices={notices}
          selected={pageId}
          onSelect={select}
          onResult={(id, field, matcher) => {
            select(id);
            setJump({ page: id, field, matcher });
          }}
        />
        {/* Each page starts at its top, without moving the sidebar. */}
        {drawn.map((each) => (
          <KeptPage key={each.id} shown={each.id === pageId}>
            <DraftScope value={drafting.scopeOf(each.id)}>
              <SettingsJumpContext value={jump?.page === each.id ? jump : undefined}>
                <PageWithRevert
                  page={each}
                  pages={pages}
                  onSelect={select}
                  headingLevel={headingLevel}
                />
              </SettingsJumpContext>
            </DraftScope>
          </KeptPage>
        ))}
        {page ? null : (
          <div className={styles.content} data-ov-area="content" data-settings-part="content">
            <div
              className={styles.state}
              role="status"
              data-settings-part="state"
              data-settings-state={pageState}
            >
              {pageState === 'loading' ? (
                <Text tone="muted">{warning ?? 'Loading settings…'}</Text>
              ) : (
                <Text>
                  {pageState === 'empty'
                    ? pluginTarget
                      ? 'This plugin has no settings to show.'
                      : 'The host has no settings to show.'
                    : `${warning ?? 'Couldn’t load plugin settings.'} Retry from the sidebar.`}
                </Text>
              )}
            </div>
          </div>
        )}
      </div>
      <div className={styles.live} role="status" aria-live="polite" data-settings-part="live">
        {said.text}
      </div>
    </>
  );
}

function Failed({ session }: { readonly session: SettingsSession }) {
  const state = useRef<HTMLDivElement>(null);
  // The one thing to do is the thing the keyboard is on.
  useEffect(() => {
    state.current?.querySelector<HTMLElement>('button')?.focus({ preventScroll: true });
  }, []);

  return (
    <div
      ref={state}
      className={styles.state}
      role="alert"
      data-settings-part="state"
      data-settings-state="failed"
    >
      <Text variant="title">Couldn’t load settings</Text>
      <Text tone="muted" variant="caption">
        Omniview didn’t answer. Try again.
      </Text>
      <Button
        icon="refresh"
        data-settings-part="retry"
        onClick={() => {
          session.load();
        }}
      >
        Retry
      </Button>
    </div>
  );
}

export type BodyProps = {
  readonly session: SettingsSession;
  readonly page: PageMemory;
  /** The level of the page's heading: the one under the container's own title (the sheet's is an h2, the window's an h1). */
  readonly headingLevel: HeadingLevel;
  /** Counts up each time the host asks for a page: the body goes to the page the memory names. Absent: nothing asks. */
  readonly request?: number | undefined;
};

/**
 * What Settings is, in whichever container holds it (the sheet in a window with no native windows, the Settings window where there are): the pages on the left and the page on the right, or loading, or failed with Retry, or
 * nothing to show, from the session; and a polite live region of its own that says what the form announces (S127). One component, so that the two containers cannot differ in what they draw.
 */
export function Body({ session, page: memory, headingLevel, request = 0 }: BodyProps) {
  const state = useSyncExternalStore(session.subscribe, session.getState);
  useEffect(preloadPages, []);
  // A page that was not looking (a laptop that slept, a tab in the background, a dropped events connection that came back) asks the host again when it is looked at: the host's `settings/changed` is not replayed.
  useEffect(() => {
    const ask = (): void => {
      if (document.visibilityState === 'visible') {
        session.refresh();
      }
    };

    document.addEventListener('visibilitychange', ask);
    window.addEventListener('focus', ask);
    window.addEventListener('online', ask);
    return () => {
      document.removeEventListener('visibilitychange', ask);
      window.removeEventListener('focus', ask);
      window.removeEventListener('online', ask);
    };
  }, [session]);
  return (
    <div className={styles.body}>
      {state.phase === 'ready' ? (
        <Ready
          headingLevel={headingLevel}
          model={state.model}
          form={state.form}
          session={session}
          memory={memory}
          request={request}
        />
      ) : state.phase === 'failed' ? (
        <Failed session={session} />
      ) : (
        <div
          className={styles.state}
          role="status"
          data-settings-part="state"
          data-settings-state="loading"
        >
          <Text tone="muted">Loading settings…</Text>
        </div>
      )}
    </div>
  );
}
