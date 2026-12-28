// What a person typed, held against the `format` the field declares (the SDK's vocabulary of formats, `credential.presentation.v1`: an identifier that says what a value looks like, and that a host may check). A check says, in a line, what is wrong and what to do
// ("Problem. Fix."), and only warns: it never stops Create, because the host's check of the material and the plugin's own have the last word, and a format this page does not know is plain text. A line names no value: a secret is never echoed, and a line that quoted one would put
// it in the text of the page (nor does it say how long a value is). Pure and bounded: a value longer than `READ` is not read, nothing here keeps anything of what it is given, and every check reads a value in one pass: a field may hold 64 KiB, and a check that backtracks is
// quadratic in what it reads.

/** The longest value a check reads, in characters: the host's longest field is 64 KiB, and a longer text is the host's to refuse. */
const READ = 65_536;

type Check = (value: string) => string | undefined;

/**
 * The longest a value of a format may be, for the formats whose values are short: a value longer than this is not one, and is said so at once, without a pattern reading it. So no pattern is given more than this many characters of what a person pastes, however long it is.
 */
export const LONGEST = {
  'aws-access-key-id': 20,
  'aws-secret-access-key': 40,
  'aws-arn': 2048,
  'aws-region': 32,
  'aws-account-id': 12,
  host: 253,
  port: 5,
  email: 254,
  uuid: 36,
  duration: 64,
} as const;

/**
 * The patterns the checks run, none with a repeat that is itself repeated without a bound (`(a+)+`, `(a*)*`): the tests hold the list to that, and to every pattern of a short format being run only on a value that is short.
 */
export const PATTERNS = {
  bearer: /^Bearer\s/i,
  awsAccessKeyId: /^(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}$/,
  awsSecretAccessKey: /^[A-Za-z0-9/+=]{40}$/,
  awsArn: /^arn:aws[a-z-]*:[a-z0-9-]+:[a-z0-9-]*:\d{0,12}:\S+$/,
  awsRegion: /^[a-z]{2}(?:-[a-z]{1,16}){1,4}-\d{1,2}$/,
  awsAccountId: /^\d{12}$/,
  hostLabel: /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/,
  hostAddress: /^(?:\[[0-9A-Fa-f:.]+\]|[0-9A-Fa-f:.]+)$/,
  port: /^\d{1,5}$/,
  uuid: /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i,
  duration: /^(?:\d+(?:\.\d+)?(?:ns|us|\u00b5s|ms|s|m|h)){1,32}$|^\d+$/,
  uri: /^[A-Za-z][A-Za-z0-9+.-]*:\/\/\S+$/,
  pemPrivateKey: /-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----/,
  pemEncrypted: /-----BEGIN ENCRYPTED PRIVATE KEY-----|Proc-Type:\s*4,ENCRYPTED/,
  sshCertificate:
    /^(?:ssh|ecdsa-sha2|sk-ssh|sk-ecdsa-sha2)[a-z0-9@.-]*-cert-v01@openssh\.com\s+[A-Za-z0-9+/=]+/,
} as const;

const PEM_CERTIFICATE = '-----BEGIN CERTIFICATE-----';
const OPENSSH_PRIVATE_KEY = '-----BEGIN OPENSSH PRIVATE KEY-----';

function isWebAddress(value: string): boolean {
  try {
    const url = new URL(value);
    return (url.protocol === 'https:' || url.protocol === 'http:') && url.hostname !== '';
  } catch {
    return false;
  }
}

function isJson(value: string): boolean {
  try {
    JSON.parse(value);
    return true;
  } catch {
    return false;
  }
}

/** A name or an address: dot-separated labels of letters, digits and hyphens, or the digits, colons and dots of an address (an IPv6 one in brackets). Read in one pass: the labels are cut at the dots and each is held to 63 characters. */
const isHost = (value: string): boolean =>
  PATTERNS.hostAddress.test(value) ||
  value.split('.').every((label) => PATTERNS.hostLabel.test(label));

/** One `@`, something before it, no blank anywhere, and after it at least two dot-separated parts that are not empty. Read in one pass, by cutting the text and not by a pattern that has to try each dot. */
function isEmail(value: string): boolean {
  const at = value.indexOf('@');
  if (at < 1 || value.includes('@', at + 1) || /\s/.test(value)) {
    return false;
  }

  const parts = value.slice(at + 1).split('.');
  return parts.length >= 2 && parts.every((part) => part !== '');
}

/** A check of a value that is short: a longer one is not of this format, and is said so before anything reads it. */
const within =
  (max: number, say: string, fits: (value: string) => boolean): Check =>
  (value) =>
    value.length > max || !fits(value) ? say : undefined;

