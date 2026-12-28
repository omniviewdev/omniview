import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { ImageCodec } from './images/codec';
import { SOFT_OUTPUT_BYTES } from './images/inspect';
import { categoryOf, missing, withLiteral } from './model';
import type {
  CaptureClient,
  CaptureStatus,
  Draft,
  Form,
  LaunchClient,
  Prepared,
  Preview,
  Receipt,
  ReportClient,
  SaveResult,
  Support,
} from './types';
import { useAttachments } from './useAttachments';
import { useHeldDraft } from '../useHeldDraft';

export type Outcome = { readonly kind: 'saved'; readonly result: SaveResult };

/** Where a send is. `failed` says whether the person can know the data did not arrive: a failure after the upload began is `uncertain`. */
export type Send =
  | { readonly phase: 'idle' }
  | { readonly phase: 'preparing' }
  | { readonly phase: 'review'; readonly prepared: Prepared }
  | { readonly phase: 'uploading'; readonly bytes: number; readonly prepared: Prepared }
  | { readonly phase: 'sent'; readonly receipt: Receipt; readonly bytes: number }
  | {
      readonly phase: 'failed';
      readonly message: string;
      readonly uncertain: boolean;
      readonly prepared: Prepared | undefined;
    }
  | { readonly phase: 'cancelled'; readonly prepared: Prepared | undefined };

/** The details beyond the form, as the person typed them. */
export type Details = Omit<Support, 'images'> & { readonly contact: boolean };

const NO_DETAILS: Details = {
  expected: '',
  frequency: '',
  impact: '',
  email: '',
  priorReport: '',
  allowAI: false,
  contact: false,
};

export type PreviewState = {
  readonly id: string;
  readonly title: string;
  readonly preview: Preview | undefined;
  readonly error: string | undefined;
};

function messageOf(error: unknown): string {
  return error instanceof Error && error.message !== ''
    ? error.message
    : 'The host could not do that.';
}

/** Where the slowness capture is, as the Slow category shows it: the retro capture of "it was slow just now", a recording in progress, a recording done. */
export type Slowness = {
  readonly phase: 'none' | 'retro' | 'recording' | 'done';
  readonly windowSeconds: number;
  readonly notes: readonly string[];
  readonly error: string | undefined;
};

const NO_SLOWNESS: Slowness = { phase: 'none', windowSeconds: 0, notes: [], error: undefined };
/** How often a recording is asked whether it ended. */
const POLL_MS = 500;

const EMPTY: Form = { category: 'bug', title: '', description: '', steps: '', plugin: '' };

/**
 * The window's state: the host's draft and the form the person fills in. The host holds the draft (the collected, redacted items); the form is held here and goes with each action, so
 * typing asks the host nothing. A change that needs the items collected again (the category, the plugin, a text to hide) asks for a rebuild, and only the answer to the newest ask is kept.
 */
