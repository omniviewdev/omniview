import { useCallback, useEffect, useRef, useState } from 'react';
import { categoryOf, missing, withLiteral } from './model';
import type { Draft, Form, IssueLink, LaunchClient, Preview, ReportClient, SaveResult } from './types';

export type Outcome =
  | { readonly kind: 'issue'; readonly link: IssueLink }
  | { readonly kind: 'saved'; readonly result: SaveResult };

export type PreviewState = { readonly id: string; readonly title: string; readonly preview: Preview | undefined; readonly error: string | undefined };

function messageOf(error: unknown): string {
  return error instanceof Error && error.message !== '' ? error.message : 'The host could not do that.';
}

const EMPTY: Form = { category: 'bug', title: '', description: '', steps: '', plugin: '' };

/**
 * The window's state: the host's draft and the form the person fills in. The host holds the draft (the collected, redacted items); the form is held here and goes with each action, so
 * typing asks the host nothing. A change that needs the items collected again (the category, the plugin, a text to hide) asks for a rebuild, and only the answer to the newest ask is kept.
 */
export function useReport(client: ReportClient, launches: LaunchClient) {
  const [draft, setDraft] = useState<Draft>();
  const [form, setForm] = useState<Form>(EMPTY);
  const [crashId, setCrashId] = useState('');
  const [building, setBuilding] = useState(true);
  const [busy, setBusy] = useState<'issue' | 'save' | undefined>();
  const [error, setError] = useState<string>();
  const [outcome, setOutcome] = useState<Outcome>();
  const [preview, setPreview] = useState<PreviewState>();
  const newest = useRef(0);
  const current = useRef(draft);
  current.current = draft;

  const settle = useCallback((next: Draft): void => {
    setDraft(next);
    setCrashId(next.crashId);
    setError(undefined);
  }, []);

  /** Runs a host call that answers a draft; a later call makes the answer of an earlier one stale. */
  const ask = useCallback(
    async (call: () => Promise<Draft>): Promise<void> => {
      newest.current += 1;
      const mine = newest.current;
      setBuilding(true);
      try {
        const next = await call();
        if (mine === newest.current) {
          settle(next);
        }
      } catch (cause: unknown) {
        if (mine === newest.current) {
          setError(messageOf(cause));
        }
      } finally {
        if (mine === newest.current) {
          setBuilding(false);
        }
      }
    },
    [settle],
  );

  // A launch starts a draft. A launch that arrives while the window is open (the menu used again) keeps what was typed and starts the draft over for the new category and plugin.
  useEffect(() => {
    let live = true;
    let seen = -1;
    const start = (launch: { readonly requestId: number; readonly category: string; readonly plugin: string; readonly crashId: string }): void => {
      if (!live || launch.requestId === seen) {
        return;
      }

      seen = launch.requestId;
      const category = categoryOf(launch.category);
      setForm((before) => ({ ...before, category, plugin: launch.plugin }));
      setOutcome(undefined);
      void ask(async () => client.begin({ category, plugin: launch.plugin, crashId: launch.crashId }));
    };

    const off = launches.onLaunch(start);
    launches.current().then(start, (cause: unknown) => {
      if (live) {
        setError(messageOf(cause));
        setBuilding(false);
      }
    });
    return () => {
      live = false;
      off();
    };
  }, [ask, client, launches]);

  const rebuild = useCallback(
    async (change: { category?: string; plugin?: string; hideMore?: readonly string[]; crashId?: string }): Promise<void> => {
      const base = current.current;
      if (base === undefined) {
        return;
      }

      await ask(async () =>
        client.rebuild({
          category: change.category ?? form.category,
          plugin: change.plugin ?? form.plugin,
          hideMore: change.hideMore ?? base.hideMore,
          crashId: change.crashId ?? crashId,
        }),
      );
    },
    [ask, client, crashId, form.category, form.plugin],
  );

  const edit = useCallback((change: Partial<Form>): void => {
    setForm((before) => ({ ...before, ...change }));
    setOutcome(undefined);
  }, []);

  return {
    draft,
    form,
    crashId,
    building,
    busy,
    error,
    outcome,
    preview,
    problem: missing(form),
    edit,
    setCategory: async (category: string): Promise<void> => {
      edit({ category });
      await rebuild({ category });
    },
    setPlugin: async (plugin: string): Promise<void> => {
      edit({ plugin });
      await rebuild({ plugin });
    },
    setCrash: async (id: string): Promise<void> => {
      setCrashId(id);
      await rebuild({ crashId: id });
    },
    hide: async (text: string): Promise<void> => {
      const base = current.current;
      if (base === undefined) {
        return;
      }

      const next = withLiteral(base.hideMore, text);
      if (next !== base.hideMore) {
        await rebuild({ hideMore: next });
      }
    },
    unhide: async (text: string): Promise<void> => {
      const base = current.current;
      if (base !== undefined) {
        await rebuild({ hideMore: base.hideMore.filter((known) => known !== text) });
      }
    },
    toggle: async (id: string, on: boolean): Promise<void> => {
      try {
        settle(await client.setItem(id, on));
      } catch (cause: unknown) {
        setError(messageOf(cause));
      }
    },
    openPreview: async (id: string, title: string): Promise<void> => {
      setPreview({ id, title, preview: undefined, error: undefined });
      try {
        const loaded = await client.preview(id);
        setPreview((now) => (now?.id === id ? { id, title, preview: loaded, error: undefined } : now));
      } catch (cause: unknown) {
        setPreview((now) => (now?.id === id ? { id, title, preview: undefined, error: messageOf(cause) } : now));
      }
    },
    closePreview: (): void => {
      setPreview(undefined);
    },
    openIssue: async (): Promise<void> => {
      setBusy('issue');
      try {
        setOutcome({ kind: 'issue', link: await client.openIssue(form) });
        setError(undefined);
      } catch (cause: unknown) {
        setError(messageOf(cause));
      } finally {
        setBusy(undefined);
      }
    },
    save: async (): Promise<void> => {
      setBusy('save');
      try {
        const result = await client.saveBundle(form);
        setOutcome(result.saved ? { kind: 'saved', result } : undefined);
        setError(undefined);
      } catch (cause: unknown) {
        setError(messageOf(cause));
      } finally {
        setBusy(undefined);
      }
    },
  };
}
