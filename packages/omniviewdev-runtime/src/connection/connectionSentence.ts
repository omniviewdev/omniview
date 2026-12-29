/**
 * The host's sentence for each class of a failure (`apperror.classifyResource`) is of any operation: read about a connection it says nothing, or something else. What every window says of a connection instead, a plugin's pages and the window's own. A
 * test holds the left side to the host's.
 */
const OF_A_CONNECTION: ReadonlyMap<string, string> = new Map([
  ['The operation conflicts with current state.', 'The login has not finished.'],
  ['The operation exceeded its deadline.', 'The server took too long to answer.'],
  ['The source is unavailable.', 'The server did not answer.'],
  ['The operation is not permitted.', 'You do not have access to this connection.'],
  ['The requested resource was not found.', 'The connection was not found.'],
  ['The operation was cancelled.', 'Connecting was cancelled.'],
  ...[
    'The provider could not complete the operation.',
    'The operation could not be completed.',
    'The request is invalid.',
    'This operation is not supported.',
    'The operation exceeds a host resource limit.',
    'Restart the traversal.',
    'Restart the result.',
    'The operation could not establish complete coverage.',
  ].map((detail) => [detail, 'No reason was given.'] as const),
]);

/** What a window says of a connection for what a failure of it said: the connection's own words for a sentence that the host has for any operation, else the text as it is. */
export function connectionSentence<Text extends string | undefined>(text: Text): Text | string {
  return OF_A_CONNECTION.get(text?.trim() ?? '') ?? text;
}
