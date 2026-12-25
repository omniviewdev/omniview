/** What a failure says to a person, and the text it came in when that is not the same. */
export type FailureText = { readonly text: string; readonly raw?: string | undefined };

/** A call to a process ends in `rpc error: code = <Code> desc = <text>`: the codes that say what happened by themselves. */
const CODES: Readonly<Record<string, string>> = {
  Unavailable: 'Connection lost', DeadlineExceeded: 'No answer in time', PermissionDenied: 'Not allowed', Unauthenticated: 'Sign-in needed', NotFound: 'Not found', AlreadyExists: 'Already exists',
  ResourceExhausted: 'Limit reached', Canceled: 'Canceled', Unimplemented: 'Not supported', Aborted: 'Interrupted', DataLoss: 'Data lost',
};
const CALL = /\brpc error: code = (\w+) desc = /u;

/** What the network says in the words of a program. */
const NETWORK: ReadonlyArray<readonly [said: RegExp, words: string]> = [
  [/context deadline exceeded|i\/o timeout|TLS handshake timeout|Client\.Timeout exceeded/u, 'No answer in time'],
  [/connect: connection refused|connection reset by peer|broken pipe|no route to host|network is unreachable|unexpected EOF|transport is closing/u, 'Connection lost'],
  [/no such host/u, 'Address not found'],
  [/x509: |tls: /u, 'Certificate not accepted'],
];

/** The one place that turns the text of a failure into our words. A sentence made for a person stays as it is. */
export function failureText(said: string): FailureText {
  const call = CALL.exec(said);
  const words = call === null ? undefined : CODES[call[1] ?? ''];
  if (words !== undefined) {
    return { text: words, raw: said };
  }

  const inner = call === null ? said : said.slice(call.index + call[0].length);
  const network = NETWORK.find(([pattern]) => pattern.test(inner));
  if (network !== undefined) {
    return { text: network[1], raw: said };
  }

  return call === null ? { text: said } : { text: inner.trim() === '' ? 'Failed' : inner, raw: said };
}
