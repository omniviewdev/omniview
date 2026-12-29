import { describe, expect, it, vi } from 'vitest';
import { CHECKED_FORMATS, LONGEST, PATTERNS, warningOf } from './formats';

// What a value is held against its field's format: a line of what is wrong and what to do, or nothing. The examples are the vendors' own documentation examples, never a real value.

const FITS: Readonly<Record<string, readonly string[]>> = {
  'bearer-token': [
    'eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJhbGljZSJ9.c2lnbmF0dXJl',
    'ghp_xxxxxxxxxxxxxxxxxxxx',
  ],
  'pem-certificate-chain': ['-----BEGIN CERTIFICATE-----\nMIIBzTCC\n-----END CERTIFICATE-----\n'],
  'pem-private-key': [
    '-----BEGIN PRIVATE KEY-----\nMIIEvQ\n-----END PRIVATE KEY-----',
    '-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----',
    '-----BEGIN EC PRIVATE KEY-----\nMHcCAQ\n-----END EC PRIVATE KEY-----',
  ],
  'openssh-private-key': [
    '-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----\n',
    '-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----',
  ],
  'openssh-user-certificate': [
    'ssh-ed25519-cert-v01@openssh.com AAAAIHNzaC1lZDI1NTE5LWNlcnQtdjAxQG9wZW5zc2guY29t alice@example\n',
  ],
  'aws-access-key-id': ['AKIAIOSFODNN7EXAMPLE', 'ASIAIOSFODNN7EXAMPLE'],
  'aws-secret-access-key': ['wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY'],
  'aws-arn': ['arn:aws:iam::123456789012:role/Admin', 'arn:aws-us-gov:s3:::bucket/key'],
  'aws-region': ['us-east-1', 'eu-west-2', 'us-gov-west-1', 'ap-southeast-1'],
  'aws-account-id': ['123456789012'],
  url: ['https://vault.example.com:8200', 'http://127.0.0.1:8200'],
  host: ['db.example.com', 'localhost', '10.0.0.1', '[::1]'],
  port: ['1', '5432', '65535'],
  email: ['alice@example.com', 'a.b+c@sub.example.co.uk'],
  uuid: ['123e4567-e89b-12d3-a456-426614174000'],
  duration: ['15m', '1h30m', '3600', '1.5h', '250ms'],
  json: ['{"a":1}', '[]', '"text"'],
  uri: [
    'postgres://user:password@db.example.com:5432/app?sslmode=require',
    'redis://localhost:6379',
  ],
};

const MISFITS: Readonly<Record<string, readonly string[]>> = {
  'bearer-token': [
    'Bearer eyJhbGciOiJSUzI1NiJ9.e30.c2ln',
    'eyJhbGciOiJSUzI1NiJ9 e30 c2ln',
    'eyJhbGciOiJSUzI1NiJ9.e30.c2ln\n',
    ' eyJhbGciOiJSUzI1NiJ9.e30.c2ln',
  ],
  'pem-certificate-chain': [
    'a plain sentence that is not a certificate',
    '-----BEGIN PRIVATE KEY-----\nMIIEvQ\n-----END PRIVATE KEY-----',
  ],
  'pem-private-key': [
    '-----BEGIN CERTIFICATE-----\nMIIBzTCC\n-----END CERTIFICATE-----',
    '-----BEGIN ENCRYPTED PRIVATE KEY-----\nMIIFHDBO\n-----END ENCRYPTED PRIVATE KEY-----',
    '-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0123\n\nMIIEow\n-----END RSA PRIVATE KEY-----',
  ],
  'openssh-private-key': [
    'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl alice@example',
    '-----BEGIN ENCRYPTED PRIVATE KEY-----\nMIIFHDBO\n-----END ENCRYPTED PRIVATE KEY-----',
  ],
  'openssh-user-certificate': [
    'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl alice@example',
    'not a certificate at all',
  ],
  'aws-access-key-id': [
    'AKIAIOSFODNN7EXAMPL',
    'AKIAIOSFODNN7EXAMPLEE',
    'AGPAIOSFODNN7EXAMPLE',
    'akiaiosfodnn7example',
    '123456789012',
  ],
  'aws-secret-access-key': [
    'wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKE',
    'wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEYY',
    'wJalrXUtnFEMI K7MDENG bPxRfiCYEXAMPLEKEY',
  ],
  'aws-arn': ['arn:aws:iam:role/Admin', 'role/Operator', 'arn:gcp:iam::210987654321:role/Admin'],
  'aws-region': ['us_east_1', 'useast1', 'US-EAST-1', 'eu-central'],
  'aws-account-id': ['12345678901', '1234567890123', '12345678901a'],
  url: ['vault.example.com', 'localhost:8200', 'ftp://example.com', 'http:', 'not a url'],
  host: [
    'https://warehouse.example.net',
    'warehouse.example.net/path',
    'db example',
    'warehouse.example.net:5432',
  ],
  port: ['0', '65536', '54a2', '-1', '5432.5'],
  email: [
    'alice',
    'alice@',
    '@example.org',
    'alice@example',
    'alice smith@example.org',
    'a@.com',
    'a@b..c',
    'a@b@example.org',
  ],
  uuid: ['123e4567e89b12d3a456426614174000', '123e4567-e89b-12d3-a456-42661417400', 'not-a-uuid'],
  duration: ['fifteen minutes', '15 m', '1d', 'm15', '-5s'],
  json: ['{"a":1', "{'a': 1}", 'plain text', '{"a":1,}'],
  uri: ['db.example.com:5432', 'redis:/user@db', 'just some words, no scheme'],
};

