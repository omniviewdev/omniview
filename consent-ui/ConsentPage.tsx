import { useEffect, useRef, useState, type ComponentType } from 'react';
import { createRoot } from 'react-dom/client';
import { readNativeDetails, type NativeDetails, type NativeStage } from './NativeArguments';

const REQUEST_PATH = '/__omniview_consent/request';
const ANSWER_PATH = '/__omniview_consent/answer';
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

  const data = value.request as Partial<BaseConfirmation> & { readonly stage?: unknown; readonly pluginID?: unknown; readonly label?: unknown };
  const { stage } = data;
  if ((data.origin !== 'trusted-ui' && data.origin !== 'external-agent')
    || typeof data.providerDeclared !== 'boolean'
    || !requestFields.every(field => typeof data[field] === 'string')
    || !data.id || !data.sessionID || !data.effect
    || !isTarget(data.target) || (stage !== 'group' && data.target.Action === '')) {
    return undefined;
  }

  const request = data as BaseConfirmation & { readonly label?: unknown };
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

  if (state.phase !== 'confirm') {
    const hasError = state.phase === 'unavailable' || state.phase === 'unacknowledged';
    return <p role={hasError ? 'alert' : 'status'}>{statusText[state.phase]}</p>;
  }

  return <Confirm request={state.prompt.request} onDecision={isApproved => {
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
