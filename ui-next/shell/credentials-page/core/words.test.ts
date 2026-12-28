import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import {
  GENERIC_FAILURE,
  NO_KEYCHAIN_BUILD,
  PAGE,
  REASON_CODES,
  REASONS,
  RESET,
  REMOVAL_LIST_CODE,
  REMOVAL_LIST_TEXT,
  TIMEOUT_CODE,
  TYPE_WORDS,
  UNKNOWN_REASON,
} from './words';

// The page has words of its own for the store's states: a title and one short line. The host sends a code for each reason, not a sentence, so these tests read the Go source that names the reasons and the codes (`credential_service_errors.go`,
// `credential_stored.go`) and fail when a reason or a code the host added has no words, or one the page words is no longer the host's.

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..');
const read = (file: string): string =>
  readFileSync(path.join(repo, 'backend/pkg/plugin', file), 'utf8');

/** The Go file with its string concatenations joined (`"a "+\n\t"b"` is one literal), so that a sentence the source splits over lines is found whole. */
const errors = read('credential_service_errors.go')
  .replace(/"\s*\+\s*"/g, '')
  .replace(/"\s*\+\s*\n\s*"/g, '');
const stored = read('credential_stored.go');

/** The sentence as Go writes it between quotes. */
const quoted = (text: string): string => text.replaceAll('\\', '\\\\').replaceAll('"', '\\"');

describe("the host's sentences, as far as the page keeps one", () => {
  it('has the sentence of the list of removed connections, and the generic sentence the page says for a failure it was not told the class of', () => {
    expect(errors).toContain(`"${quoted(REMOVAL_LIST_TEXT)}"`);
    expect(GENERIC_FAILURE).toBe('The operation could not be completed.');
  });
});

describe("the host's codes", () => {
  it('has a reason for every code the host words as a refusal of a store that cannot be used, and a code for every reason the status can name', () => {
    const hostCodes = [...errors.matchAll(/storeWords\("([A-Z_]+)"/g)].map(
      (match) => match[1] ?? '',
    );
    expect(hostCodes.length).toBeGreaterThanOrEqual(9);
    expect(hostCodes.filter((code) => !Object.hasOwn(REASON_CODES, code))).toEqual([]);
    expect(errors).toContain('code: "CREDENTIAL_RECORD_UNREADABLE"');
    expect(Object.hasOwn(REASON_CODES, 'CREDENTIAL_RECORD_UNREADABLE')).toBe(true);
    // Each reason the table words is a reason the host has.
    for (const reason of Object.values(REASON_CODES)) {
      expect({ reason, host: stored.includes(`"${reason}"`) }).toEqual({ reason, host: true });
      expect({ reason, words: Object.hasOwn(REASONS, reason) }).toEqual({ reason, words: true });
    }
  });

  it('has the codes of the list of removed connections and of a deadline, as the host spells them', () => {
    expect(readFileSync(path.join(repo, 'backend/pkg/apperror/resource.go'), 'utf8')).toContain(
      `"${REMOVAL_LIST_CODE}"`,
    );
    expect(errors).toContain(`"${TIMEOUT_CODE}"`);
  });
});

describe("the words that are the page's own", () => {
  it('words the eight canonical types the SDK has, by their ids, and no other', () => {
    expect(Object.keys(TYPE_WORDS).sort()).toEqual([
      'core.aws-credentials/v1',
      'core.basic/v1',
      'core.bearer/v1',
      'core.oauth-token-set/v1',
      'core.opaque/v1',
      'core.ssh-cert/v1',
      'core.ssh-key/v1',
      'core.x509/v1',
    ]);
  });

  it('says each state of the store in a title and one short line, which names no action the page does not have', () => {
    const all = [...Object.values(REASONS), UNKNOWN_REASON, NO_KEYCHAIN_BUILD];
    for (const { title, line } of all) {
      expect(title.length).toBeGreaterThan(0);
      expect(title.length).toBeLessThanOrEqual(32);
      expect(line.length).toBeGreaterThan(0);
      expect(line.length).toBeLessThanOrEqual(56);
      expect(`${title} ${line}`).not.toMatch(
        /\b(reset|erase|delete)\b.*\b(button|click|press)\b|message above|text above|see above/i,
      );
    }
  });

  it("keeps the page's panels to a title and one short line", () => {
    for (const words of [
      PAGE.plugins,
      PAGE.empty,
      PAGE.unlisted,
      PAGE.unreachable,
      PAGE.waiting,
      PAGE.stopped,
      PAGE.select,
    ]) {
      expect(words.title.length).toBeLessThanOrEqual(32);
      expect(words.hint.length).toBeLessThanOrEqual(56);
    }

    for (const words of [RESET.done, RESET.failed]) {
      expect(words.title.length).toBeLessThanOrEqual(32);
      expect(words.hint.length).toBeLessThanOrEqual(56);
    }
  });

  it('says what the reset erases as the host does, in one sentence, and the phrase to type', () => {
    expect(errors).toContain(
      '"erases every stored credential and binding of every plugin on this installation"',
    );
    expect(RESET.message).toBe(
      'Erases every stored credential and binding of every plugin on this installation.',
    );
    expect(RESET.phrase).toBe('erase credentials');
  });
});