/** Every run of `size` characters of a text. */
const runs = (text: string, size: number): string[] =>
  Array.from({ length: Math.max(0, text.length - size + 1) }, (_, at) => text.slice(at, at + size));

describe("warningOf: a value held against its field's format", () => {
  it('says nothing for a value that fits, for each format that has a check', () => {
    for (const [format, values] of Object.entries(FITS)) {
      for (const value of values) {
        expect(warningOf(format, value), `${format}: ${value.slice(0, 40)}`).toBeUndefined();
      }
    }
  });

  it('says what is wrong and what to do for a value that does not, in a short line that ends where a sentence ends', () => {
    for (const [format, values] of Object.entries(MISFITS)) {
      for (const value of values) {
        const said = warningOf(format, value);
        expect(said, `${format}: ${value.slice(0, 40)}`).toEqual(expect.any(String));
        expect(said, `${format}: ${value.slice(0, 40)}`).toMatch(/[.]$/);
        expect(said?.length ?? 0, `${format}: ${value.slice(0, 40)}`).toBeLessThanOrEqual(80);
      }
    }
  });

  it('never holds the value: not the whole of it, and no run of sixteen characters of it', () => {
    for (const [format, values] of Object.entries(MISFITS)) {
      for (const value of values) {
        const said = warningOf(format, value) ?? '';
        if (value.trim().length >= 6) {
          expect(said, `${format}: the whole value`).not.toContain(value.trim());
        }

        for (const run of runs(value, 16)) {
          expect(said, `${format}: ${run}`).not.toContain(run);
        }
      }
    }
  });

  it('says the same of two values that are wrong in the same way, so that what it says depends on nothing of what was typed', () => {
    expect(warningOf('aws-access-key-id', 'AKIAIOSFODNN7EXAMPL')).toBe(
      warningOf('aws-access-key-id', 'AKIAIOSFODNN7EXAMPLEE'),
    );
    expect(warningOf('aws-secret-access-key', 'short')).toBe(
      warningOf('aws-secret-access-key', 'a-much-longer-value-that-is-just-as-wrong-as-it-was'),
    );
    expect(warningOf('pem-private-key', 'one')).toBe(
      warningOf('pem-private-key', 'a second text that is not a key at all'),
    );
  });

  it("knows a sample of each side for every format it checks, and checks the formats of the SDK's canonical types", () => {
    expect([...CHECKED_FORMATS].sort()).toEqual(Object.keys(FITS).sort());
    expect(Object.keys(MISFITS).sort()).toEqual(Object.keys(FITS).sort());
    for (const canonical of [
      'bearer-token',
      'pem-certificate-chain',
      'pem-private-key',
      'openssh-private-key',
      'openssh-user-certificate',
      'aws-access-key-id',
      'aws-secret-access-key',
    ]) {
      expect(CHECKED_FORMATS, canonical).toContain(canonical);
    }
  });

  it('says nothing for no value, a blank one, a format with no check, and a value longer than it reads', () => {
    expect(warningOf('aws-access-key-id', '')).toBeUndefined();
    expect(warningOf('aws-access-key-id', ' \n ')).toBeUndefined();
    expect(warningOf('', 'anything')).toBeUndefined();
    expect(warningOf('text', 'anything')).toBeUndefined();
    expect(warningOf('vault-token', 'anything')).toBeUndefined();
    expect(warningOf('aws-access-key-id', 'A'.repeat(65_537))).toBeUndefined();
    expect(warningOf('json', `[${'1,'.repeat(40_000)}1`)).toBeUndefined();
  });

  it('takes the name of a format that an object has of its own for no format, as a plugin may spell it', () => {
    for (const format of ['constructor', '__proto__', 'toString', 'hasOwnProperty', 'valueOf']) {
      expect(warningOf(format, 'anything'), format).toBeUndefined();
    }
  });
});

