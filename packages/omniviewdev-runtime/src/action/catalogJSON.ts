import type { ActionDescriptor } from './types';

const number = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE]([+-]?\d+))?$/;
const schemaScalarMember =
  /("(?:[^"\\]|\\[\s\S])*")([\t\n\r ]*:[\t\n\r ]*(-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?|"(?:[^"\\]|\\[\s\S])*"|true|false)(?=[\t\n\r ,}]))?/g;
// The admitted array holds at most 32 MiB, and the native pin adds at most 91 bytes per descriptor to it.
// Even the SDK's 262,144 node budget allows at most 52,428 descriptors.
const pinnedCatalogLimit = 37 << 20;

export function actionNumberToken(value: unknown, count: boolean): string {
  if (typeof value === 'string' && value.length <= 4096) {
    const match = number.exec(value);
    if (
      match?.[0] === value &&
      Math.abs(Number(match[1] ?? 0)) <= 4096 &&
      (!count || /^\d+$/.test(value))
    ) {
      return value;
    }
  }
  throw new TypeError('Invalid action schema number');
}

// The host returns admitted descriptors as text, before Wails can round their schema bounds.
function decodeActionJSON<T>(encoded: string): T {
  if (encoded.length > pinnedCatalogLimit) throw new RangeError('Action catalog JSON byte limit');
  // In the descriptor vocabulary, only schema assertions use these keys with a scalar number.
  // Match whole JSON strings so escaped quotes in names and descriptions cannot hide a member.
  const projected = encoded.replace(
    schemaScalarMember,
    (member: string, key: string, _: string, token?: string) => {
      // A default is kept as the JSON text the host sent: it is pinned by those bytes.
      if (token !== undefined && key === '"default"') {
        return `${key}:${JSON.stringify(token)}`;
      }
      if (
        token !== undefined &&
        !token.startsWith('"') &&
        (key === '"minimum"' || key === '"maximum"' || key === '"minLength"')
      ) {
        return `${key}:"${actionNumberToken(token, key === '"minLength"')}"`;
      }
      return member;
    },
  );
  return JSON.parse(projected) as T;
}

export function decodePinnedActionCatalog(
  encoded: string,
): { descriptor: ActionDescriptor; digest: string }[] {
  return decodeActionJSON(encoded);
}

/** What `Service.ListHost` answers: the host's entries and the revision of the list they were read at. */
export function decodeHostActionCatalog(encoded: string): {
  revision: number;
  entries: { descriptor: ActionDescriptor; digest: string }[];
} {
  return decodeActionJSON(encoded);
}