/** The checks, by the format they hold a value against. The lines are short, in the form "Problem. Fix.", and none is longer than the narrow sheet draws on one line (80 characters: the lane under a field is one line, and a cut one says the rest only as a tip). */
const CHECKS: Readonly<Record<string, Check>> = {
  'bearer-token': (value) =>
    PATTERNS.bearer.test(value)
      ? 'Starts with "Bearer". Paste only the token.'
      : value !== value.trim()
        ? 'A space or line break around the token. Remove it.'
        : /\s/.test(value)
          ? 'A token has no spaces or line breaks. Paste only the token.'
          : undefined,
  'pem-certificate-chain': (value) =>
    value.includes(PEM_CERTIFICATE)
      ? undefined
      : 'Not a PEM certificate. Paste the file from its BEGIN line.',
  'pem-private-key': (value) =>
    PATTERNS.pemEncrypted.test(value)
      ? 'This key is encrypted. Decrypt it first: there is no passphrase field.'
      : PATTERNS.pemPrivateKey.test(value)
        ? undefined
        : 'Not a PEM private key. Paste the file from its BEGIN line.',
  'openssh-private-key': (value) =>
    PATTERNS.pemEncrypted.test(value)
      ? 'This key is encrypted. Decrypt it first: there is no passphrase field.'
      : value.includes(OPENSSH_PRIVATE_KEY) || PATTERNS.pemPrivateKey.test(value)
        ? undefined
        : 'Not an OpenSSH private key. Paste the whole file.',
  'openssh-user-certificate': (value) =>
    PATTERNS.sshCertificate.test(value.trim())
      ? undefined
      : 'Not an SSH certificate. Paste the one line of the -cert.pub file.',
  'aws-access-key-id': within(
    LONGEST['aws-access-key-id'],
    'A key ID starts with AKIA or ASIA and has 20 characters.',
    (value) => PATTERNS.awsAccessKeyId.test(value),
  ),
  'aws-secret-access-key': within(
    LONGEST['aws-secret-access-key'],
    'A secret access key has 40 characters. Copy it again.',
    (value) => PATTERNS.awsSecretAccessKey.test(value),
  ),
  'aws-arn': within(
    LONGEST['aws-arn'],
    'Not an ARN. It looks like arn:aws:iam::123456789012:role/Admin.',
    (value) => PATTERNS.awsArn.test(value),
  ),
  'aws-region': within(LONGEST['aws-region'], 'Not a region. It looks like us-east-1.', (value) =>
    PATTERNS.awsRegion.test(value),
  ),
  'aws-account-id': within(LONGEST['aws-account-id'], 'An account ID is 12 digits.', (value) =>
    PATTERNS.awsAccountId.test(value),
  ),
  url: (value) =>
    isWebAddress(value)
      ? undefined
      : 'Not a web address. Start it with https:// and the server name.',
  host: within(LONGEST.host, 'Write only the host name or address, like db.example.com.', isHost),
  port: within(
    LONGEST.port,
    'A port is a number from 1 to 65535.',
    (value) => PATTERNS.port.test(value) && Number(value) >= 1 && Number(value) <= 65_535,
  ),
  email: within(LONGEST.email, 'Not an email address. It looks like name@example.com.', isEmail),
  uuid: within(LONGEST.uuid, 'Not a UUID. It has 32 hex digits in groups of 8-4-4-4-12.', (value) =>
    PATTERNS.uuid.test(value),
  ),
  duration: within(
    LONGEST.duration,
    'Not a duration. Write 15m or 1h, or a number of seconds.',
    (value) => PATTERNS.duration.test(value),
  ),
  json: (value) =>
    isJson(value) ? undefined : 'Not valid JSON. Check the braces, quotes and commas.',
  uri: (value) =>
    PATTERNS.uri.test(value)
      ? undefined
      : 'Not a connection string. It starts with a scheme, like postgres://.',
};

/**
 * What is wrong with `value` for a field of `format`, in a line that says what to do, or nothing: the value fits, there is none (that is what "required" is for), the format has no check here, or the value is longer than a check reads. The line never holds the value.
 */
export function warningOf(format: string, value: string): string | undefined {
  if (value.trim() === '' || value.length > READ || !Object.hasOwn(CHECKS, format)) {
    return undefined;
  }

  return CHECKS[format]?.(value);
}

/** The formats that have a check, for the tests. */
export const CHECKED_FORMATS: readonly string[] = Object.keys(CHECKS);