// A field may hold 64 KiB, and a check runs when a value rests: one that backtracks is quadratic in what it reads (an email pattern took 1.7 s on one value of this size). The cost is held by what is deterministic: how many characters the patterns are given.
describe('the cost of a check', () => {
  const BIG = 65_536;
  /** Values as long as a field may hold, in the shapes that make a backtracking pattern work hardest. */
  const HOSTILE: readonly string[] = [
    `a@${'.'.repeat(BIG - 4)} `,
    `a@a${'.a'.repeat((BIG - 4) / 2)} `,
    `${'a'.repeat(BIG - 2)}@`,
    `-----BEGIN ${'A'.repeat(BIG - 11)}`,
    'Proc-Type:'.repeat(Math.floor(BIG / 10)),
    `Proc-Type:${' '.repeat(BIG - 10)}`,
    `ssh-ed25519-cert-v01@openssh.com${' '.repeat(BIG - 33)}x`,
    `${'1'.repeat(BIG - 1)}x`,
    `${'a.'.repeat(BIG / 2 - 1)}!`,
    '-a'.repeat(BIG / 2),
    `${' '.repeat(BIG - 1)}x`,
    `arn:aws:${':'.repeat(BIG - 8)}`,
  ];

  /** How many characters the patterns are given while `run` runs. */
  const offered = (run: () => void): number => {
    let total = 0;
    const original = RegExp.prototype.test;
    const spy = vi.spyOn(RegExp.prototype, 'test').mockImplementation(function (
      this: RegExp,
      text: string,
    ): boolean {
      total += String(text).length;
      return original.call(this, text);
    });
    try {
      run();
    } finally {
      spy.mockRestore();
    }

    return total;
  };

  it('gives no pattern a character of a value that is longer than its format can be, whatever the value is, and says so', () => {
    for (const [format, longest] of Object.entries(LONGEST)) {
      for (const value of HOSTILE) {
        expect(value.length).toBeGreaterThan(longest);
        let said: string | undefined;
        const given = offered(() => {
          said = warningOf(format, value);
        });
        expect(given, `${format}: ${value.slice(0, 16)}`).toBe(0);
        expect(said, `${format}: ${value.slice(0, 16)}`).toEqual(expect.any(String));
      }
    }
  });

  it('gives the patterns of the other formats a value a few times at most: each is read in one pass', () => {
    for (const format of CHECKED_FORMATS.filter((name) => !Object.hasOwn(LONGEST, name))) {
      for (const value of HOSTILE) {
        expect(
          offered(() => {
            warningOf(format, value);
          }),
          `${format}: ${value.slice(0, 16)}`,
        ).toBeLessThanOrEqual(3 * value.length);
      }
    }
  });

  // A repeat of a group that holds a repeat that has no bound: `(a+)+`, `(a*)*`, `(\w+\s?)*`, `(a|b+)+`, `(a+){2,}`.
  const NESTED = /\((?:\?:)?[^()]*(?:[+*]|\{\d+,\})[^()]*\)(?:[+*]|\{\d+,\})/;

  it('holds every pattern to no repeat of a repeat without a bound', () => {
    for (const [name, pattern] of Object.entries(PATTERNS)) {
      expect(NESTED.test(pattern.source), `${name}: ${pattern.source}`).toBe(false);
    }
  });

  it('sees the nested repeats it is meant to see, and none in a repeat that has a bound', () => {
    for (const bad of [
      '^(a+)+$',
      '^(a*)*$',
      '^(\\w+\\s?)*$',
      '^(a|b+)+$',
      '^(a+){2,}$',
      '^(?:\\.[a-z]+)+$',
    ]) {
      expect(NESTED.test(bad), bad).toBe(true);
    }

    for (const good of [
      '^(?:\\.[a-z]{1,8}){1,4}$',
      '^(?:[A-Z]+ )?X$',
      '^[a-z]+(?:-[a-z]{1,4}){0,3}$',
    ]) {
      expect(NESTED.test(good), good).toBe(false);
    }
  });
});
