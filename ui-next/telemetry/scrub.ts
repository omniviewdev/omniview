// Minimal message scrubber and stack fingerprint (port of the shape the host's privacy package applies; the hub and the
// relay scrub again — this is the first of three layers, not the only one).

const MAX_MESSAGE = 200;

type Rule = readonly [RegExp, string];

// Order matters: the most specific shapes first, so a URL's path is not later mistaken for a file path, etc.
const RULES: readonly Rule[] = [
  // Credentials in key=value / key: value form.
  [/\bBearer\s+[A-Za-z0-9._~+/=-]+/g, 'Bearer <token>'],
  [
    /\b(password|passwd|pwd|token|secret|api[_-]?key|access[_-]?key|client[_-]?secret|authorization)\b(\s*[:=]\s*)("[^"]*"|'[^']*'|\S+)/gi,
    '$1$2<redacted>',
  ],
  [/\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\b/g, '<jwt>'],
  [/\b(?:AKIA|ASIA)[A-Z0-9]{16}\b/g, '<token>'],
  [/\b(?:ghp|gho|ghu|ghs|github_pat|glpat|xox[abpr])[-_][A-Za-z0-9_-]{10,}\b/g, '<token>'],
  // URLs (any scheme), before paths and hosts.
  [/\b[a-z][a-z0-9+.-]{1,20}:\/\/[^\s'"<>)\]]+/gi, '<url>'],
  [/\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b/g, '<email>'],
  // Home directories and other absolute paths.
  [/(?:[A-Za-z]:)?[\\/](?:Users|home)[\\/][^\s'"<>:]+/g, '<path>'],
  [/\b[A-Za-z]:\\[^\s'"<>]+/g, '<path>'],
  [/(?:^|(?<=[\s('"=]))\/(?:[\w.@-]+\/)+[\w.@-]*/g, '<path>'],
  [/\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/gi, '<uuid>'],
  [/\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b/g, '<ip>'],
  [
    /\b(?:[a-z0-9-]+\.)+(?:com|net|org|io|dev|cloud|internal|local|lan|corp|svc|cluster|amazonaws|azure|gcp)\b(?::\d+)?/gi,
    '<host>',
  ],
  // Long opaque strings: keys, hashes, base64 blobs.
  [/\b[A-Za-z0-9+/_-]{32,}={0,2}/g, '<token>'],
  // Quoted strings, of any length within the bounded input: a backend's errors quote resource names (`widgets "web-7d9" not
  // found`); contract principle 4. A value that opens on an unescaped quote runs to its closing unescaped quote, so one
  // that holds escaped quotes (`"a \"b\" c"`, a JSON-encoded message) goes whole; then any quote pair left, as before.
  [/(?<!\\)"(?:\\.|[^"\\\n])+"/g, '"<str>"'],
  [/"[^"\n]+"/g, '"<str>"'],
  [/(?<!\\)'(?:\\.|[^'\\\n])+'/g, "'<str>'"],
  [/'[^'\n]+'/g, "'<str>'"],
  [/\b\d{6,}\b/g, '<n>'],
];

/** Where `s` ends inside a double-quoted value (backslash escapes honoured), the index of its opening quote; else -1. */
function openDoubleQuote(s: string): number {
  let open = -1;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (open >= 0) {
      if (c === '\\') {
        i++;
      } else if (c === '"') {
        open = -1;
      }
    } else if (c === '"' && s[i - 1] !== '\\') {
      open = i;
    }
  }

  return open;
}

const CONTROL = /[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u202a-\u202e\u2066-\u2069]/g;

export function scrubMessage(text: unknown, max = MAX_MESSAGE): string {
  if (typeof text !== 'string' || text === '') {
    return '';
  }

  const cut = text.length > 4 * max;
  let s = cut ? text.slice(0, 4 * max) : text;
  s = s.replace(CONTROL, ' ');
  // The cut may have removed the closing quote of a value holding escaped quotes, which the rules would then split at an
  // escaped one: redact from its opening quote to the end first.
  const open = cut ? openDoubleQuote(s) : -1;
  if (open >= 0) {
    s = s.slice(0, open);
  }

  for (const [re, to] of RULES) {
    s = s.replace(re, to);
  }

  if (cut) {
    // The cut may have removed a quoted value's closing quote: an unpaired quote left now opens one. Redact it to the end.
    for (const q of ['"', "'"]) {
      if (s.split(q).length % 2 === 0) {
        s = s.slice(0, s.lastIndexOf(q)) + q + '<str>';
      }
    }
  }

  if (open >= 0) {
    s += '"<str>';
  }

  s = s.replace(/\s+/g, ' ').trim();
  return s.length > max ? s.slice(0, max - 1) + '…' : s;
}

// ---------------------------------------------------------------- stack fingerprint

export type Frame = { readonly fn: string };

const V8_FRAME = /^\s*at\s+(?:async\s+)?(.*?)\s+\(/; // "    at fn (url:1:2)"
const V8_BARE = /^\s*at\s+(?:async\s+)?[^\s(]+:\d+:\d+\)?\s*$/; // "    at url:1:2" (anonymous)
const JSC_FRAME = /^\s*([^@\s]*)@/; // "fn@url:1:2" / "@url:1:2"

/** Function names only: no URLs, files, lines or columns ever leave this function. */
export function parseStackFunctions(stack: unknown, maxFrames = 12): string[] {
  if (typeof stack !== 'string') {
    return [];
  }

  const out: string[] = [];
  for (const raw of stack.split('\n')) {
    if (out.length >= maxFrames) {
      break;
    }

    let fn: string | undefined;
    const v8 = V8_FRAME.exec(raw);
    if (v8) {
      fn = v8[1];
    } else if (V8_BARE.test(raw)) {
      fn = '<anonymous>';
    } else {
      const jsc = JSC_FRAME.exec(raw);
      if (jsc) {
        fn = jsc[1] || '<anonymous>';
      }
    }

    if (fn === undefined) {
      continue;
    }

    fn = fn.replace(/^(?:Object\.|Module\.)/, '').replace(/\s*\[as [^\]]+\]$/, '');
    // A "name" that is really a location (some engines) or carries data is not a name.
    if (!/^[\w$.<>\s]{1,80}$/.test(fn) || fn.includes('/')) {
      fn = '<anonymous>';
    }

    out.push(fn.trim() || '<anonymous>');
  }

  return out;
}

/** React's componentStack ("\n    at Foo (url)" or "\n    in Foo"): component names only. */
export function parseComponentNames(componentStack: unknown, max = 8): string[] {
  if (typeof componentStack !== 'string') {
    return [];
  }

  const out: string[] = [];
  for (const raw of componentStack.split('\n')) {
    const m = /^\s*(?:at|in)\s+([\w$.]+)/.exec(raw) ?? /^\s*([\w$.]+)@/.exec(raw);
    if (m) {
      out.push(m[1]);
    }

    if (out.length >= max) {
      break;
    }
  }

  return out;
}

/** FNV-1a 64-bit over UTF-8, hex. Synchronous (crypto.subtle is async) and reproducible in Go (hash/fnv.New64a). */
const FNV_OFFSET = 0xcbf29ce484222325n;
const FNV_PRIME = 0x100000001b3n;
const MASK64 = 0xffffffffffffffffn;
const utf8 = new TextEncoder();

export function fnv1a64(text: string): string {
  let h = FNV_OFFSET;
  for (const b of utf8.encode(text)) {
    h ^= BigInt(b);
    h = (h * FNV_PRIME) & MASK64;
  }

  return h.toString(16).padStart(16, '0');
}

export function stackFingerprint(errorType: string, functions: readonly string[]): string {
  // Top 5 frames: deeper frames (framework internals, scheduler) vary with the path into the bug, not the bug.
  return fnv1a64(errorType + '|' + functions.slice(0, 5).join('>'));
}
