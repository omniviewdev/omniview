import { useEffect, useRef, useState, type ComponentType } from 'react';
import { createRoot } from 'react-dom/client';
import { readNativeDetails, type NativeDetails, type NativeStage } from './NativeArguments';

const REQUEST_PATH = '/__omniview_consent/request';
const ANSWER_PATH = '/__omniview_consent/answer';
const RENDERED_PATH = '/__omniview_consent/rendered';
const RESIZE_PATH = '/__omniview_consent/resize';
const privateFetch = { cache: 'no-store', credentials: 'omit', redirect: 'error' } as const;

const requestFields = [
  'id', 'title', 'message', 'effect', 'sessionID', 'credentialID', 'mcpName',
  'pluginName', 'connectionName', 'argumentsJSON', 'incarnation',
] as const;
// invocation.Target is encoded with these Go field names. The values are strings, not JS numbers.
const targetFields = ['Provider', 'Connection', 'ResourceType', 'Object', 'Action'] as const;
type Target = Readonly<Record<typeof targetFields[number], string>> & {
  readonly Scope: Readonly<Record<string, string>> | null;
};
type BaseConfirmation = Readonly<Record<typeof requestFields[number], string>> & {
  readonly origin: 'trusted-ui' | 'external-agent';
  readonly providerDeclared: boolean;
  /** The confirm command's own wording, from the action's declared confirmation. Absent from older hosts. */
  readonly label?: string;
  readonly target: Target;
};

type Confirmation = BaseConfirmation & (
  | { readonly stage: 'group' | 'exact' | 'settings' | 'credential' }
  | { readonly stage: NativeStage; readonly details: NativeDetails }
);

type Prompt = { readonly request: Confirmation; readonly challenge: string };

export type ActionConfirmProps = {
  readonly request: Confirmation;
  readonly onDecision: (isApproved: boolean) => void;
  /**
   * Say, in CSS pixels, the height at which the page shows all of its content, whatever height the window has now.
   * Say it after each commit that can change it. The host sizes the window to it. A page that never says it keeps
   * the window's default height.
   */
  readonly onContentHeight?: (height: number) => void;
};

function isTarget(target: unknown): target is Target {
  if (typeof target !== 'object' || target === null || !('Scope' in target)) {
    return false;
  }

  const { Scope: scope } = target;
  return targetFields.every(field => typeof (target as Partial<Target>)[field] === 'string')
    && (scope === null || (typeof scope === 'object' && !Array.isArray(scope) && Object.values(scope).every(item => typeof item === 'string')));
}

function decodePrompt(value: unknown): Prompt | undefined {
  if (typeof value !== 'object' || value === null || !('challenge' in value)
    || typeof value.challenge !== 'string' || !value.challenge || !('request' in value)
    || typeof value.request !== 'object' || value.request === null) {
    return undefined;
  }

  const data = value.request as Partial<BaseConfirmation> & { readonly stage?: unknown; readonly pluginID?: unknown };
  const { stage } = data;
  if ((data.origin !== 'trusted-ui' && data.origin !== 'external-agent')
    || typeof data.providerDeclared !== 'boolean'
    || (data.label !== undefined && typeof data.label !== 'string')
    || !requestFields.every(field => typeof data[field] === 'string')
    || !data.id || !data.sessionID || !data.effect
    || !isTarget(data.target) || (stage !== 'group' && data.target.Action === '')) {
    return undefined;
  }

  const request = data as BaseConfirmation;
  const { challenge } = value;
  if (stage === 'group' || stage === 'exact' || stage === 'settings' || stage === 'credential') {
    return { challenge, request: { ...request, stage } };
  }

  if ((stage !== 'action-batch' && stage !== 'resource-delete' && stage !== 'command')
    || request.origin !== 'trusted-ui' || !request.target.Provider || data.pluginID !== request.target.Provider
    || (request.effect !== 'write' && request.effect !== 'destructive')
    || request.providerDeclared !== (stage !== 'resource-delete')
    || (stage === 'resource-delete' && request.effect !== 'destructive')) {
    return undefined;
  }

  const details = readNativeDetails(stage, request);
  return details === undefined ? undefined : { challenge, request: { ...request, stage, details } };
}

