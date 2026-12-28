/** What a failure says to a person, and the text it came in when that is not the same. */
export type FailureText = { readonly text: string; readonly raw?: string | undefined };

/** What a call to a process answers when it carries no words of its own. */
const CODES: Readonly<Record<string, string>> = {
  Unavailable: 'Connection lost',
  DeadlineExceeded: 'No answer in time',
  PermissionDenied: 'Not allowed',
  Unauthenticated: 'Sign-in needed',
  NotFound: 'Not found',
  AlreadyExists: 'Already exists',
  ResourceExhausted: 'Limit reached',
  Canceled: 'Canceled',
  Unimplemented: 'Not supported',
};
const CALL = /^rpc error: code = (\w+) desc =\s*(.*)$/su;
const REQUEST = /^(?:Get|Head|Post|Put|Patch|Delete) "https?:\/\/[^"]*": (.*)$/su;

/**
 * The network's own text, told by its whole form: a sentence that only mentions one of these is somebody's words. The one table of these forms: whoever words the fault of a connection adds here.
 */
const RAW: ReadonlyArray<readonly [form: RegExp, words: string]> = [
  [/^context deadline exceeded$/u, 'No answer in time'],
  [/^context canceled$/u, 'Canceled'],
  [/^dial (?:tcp|udp|unix)\b.*: i\/o timeout$/u, 'No answer in time'],
  [/^dial (?:tcp|udp)\b.*: no such host$/u, 'Address not found'],
  [/^dial (?:tcp|udp|unix)\b.*: connection refused$/u, 'Connection refused'],
  [/^dial (?:tcp|udp|unix)\b/u, 'No connection'],
  [/^[\w.[\]:-]+:\d+: (?:connect: )?connection refused$/u, 'Connection refused'],
  [/^connection refused: [\w.[\]:-]+:\d+$/u, 'Connection refused'],
  [/^(?:tls: failed to verify certificate: )?x509: /u, 'Certificate not accepted'],
  [/^(?:net\/http: )?TLS handshake timeout$/u, 'No answer in time'],
  [/^(?:unexpected )?EOF$/u, 'Connection lost'],
  [
    /^(?:(?:read|write) (?:tcp|udp|unix)\b.*: )?(?:connection reset by peer|broken pipe)$/u,
    'Connection lost',
  ],
  [/^http2: client connection lost$/u, 'Connection lost'],
  // What a call to a process says of its own way there.
  [/^(?:connection error|transport): .*: connection refused"?$/u, 'Connection refused'],
  [/^(?:connection error|transport): .*\bError while dialing\b/u, 'No connection'],
];

const wordsOf = (text: string): string | undefined => RAW.find(([form]) => form.test(text))?.[1];

/** A call that never got through is described by the transport and by nobody else. */
const TRANSPORT =
  /^(?:connection error: |transport: |error reading from server: |(?:unexpected )?EOF$|$)/u;

/** The one place that turns the raw text of a connection into our words. Whatever a plugin or the host wrote is shown as it is. */
export function failureText(said: string): FailureText {
  const text = said.trim();
  const call = CALL.exec(text);
  if (call === null) {
    const words = wordsOf(REQUEST.exec(text)?.[1] ?? text);
    return words === undefined ? { text: said } : { text: words, raw: said };
  }

  const [, code = '', inner = ''] = call;
  const carried = wordsOf(inner) ?? (TRANSPORT.test(inner) ? CODES[code] : inner);
  return carried === undefined ? { text: said } : { text: carried, raw: said };
}
