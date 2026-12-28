import type { StatusRole } from '@omniviewdev/kit';
import { BOUNDS, plain } from '../credentials-page/core/text';
import type {
  Datasource,
  Form,
  Health,
  Provider,
  SettingField,
  SourceType,
  Target,
  TestResult,
} from './types';

// What the page says of a source and of a product, from what the host answers. Pure: no call and no component.

export const nameOf = (text: string): string => plain(text, BOUNDS.label);
/** A host, an address or a place, whole: its end says whose it is, and is never cut. */
export const wholeOf = (text: string): string => plain(text, 4096);
export const keyOf = (target: Target): string => `${target.plugin}\n${target.connection}`;

/** A connection that sources can be kept on: the one the host fixes for a plugin, or one of the plugin's own. */
export type Keeper = {
  readonly target: Target;
  readonly name: string;
  readonly provider: Provider;
  /** The host fixes the connection, and a sign-in is then bound to each datasource; else to the connection. */
  readonly fixed: boolean;
  readonly connected: boolean;
};

export type Source = {
  readonly key: string;
  readonly keeper: Keeper;
  readonly form: Form;
  readonly datasource: Datasource;
};

/** One thing that can be added: a product of a connection, or, of a plugin built before products, its one form. */
export type Product = {
  readonly key: string;
  readonly keeper: Keeper;
  readonly form: Form;
  readonly type: SourceType | undefined;
};

export const sourceKey = (target: Target, id: string): string => `${keyOf(target)}\n${id}`;

export function productsOf(keeper: Keeper, form: Form): readonly Product[] {
  const types = form.types ?? [];
  return (types.length === 0 ? [undefined] : types).map((type) => ({
    key: `${keyOf(keeper.target)}\n${type?.id ?? ''}`,
    keeper,
    form,
    type,
  }));
}

export const typeOf = (form: Form, datasource: Datasource): SourceType | undefined =>
  form.types?.find((type) => type.id === datasource.type);

export const productName = (product: Pick<Product, 'keeper' | 'type'>): string =>
  nameOf(product.type?.name ?? product.keeper.provider.name);

/**
 * Which plugin a product is from, for everything an installed one offers: its names and marks are claims, so it is said wherever one is shown. A built-in,
 * whose connections the host fixes, is the host's own word and says nothing. The plugin's name is cleaned and kept apart from the words around it.
 */
export const makerOf = ({ keeper }: Pick<Product, 'keeper'>): string | undefined =>
  keeper.fixed ? undefined : `from the plugin \u2068${nameOf(keeper.provider.name)}\u2069`;

/** Who is told what a connection holds once it reads from a product: the product, with the plugin that it is from where one is said. */
export const toldOf = (product: Pick<Product, 'keeper' | 'type'>): string =>
  [productName(product), makerOf(product)].filter(Boolean).join(' ');

export type ProductField = SettingField & { readonly example: string };

/** The fields a product shows: its own, in its order, with the form's words and kinds of value. A plugin with no products shows its whole form. */
export function fieldsOf(form: Form, type: SourceType | undefined): readonly ProductField[] {
  if (type === undefined) {
    return form.fields.map((field) => ({ ...field, example: '' }));
  }

  return type.fields.flatMap((of) => {
    const field = form.fields.find((each) => each.name === of.name);
    return field === undefined
      ? []
      : [{ ...field, required: of.required, help: of.help || field.help, example: of.example }];
  });
}

/** The slot a sign-in of a product goes to: empty where it takes none. */
export const slotOf = (form: Form, type: SourceType | undefined): string =>
  type?.credentialSlots[0] ?? form.credentialSlots[0]?.name ?? '';

const KINDS: ReadonlyMap<string, { readonly icon: string; readonly label: string }> = new Map([
  ['series', { icon: 'chart-column', label: 'Metrics' }],
  ['numeric', { icon: 'chart-column', label: 'Metrics' }],
  ['logs', { icon: 'scroll-text', label: 'Logs' }],
  ['events', { icon: 'calendar-clock', label: 'Events' }],
]);

/** What a source gives, each kind once. A kind of a later version is not said. */
export const givesOf = (kinds: ReadonlyArray<string | undefined>) => [
  ...new Map(
    kinds.flatMap((kind) => {
      const known = KINDS.get(kind ?? '');
      return known === undefined ? [] : [[known.label, known] as const];
    }),
  ).values(),
];

export const settingOf = (datasource: Pick<Datasource, 'settings'>, name: string): string =>
  datasource.settings.find((setting) => setting.name === name)?.value ?? '';

/** The address a source is sent to, and `''` where its settings hold none. */
export function addressOf(form: Form, datasource: Pick<Datasource, 'settings'>): string {
  const field = form.fields.find((each) => each.type === 'url');
  return field === undefined ? '' : settingOf(datasource, field.name);
}