async function getPrompt(signal: AbortSignal): Promise<Prompt> {
  const response = await fetch(REQUEST_PATH, { ...privateFetch, signal });
  if (response.status !== 200) {
    throw new Error('Consent request unavailable');
  }

  const prompt = decodePrompt(await response.json());
  if (!prompt) {
    throw new Error('Invalid consent request');
  }

  return prompt;
}

async function sendDecision(challenge: string, approved: boolean): Promise<void> {
  const response = await fetch(ANSWER_PATH, {
    ...privateFetch,
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ challenge, approved }),
  });
  if (response.status !== 204) {
    throw new Error('Consent decision not acknowledged');
  }
}

// What the page tells the host about its window. The window is hidden until the page says the prompt is drawn, and
// the height it reports then is the window's first. After that each new height resizes it. The window is hidden, so
// animation frames do not fire: force layout and wait for fonts, never for a frame. One request at a time and in order,
// so the last height the host hears is the page's latest. A failure only costs the host's own fallbacks (its timer, its
// default height), so results are ignored.
function windowSignals() {
  let height: number | undefined;
  let drawn = false;
  let sent: Promise<void> = Promise.resolve();
  const send = (path: string, value: number | undefined) => {
    sent = sent.then(async () => {
      try {
        await fetch(path, {
          ...privateFetch, method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ height: value }),
        });
      } catch {
        // Ignored: the host sizes and shows the window without it.
      }
    });
  };

  return {
    height(next: number) {
      if (next === height) {
        return;
      }

      height = next;
      if (drawn) {
        send(RESIZE_PATH, next);
      }
    },
    async rendered() {
      document.documentElement.getBoundingClientRect();
      await document.fonts?.ready;
      drawn = true;
      send(RENDERED_PATH, height);
    },
  };
}

type PageState =
  | { readonly phase: 'confirm'; readonly prompt: Prompt }
  | { readonly phase: 'loading' | 'unavailable' | 'sending' | 'sent' | 'unacknowledged' };

const statusText = {
  loading: 'Loading action request…',
  unavailable: 'No action request is available. Close this window.',
  sending: 'Sending decision…',
  sent: 'Decision sent.',
  unacknowledged: 'Could not verify delivery of the decision. Close this window.',
} as const;

export function ConsentPage({ Confirm }: { readonly Confirm: ComponentType<ActionConfirmProps> }) {
  const [state, setState] = useState<PageState>({ phase: 'loading' });
  const [signals] = useState(windowSignals);
  const answered = useRef(false);

  useEffect(() => {
    const lifetime = new AbortController();
    void getPrompt(lifetime.signal).then(
      prompt => {
        if (!lifetime.signal.aborted) {
          setState({ phase: 'confirm', prompt });
        }
      },
      () => {
        if (!lifetime.signal.aborted) {
          setState({ phase: 'unavailable' });
        }
      },
    );
    return () => {
      lifetime.abort();
    };
  }, []);

  const isConfirming = state.phase === 'confirm';
  useEffect(() => {
    // Once per prompt, after its first commit: styles are final and the question is in the document.
    if (isConfirming) {
      void signals.rendered();
    }
  }, [isConfirming, signals]);

  if (state.phase !== 'confirm') {
    const hasError = state.phase === 'unavailable' || state.phase === 'unacknowledged';
    return <p role={hasError ? 'alert' : 'status'}>{statusText[state.phase]}</p>;
  }

  return <Confirm request={state.prompt.request} onContentHeight={signals.height} onDecision={isApproved => {
    // Unmount the question immediately, and never retry a decision the host may have received.
    if (answered.current) {
      return;
    }

    answered.current = true;
    setState({ phase: 'sending' });
    void sendDecision(state.prompt.challenge, isApproved).then(
      () => {
        setState({ phase: 'sent' }); 
      },
      () => {
        setState({ phase: 'unacknowledged' }); 
      },
    );
  }} />;
}

export function mountConsent(Confirm: ComponentType<ActionConfirmProps>) {
  const root = document.getElementById('root');
  if (root === null) {
    throw new Error('Missing consent page root');
  }

  // The native window may be shown as soon as the GET arrives. Block
  // navigation via file drop and the browser context menu before requesting it.
  for (const event of ['dragenter', 'dragover', 'drop', 'contextmenu']) {
    window.addEventListener(event, interaction => {
      interaction.preventDefault(); 
    }, true);
  }

  createRoot(root).render(<ConsentPage Confirm={Confirm} />);
}