export function useReport(
  client: ReportClient,
  launches: LaunchClient,
  capture: CaptureClient,
  codec: ImageCodec,
) {
  const [draft, setDraft] = useState<Draft>();
  const [form, setForm] = useState<Form>(EMPTY);
  const [crashId, setCrashId] = useState('');
  const [building, setBuilding] = useState(true);
  const [busy, setBusy] = useState<'save' | undefined>();
  const [details, setDetails] = useState<Details>(NO_DETAILS);
  const [send, setSend] = useState<Send>({ phase: 'idle' });
  const attachments = useAttachments(codec);
  const [error, setError] = useState<string>();
  const [outcome, setOutcome] = useState<Outcome>();
  const [preview, setPreview] = useState<PreviewState>();
  const [slowness, setSlowness] = useState<Slowness>(NO_SLOWNESS);
  const newest = useRef(0);
  const current = useRef(draft);
  const attempt = useRef(0);
  const frozen = useRef<
    | {
        readonly form: Form;
        readonly extra: Support;
        readonly draft: Draft | undefined;
        readonly content: readonly unknown[];
        readonly prepared: Prepared;
      }
    | undefined
  >(undefined);
  const extra = useMemo<Support>(
    () => ({
      expected: details.expected.trim(),
      frequency: details.frequency,
      impact: details.impact,
      email: details.contact ? details.email.trim() : '',
      priorReport: details.priorReport.trim(),
      allowAI: details.allowAI,
      images: attachments.pictures.map((picture) => picture.dataUrl),
    }),
    [details, attachments.pictures],
  );
  // What a person typed or added that is in no bundle and was not sent: it is asked about before the window goes. A launch of the window starts the draft over and keeps the text, so what left
  // is remembered by its words and pictures, not by the state of the send.
  const texts = [
    form.title,
    form.description,
    form.steps,
    extra.expected,
    extra.email,
    extra.priorReport,
  ];
  const content: readonly unknown[] = [...texts, attachments.pictures];
  const [left, setLeft] = useState<readonly unknown[]>();
  const written = texts.some((text) => text.trim() !== '') || attachments.pictures.length > 0;
  useHeldDraft(
    written && !(left !== undefined && content.every((part, index) => part === left[index]))
      ? 'Report a problem'
      : undefined,
  );
  const latest = useRef({ form, extra, draft, content });
  useLayoutEffect(() => {
    current.current = draft;
    latest.current = { form, extra, draft, content };
  });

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

  /** "It was slow just now": the capture takes the flight snapshot and a goroutine profile now, before the draft is collected so that the draft holds them. A refusal is shown, and the draft is still collected. */
  const takeRetro = useCallback(async (): Promise<void> => {
    try {
      const status = await capture.retro();
      setSlowness({ phase: 'retro', windowSeconds: 0, notes: status.notes, error: undefined });
    } catch (cause: unknown) {
      setSlowness((now) => ({ ...now, error: messageOf(cause) }));
    }
  }, [capture]);

  // A launch starts a draft. A launch that arrives while the window is open (the menu used again) keeps what was typed and starts the draft over for the new category and plugin.
  useEffect(() => {
    let live = true;
    let seen = -1;
    const start = (launch: {
      readonly requestId: number;
      readonly category: string;
      readonly plugin: string;
      readonly crashId: string;
    }): void => {
      if (!live || launch.requestId === seen) {
        return;
      }

      seen = launch.requestId;
      const category = categoryOf(launch.category);
      setForm((before) => ({ ...before, category, plugin: launch.plugin }));
      setOutcome(undefined);
      setSend({ phase: 'idle' });
      void ask(async () => {
        if (category === 'slow') {
          await takeRetro();
        }

        return client.begin({ category, plugin: launch.plugin, crashId: launch.crashId });
      });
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
  }, [ask, client, launches, takeRetro]);

  const rebuild = useCallback(
    async (change: {
      category?: string;
      plugin?: string;
      hideMore?: readonly string[];
      crashId?: string;
    }): Promise<void> => {
      const base = current.current;
      if (base === undefined) {
        return;
      }

      await ask(async () => {
        if (change.category === 'slow' && base.category !== 'slow') {
          await takeRetro();
        }

        return client.rebuild({
          category: change.category ?? form.category,
          plugin: change.plugin ?? form.plugin,
          hideMore: change.hideMore ?? base.hideMore,
          crashId: change.crashId ?? crashId,
        });
      });
    },
    [ask, client, crashId, form.category, form.plugin, takeRetro],
  );
  const again = useRef(rebuild);
  useLayoutEffect(() => {
    again.current = rebuild;
  }, [rebuild]);

  // A recording ends by itself after its window: ask now and then, and collect the draft again when it has, so that it holds the profiles.
  const recording = slowness.phase === 'recording';
  useEffect(() => {
    if (!recording) {
      return undefined;
    }

    let live = true;
    const endRecording = (status: CaptureStatus): void => {
      setSlowness({
        phase: 'done',
        windowSeconds: status.windowSeconds,
        notes: status.notes,
        error: undefined,
      });
      void again.current({});
    };

    const timer = setInterval(() => {
      capture.status().then(
        (status) => {
          if (live && status.state !== 'recording') {
            live = false;
            clearInterval(timer);
            endRecording(status);
          }
        },
        (cause: unknown) => {
          if (live) {
            live = false;
            clearInterval(timer);
            setSlowness((now) => ({ ...now, phase: 'done', error: messageOf(cause) }));
          }
        },
      );
    }, POLL_MS);

    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [capture, recording]);

  const locked =
    send.phase === 'preparing' ||
    send.phase === 'review' ||
    send.phase === 'uploading' ||
    ((send.phase === 'failed' || send.phase === 'cancelled') && send.prepared !== undefined);

  const edit = useCallback((change: Partial<Form>): void => {
    setForm((before) => ({ ...before, ...change }));
    setOutcome(undefined);
    setSend((now) =>
      now.phase === 'idle' ||
      now.phase === 'sent' ||
      ((now.phase === 'failed' || now.phase === 'cancelled') && now.prepared === undefined)
        ? { phase: 'idle' }
        : now,
    );
  }, []);

  const detail = useCallback((change: Partial<Details>): void => {
    setDetails((before) => ({ ...before, ...change }));
    setOutcome(undefined);
    setSend((now) =>
      now.phase === 'idle' ||
      now.phase === 'sent' ||
      ((now.phase === 'failed' || now.phase === 'cancelled') && now.prepared === undefined)
        ? { phase: 'idle' }
        : now,
    );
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
    slowness,
    /** Starts the window of 10 seconds, on the plugin the report is about when it has one. */
    record: async (): Promise<void> => {
      try {
        const status = await capture.start(form.plugin);
        setSlowness({
          phase: 'recording',
          windowSeconds: status.windowSeconds,
          notes: status.notes,
          error: undefined,
        });
      } catch (cause: unknown) {
        setSlowness((now) => ({ ...now, error: messageOf(cause) }));
      }
    },
    /** Ends the window now, and collects the draft again with what it took. */
    stopRecording: async (): Promise<void> => {
      try {
        const status = await capture.stop();
        setSlowness({
          phase: 'done',
          windowSeconds: status.windowSeconds,
          notes: status.notes,
          error: undefined,
        });
        await rebuild({});
      } catch (cause: unknown) {
        setSlowness((now) => ({ ...now, phase: 'done', error: messageOf(cause) }));
      }
    },
    problem: missing(form, extra),
    details,
    detail,
    extra,
    attachments,
    send,
    locked,
    /** A picture above the size a report should hold: Send waits until it is made smaller or removed. */
    oversize: attachments.pictures.find((picture) => picture.bytes > SOFT_OUTPUT_BYTES),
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
        setPreview((now) =>
          now?.id === id ? { id, title, preview: loaded, error: undefined } : now,
        );
      } catch (cause: unknown) {
        setPreview((now) =>
          now?.id === id ? { id, title, preview: undefined, error: messageOf(cause) } : now,
        );
      }
    },
    closePreview: (): void => {
      setPreview(undefined);
    },
    /** Freezes the report: the host builds one immutable revision, which the person reviews as it will be sent. Nothing is uploaded. */
    review: async (): Promise<void> => {
      if (locked) {
        return;
      }

      attempt.current += 1;
      const mine = attempt.current;
      const now = latest.current;
      frozen.current = undefined;
      setSend({ phase: 'preparing' });
      try {
        const prepared = await client.prepare(now.form, now.extra);
        if (mine !== attempt.current) {
          return;
        }

        const after = latest.current;
        if (after.form !== now.form || after.extra !== now.extra || after.draft !== now.draft) {
          setSend({ phase: 'idle' });
          return;
        }

        frozen.current = { ...now, prepared };
        setSend({ phase: 'review', prepared });
      } catch (cause: unknown) {
        if (mine === attempt.current) {
          setSend({
            phase: 'failed',
            message: messageOf(cause),
            uncertain: false,
            prepared: undefined,
          });
        }
      }
    },
    /** Uploads exactly the revision that was reviewed; a retry sends the same bytes. */
    sendNow: async (): Promise<void> => {
      const held = frozen.current;
      if (held === undefined || send.phase === 'preparing' || send.phase === 'uploading') {
        return;
      }

      attempt.current += 1;
      const mine = attempt.current;
      setSend({ phase: 'uploading', bytes: held.prepared.bytes, prepared: held.prepared });
      try {
        const receipt = await client.submit(held.prepared.revision);
        if (mine === attempt.current) {
          frozen.current = undefined;
          setSend({ phase: 'sent', receipt, bytes: held.prepared.bytes });
          setLeft(held.content);
          setError(undefined);
        }
      } catch (cause: unknown) {
        if (mine === attempt.current) {
          setSend({
            phase: 'failed',
            message: messageOf(cause),
            uncertain: true,
            prepared: held.prepared,
          });
        }
      }
    },
    /** Back to the form: the frozen revision is dropped. */
    editAgain: (): void => {
      attempt.current += 1;
      frozen.current = undefined;
      setSend({ phase: 'idle' });
    },
    /** Stops what is in flight. Data the service already accepted stays accepted. */
    cancelSend: async (): Promise<void> => {
      attempt.current += 1;
      const prepared = frozen.current?.prepared;
      setSend({ phase: 'cancelled', prepared });
      try {
        await client.cancel();
      } catch (cause: unknown) {
        setError(messageOf(cause));
      }
    },
    save: async (): Promise<void> => {
      setBusy('save');
      try {
        const { content: bundled } = latest.current;
        const result = await client.saveBundle(form, extra);
        if (result.saved) {
          setLeft(bundled);
        }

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