const STARTS = ['http://', 'https://'];
const USER_IN_ADDRESS = /^https?:\/\/[^/?#]*@/i;

/** Whether a value is still the start of an address that is being typed, of which nothing is said yet. */
export const startsAnAddress = (value: string): boolean =>
  STARTS.some((start) => start.startsWith(value.toLowerCase()));

// A name with no dot is looked up on the network the computer is on.
const LOCAL_HOST =
  /^([^.:[\]]+|.*\.localhost|.*\.local|.*\.lan|.*\.internal|127(\.\d+){3}|10(\.\d+){3}|192\.168(\.\d+){2}|172\.(1[6-9]|2\d|3[01])(\.\d+){2}|\[::1\]|\[f[cd][0-9a-f]{2}:.*\])$/i;

/** Whether an address is of this computer or of a private network, by the text of its host. */
export function isLocal(address: string): boolean {
  return URL.canParse(address) && LOCAL_HOST.test(new URL(address).hostname);
}

/** The fields with `offered` right after the address. */
export function atTheAddress(
  fields: readonly ProductField[],
  offered: ProductField | undefined,
): readonly ProductField[] {
  if (offered === undefined) {
    return fields;
  }

  const address = fields.find((field) => field.type === 'url');
  return fields.flatMap((field) =>
    field.name === offered.name ? [] : field === address ? [field, offered] : [field],
  );
}

/** The switch that lets the plain HTTP `address` of this computer or a private network through: the one that the plugin `refused` it for, or that is on. */
export function plainSwitch(
  address: string,
  fields: readonly ProductField[],
  refused: ReadonlyMap<string, string> | undefined,
  values: ReadonlyMap<string, string>,
): ProductField | undefined {
  return address.startsWith('http:') && isLocal(address)
    ? fields.find(
        (field) =>
          field.type === 'boolean' &&
          (refused?.has(field.name) === true || values.get(field.name) === 'true'),
      )
    : undefined;
}

export const holdsUser = (value: string): boolean => USER_IN_ADDRESS.test(value);

/** What keeps a value from being an address, in words for its field: the SDK takes an `http` or `https` URL with no user, no query and no fragment. `undefined` for one that is taken, and for none. */
export function addressProblem(value: string): string | undefined {
  if (value === '') {
    return undefined;
  }

  if (!/^https?:\/\//i.test(value)) {
    return 'Start with http:// or https://';
  }

  if (holdsUser(value)) {
    return 'Put the user and password under Sign-in';
  }

  if (/\s/.test(value) || !URL.canParse(value)) {
    return 'This is not an address.';
  }

  return value.includes('?') || value.includes('#')
    ? 'Leave out everything from ? or #.'
    : undefined;
}

/**
 * Whether the server wants a sign-in that it was not given: a step says so, or the sign-in failed, or was refused as none, where none was sent. `sent` says
 * that one was.
 */
export const wantsSignIn = (result: TestResult, sent: boolean): boolean =>
  result.checks?.some((check) => check.result !== 'passed' && check.reason === 'signInWanted') ===
    true ||
  (!sent &&
    (result.checks?.some((check) => check.step === 'signedIn' && check.result === 'failed') ===
      true ||
      result.issues.some((issue) => issue.code === 'unauthorized')));

export const hostOf = (address: string): string =>
  URL.canParse(address) ? new URL(address).host : address;

export type Standing = { readonly role: StatusRole; readonly word: string };

const FAILING: ReadonlyMap<string, { readonly word: string; readonly title: string }> = new Map([
  ['denied', { word: 'Sign-in refused', title: 'refused the sign-in' }],
  ['unavailable', { word: 'Unreachable', title: 'cannot be reached' }],
  ['deadline', { word: 'Too slow', title: 'is too slow to answer' }],
  ['incomplete', { word: 'Incomplete', title: 'is missing something it needs' }],
]);
const failingOf = (health: Health) =>
  FAILING.get(health.class) ?? { word: 'Reads fail', title: 'cannot be read' };

export type Seen = {
  readonly health: Health | undefined;
  /** Whether the source sends a sign-in. */
  readonly signsIn: boolean;
  /** The test made of the source in this window, and whether it was saved after one that failed. */
  readonly tested: TestResult | undefined;
  readonly savedUntested: boolean;
  /** The product needs a sign-in and it is known that none is bound. */
  readonly signInMissing: boolean;
};

const WANTED: Standing = { role: 'attention', word: 'Sign-in needed' };

/** What the page lists as needing a person, above its sources: one that has no sign-in, or whose reads fail. The top row's button counts the same. */
export const needsPerson = (health: Health | undefined, signInMissing: boolean): boolean =>
  signInMissing || (health !== undefined && health.since !== 0);

export function standingOf({
  health,
  signsIn,
  tested,
  savedUntested,
  signInMissing,
}: Seen): Standing {
  if (signInMissing) {
    return { role: 'attention', word: 'No sign-in' };
  }

  if (health !== undefined && health.since !== 0) {
    // A source that sends no sign-in had none refused.
    return health.class === 'denied' && !signsIn
      ? WANTED
      : { role: 'error', word: failingOf(health).word };
  }

  if (health !== undefined && health.unansweredSince !== 0) {
    return { role: 'attention', word: 'Gives no answer' };
  }

  if (health !== undefined && health.lastGood !== 0) {
    return { role: 'healthy', word: 'Working' };
  }

  if (tested !== undefined && wantsSignIn(tested, signsIn)) {
    return WANTED;
  }

  if (savedUntested) {
    return { role: 'attention', word: 'Not tested' };
  }

  if (tested !== undefined) {
    return tested.ok
      ? { role: 'healthy', word: 'Test passed' }
      : { role: 'error', word: 'Test failed' };
  }

  return { role: 'stopped', word: 'Not read yet' };
}

const clock = new Intl.DateTimeFormat(undefined, {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
});
const day = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' });

/** A time of the host (microseconds) as a person reads it: the time of today, else with its day. */
export function whenOf(microseconds: number, now = new Date()): string {
  const at = new Date(microseconds / 1000);
  return at.toDateString() === now.toDateString()
    ? `${clock.format(at)} today`
    : `${day.format(at)}, ${clock.format(at)}`;
}

/** What is wrong with a source that stopped, for its panel: `undefined` while nothing is. */
export function problemOf(
  health: Health | undefined,
  stopped: readonly string[],
  signsIn: boolean,
): { readonly title: string; readonly body: string; readonly denied: boolean } | undefined {
  if (health === undefined || health.since === 0) {
    return undefined;
  }

  const denied = health.class === 'denied';
  const lost = stopped.length === 0 ? '' : ` Data for ${stopped.join(', ')} stopped.`;
  const title = denied && !signsIn ? 'needs a sign-in' : failingOf(health).title;
  return {
    title,
    body: `Since ${whenOf(health.since)}.${lost}${denied && signsIn ? ' The sign-in may have expired.' : ''}`,
    denied,
  };
}

/** "east", or "east and 2 more". */
export const usersOf = (names: readonly string[]): string =>
  names.length < 2
    ? (names[0] ?? 'Not used')
    : `${names[0] ?? ''} and ${String(names.length - 1)} more`;

const STEPS = [
  {
    id: 'answered',
    name: 'Server',
    passed: 'The server answers',
    failed: 'The server cannot be reached',
  },
  {
    id: 'signedIn',
    name: 'Sign-in',
    passed: 'The sign-in is accepted',
    failed: 'The sign-in is refused',
  },
  { id: 'hasData', name: 'Data', passed: 'It has data to read', failed: 'It has no data to read' },
] as const;

/** What a test was made of: the address it went to, the sign-in's name, and how long the call took here. */
export type Asked = {
  readonly host: string;
  readonly signIn: string;
  readonly milliseconds: number;
};

type StepWords = {
  readonly id: string;
  readonly name: string;
  readonly passed: string;
  readonly failed: string;
  readonly state: string;
  readonly detail: string | undefined;
};

/** The steps of a test as `TestSteps` draws them: while it runs one is under way; a plugin built before steps has one of its own. */
export function stepsOf(result: TestResult | undefined, asked: Asked): readonly StepWords[] {
  if (result === undefined) {
    return STEPS.map((step, index) => ({
      ...step,
      state: index === 0 ? 'running' : 'skipped',
      detail: undefined,
    }));
  }

  const checks = result.checks ?? [];
  if (checks.length === 0) {
    return [
      {
        id: 'test',
        name: 'Test',
        passed: 'The test passed',
        failed: 'The test failed',
        state: result.ok ? 'passed' : 'failed',
        detail: `${String(asked.milliseconds)} ms`,
      },
    ];
  }

  const sent = asked.signIn !== '';
  const wanted = wantsSignIn(result, sent);
  return STEPS.flatMap((step): StepWords[] => {
    const check = checks.find((each) => each.step === step.id);
    if (check === undefined) {
      return [];
    }

    if (step.id === 'signedIn' && wanted) {
      return [{ ...step, failed: 'A sign-in is needed', state: 'failed', detail: '' }];
    }

    // A test that passed with no sign-in sent says that none is needed, not that one was not looked at.
    if (step.id === 'signedIn' && result.ok && !sent && check.result !== 'failed') {
      return [{ ...step, passed: 'No sign-in is needed', state: 'passed', detail: '' }];
    }

    // A server that answered with a certificate that is not trusted was reached.
    const words =
      step.id === 'answered' && check.reason?.startsWith('certificate') === true
        ? { ...step, failed: 'The connection is not trusted' }
        : step;

    const took =
      check.milliseconds === undefined || check.milliseconds === 0
        ? ''
        : `, ${String(check.milliseconds)} ms`;
    const detail =
      step.id === 'answered' ? `${asked.host}${took}` : step.id === 'signedIn' ? asked.signIn : '';
    return [{ ...words, state: check.result, detail }];
  });
}
