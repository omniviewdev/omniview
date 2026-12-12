import type { ActionConfirmProps } from './ConsentPage';

export const CONSENT_TITLE = 'Allow action request?';
export const CONSENT_MESSAGE = 'Approval applies only to this request. Canceling or closing the window denies it.';
export const CONSENT_ALLOW = 'Allow';

const stageCopy = {
  group: {
    label: 'Connection and resolution',
    description: 'Allows the agent to start the connection and resolve the request. It does not approve an exact action.',
  },
  exact: {
    label: 'Exact action',
    description: 'Allows the requested action on the target shown below.',
  },
  settings: {
    label: 'Host settings change',
    description: 'Allows the specified change to host settings.',
  },
  credential: {
    label: 'Copy bearer credential to clipboard',
    description: 'Anyone with the copied credential can use the relay as allowed by its policy.',
  },
} as const;
const REQUEST_DETAILS = 'Request details (may include provider text)';
const HIDDEN_OR_MARKER = /[⟦\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}]/gu;

function visibleText(value: string, preserveLineFeeds = false): string {
  // Escape the marker itself, so literal text cannot look like an escaped
  // character. Line feeds in a JSON block already have a visible line break.
  return value.replace(HIDDEN_OR_MARKER, character => {
    if (preserveLineFeeds && character === '\n') {
      return character;
    }

    const hex = character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0');
    return `⟦U+${hex}⟧`;
  });
}

function Prose({ title, message }: { readonly title: string; readonly message: string }) {
  return (
    <>
      {title && <p><bdi>{visibleText(title)}</bdi></p>}
      {message && <p><bdi>{visibleText(message)}</bdi></p>}
    </>
  );
}

export function ConsentDetails({ request }: Pick<ActionConfirmProps, 'request'>) {
  const isAgent = request.origin === 'external-agent';
  const stage = stageCopy[request.stage];
  // Effect classification does not attest who authored the display text.
  const hasHostProse = request.stage === 'settings' || request.stage === 'credential';
  const hasProse = request.title !== '' || request.message !== '';
  const hasDisplayNames = request.pluginName !== '' || request.connectionName !== '';
  return (
    <>
      <dl>
        <dt>Approval stage</dt>
        <dd><strong>{stage.label}</strong><br />{stage.description}</dd>
        <dt>Action ID</dt>
        <dd><bdi>{visibleText(request.target.Action) || 'Not resolved'}</bdi></dd>
        <dt>Request ID</dt>
        <dd><bdi>{visibleText(request.id)}</bdi></dd>
        <dt>Actor</dt>
        <dd>{isAgent ? 'External agent' : 'You (IDE window, including its plugins)'}</dd>
        <dt>Session</dt>
        <dd><bdi>{visibleText(request.sessionID)}</bdi></dd>
        <dt>Effect</dt>
        <dd>
          {request.providerDeclared ? 'Provider-declared hint (unverified): ' : 'Host classification: '}
          <bdi>{visibleText(request.effect)}</bdi>
        </dd>
        {isAgent && <>
          <dt>Credential</dt>
          <dd><bdi>{visibleText(request.credentialID)}</bdi> (authenticates access, not a person or client name)</dd>
        </>}
        {request.mcpName && request.mcpName !== request.target.Action && <>
          <dt>Tool ID</dt>
          <dd><bdi>{visibleText(request.mcpName)}</bdi></dd>
        </>}
        {(request.incarnation || (request.stage === 'exact' && request.target.Object)) && <>
          <dt>Incarnation</dt>
          <dd><bdi>{visibleText(request.incarnation) || 'Not pinned'}</bdi></dd>
        </>}
      </dl>
      <h2>Target</h2>
      <pre dir="ltr" data-ov-selectable="" aria-label="Target">{visibleText(JSON.stringify(request.target, null, 2), true)}</pre>
      <h2>Parameters</h2>
      <pre dir="ltr" data-ov-selectable="" aria-label="Parameters">{visibleText(request.argumentsJSON, true)}</pre>
      <p>⟦U+…⟧ shows a character by its code point.</p>
      {hasHostProse && hasProse && (
        <section aria-label="Host details">
          <h2>Host details</h2>
          <Prose title={request.title} message={request.message} />
        </section>
      )}
      {((!hasHostProse && hasProse) || hasDisplayNames) && (
        <section aria-label={REQUEST_DETAILS}>
          <h2>{REQUEST_DETAILS}</h2>
          {!hasHostProse && <Prose title={request.title} message={request.message} />}
          {hasDisplayNames && <dl>
            {request.pluginName && <>
              <dt>Provider name</dt>
              <dd><bdi>{visibleText(request.pluginName)}</bdi></dd>
            </>}
            {request.connectionName && <>
              <dt>Connection name</dt>
              <dd><bdi>{visibleText(request.connectionName)}</bdi></dd>
            </>}
          </dl>}
        </section>
      )}
    </>
  );
}
