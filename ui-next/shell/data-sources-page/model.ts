import type { StatusRole } from '@omniviewdev/kit';
import { BOUNDS, plain } from '../credentials-page/core/text';
import type { Datasource, Form, Health, Provider, SettingField, SourceType, Target, TestResult } from './types';

// What the page says of a source and of a product, from what the host answers. Pure: no call and no component.

export const nameOf = (text: string): string => plain(text, BOUNDS.label);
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

export type Source = { readonly key: string; readonly keeper: Keeper; readonly form: Form; readonly datasource: Datasource };

/** One thing that can be added: a product of a connection, or, of a plugin built before products, its one form. */
export type Product = { readonly key: string; readonly keeper: Keeper; readonly form: Form; readonly type: SourceType | undefined };

export const sourceKey = (target: Target, id: string): string => `${keyOf(target)}\n${id}`;

export function productsOf(keeper: Keeper, form: Form): readonly Product[] {
  const types = form.types ?? [];
  return (types.length === 0 ? [undefined] : types).map((type) => ({ key: `${keyOf(keeper.target)}\n${type?.id ?? ''}`, keeper, form, type }));
}

export const typeOf = (form: Form, datasource: Datasource): SourceType | undefined => form.types?.find((type) => type.id === datasource.type);

export const productName = (product: Pick<Product, 'keeper' | 'type'>): string => nameOf(product.type?.name ?? product.keeper.provider.name);

export type ProductField = SettingField & { readonly example: string };

/** The fields a product shows: its own, in its order, with the form's words and kinds of value. A plugin with no products shows its whole form. */
export function fieldsOf(form: Form, type: SourceType | undefined): readonly ProductField[] {
  if (type === undefined) {
    return form.fields.map((field) => ({ ...field, example: '' }));
  }

  return type.fields.flatMap((of) => {
    const field = form.fields.find((each) => each.name === of.name);
    return field === undefined ? [] : [{ ...field, required: of.required, help: of.help || field.help, example: of.example }];
  });
}

// The switch by which a plugin lets a person allow plain HTTP: no form says which setting it is, so it is known by its name.
const PLAIN_HTTP = /(?:insecure|plain).*http/i;
const plainSwitch = (form: Form): SettingField | undefined => form.fields.find((field) => field.type === 'boolean' && PLAIN_HTTP.test(field.name));

const isPlain = (form: Form, values: ReadonlyMap<string, string>): boolean => {
  const address = form.fields.find((field) => field.type === 'url');
  return address !== undefined && /^\s*http:/i.test(values.get(address.name) ?? '');
};

/** The fields a product shows for what is typed: the switch that allows plain HTTP only for an `http` address, so it is sent for none other. */
export function shownFields(form: Form, type: SourceType | undefined, values: ReadonlyMap<string, string>): readonly ProductField[] {
  const plain = plainSwitch(form);
  const fields = fieldsOf(form, type);
  return plain === undefined || isPlain(form, values) ? fields : fields.filter((field) => field.name !== plain.name);
}

/** Why an `http` address cannot be used as it is, to be said at the address; `undefined` for every other. */
export function addressProblem(form: Form, type: SourceType | undefined, values: ReadonlyMap<string, string>): string | undefined {
  const plain = plainSwitch(form);
  if (plain === undefined || !isPlain(form, values)) {
    return undefined;
  }

  // A product of a form that has the switch, and that has none of its own, takes https only.
  if (type !== undefined && !type.fields.some((field) => field.name === plain.name)) {
    return `${nameOf(type.name)} takes https only. Use an https address.`;
  }

  return values.get(plain.name) === 'true' ? undefined : 'http sends everything unencrypted. Use https, or allow it below.';
}

/** The slot a sign-in of a product goes to: empty where it takes none. */
export const slotOf = (form: Form, type: SourceType | undefined): string => type?.credentialSlots[0] ?? form.credentialSlots[0]?.name ?? '';

const KINDS: ReadonlyMap<string, { readonly icon: string; readonly label: string }> = new Map([
  ['series', { icon: 'chart-column', label: 'Metrics' }],
  ['numeric', { icon: 'chart-column', label: 'Metrics' }],
  ['logs', { icon: 'scroll-text', label: 'Logs' }],
  ['events', { icon: 'calendar-clock', label: 'Events' }],
]);

/** What a source gives, each kind once. A kind of a later version is not said. */
export const givesOf = (kinds: ReadonlyArray<string | undefined>) => [...new Map(kinds.flatMap((kind) => {
  const known = KINDS.get(kind ?? '');
  return known === undefined ? [] : [[known.label, known] as const];
})).values()];

export const settingOf = (datasource: Pick<Datasource, 'settings'>, name: string): string => datasource.settings.find((setting) => setting.name === name)?.value ?? '';

/** The address a source is sent to, and `''` where its settings hold none. */
export function addressOf(form: Form, datasource: Pick<Datasource, 'settings'>): string {
  const field = form.fields.find((each) => each.type === 'url');
  return field === undefined ? '' : settingOf(datasource, field.name);
}

export const hostOf = (address: string): string => (URL.canParse(address) ? new URL(address).host : address);

export type Standing = { readonly role: StatusRole; readonly word: string };

const FAILING: ReadonlyMap<string, { readonly word: string; readonly title: string }> = new Map([
  ['denied', { word: 'Sign-in refused', title: 'refused the sign-in' }],
  ['unavailable', { word: 'Unreachable', title: 'cannot be reached' }],
  ['deadline', { word: 'Too slow', title: 'is too slow to answer' }],
  ['incomplete', { word: 'Incomplete', title: 'is missing something it needs' }],
]);
const failingOf = (health: Health) => FAILING.get(health.class) ?? { word: 'Reads fail', title: 'cannot be read' };

export type Seen = {
  readonly health: Health | undefined;
  /** The test made of the source in this window, and whether it was saved after one that failed. */
  readonly tested: TestResult | undefined;
  readonly savedUntested: boolean;
  /** The product needs a sign-in and it is known that none is bound. */
  readonly signInMissing: boolean;
};

export function standingOf({ health, tested, savedUntested, signInMissing }: Seen): Standing {
  if (signInMissing) {
    return { role: 'attention', word: 'No sign-in' };
  }

  if (health !== undefined && health.since !== 0) {
    return { role: 'error', word: failingOf(health).word };
  }

  if (health !== undefined && health.unansweredSince !== 0) {
    return { role: 'attention', word: 'Gives no answer' };
  }

  if (health !== undefined && health.lastGood !== 0) {
    return { role: 'healthy', word: 'Working' };
  }

  if (savedUntested) {
    return { role: 'attention', word: 'Not tested' };
  }

  if (tested !== undefined) {
    return tested.ok ? { role: 'healthy', word: 'Test passed' } : { role: 'error', word: 'Test failed' };
  }

  return { role: 'stopped', word: 'Not read yet' };
}

const clock = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
const day = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric' });

/** A time of the host (microseconds) as a person reads it: the time of today, else with its day. */
export function whenOf(microseconds: number, now = new Date()): string {
  const at = new Date(microseconds / 1000);
  return at.toDateString() === now.toDateString() ? `${clock.format(at)} today` : `${day.format(at)}, ${clock.format(at)}`;
}

/** What is wrong with a source that stopped, for its panel: `undefined` while nothing is. */
export function problemOf(health: Health | undefined, stopped: readonly string[]): { readonly title: string; readonly body: string; readonly denied: boolean } | undefined {
  if (health === undefined || health.since === 0) {
    return undefined;
  }

  const denied = health.class === 'denied';
  const lost = stopped.length === 0 ? '' : ` Data for ${stopped.join(', ')} stopped.`;
  return { title: failingOf(health).title, body: `Since ${whenOf(health.since)}.${lost}${denied ? ' The sign-in may have expired.' : ''}`, denied };
}

/** "east", or "east and 2 more". */
export const usersOf = (names: readonly string[]): string => (names.length < 2 ? (names[0] ?? 'Not used') : `${names[0] ?? ''} and ${String(names.length - 1)} more`);

const STEPS = [
  { id: 'answered', name: 'Server', passed: 'The server answers', failed: 'The server cannot be reached' },
  { id: 'signedIn', name: 'Sign-in', passed: 'The sign-in is accepted', failed: 'The sign-in is refused' },
  { id: 'hasData', name: 'Data', passed: 'It has data to read', failed: 'It has no data to read' },
] as const;

/** What a test was made of: the address it went to, the sign-in's name, and how long the call took here. */
export type Asked = { readonly host: string; readonly signIn: string; readonly milliseconds: number };

type StepWords = { readonly id: string; readonly name: string; readonly passed: string; readonly failed: string; readonly state: string; readonly detail: string | undefined };

/** The steps of a test as `TestSteps` draws them: while it runs one is under way; a plugin built before steps has one of its own. */
export function stepsOf(result: TestResult | undefined, asked: Asked): readonly StepWords[] {
  if (result === undefined) {
    return STEPS.map((step, index) => ({ ...step, state: index === 0 ? 'running' : 'skipped', detail: undefined }));
  }

  const checks = result.checks ?? [];
  if (checks.length === 0) {
    return [{ id: 'test', name: 'Test', passed: 'The test passed', failed: 'The test failed', state: result.ok ? 'passed' : 'failed', detail: `${String(asked.milliseconds)} ms` }];
  }

  return STEPS.flatMap((step): StepWords[] => {
    const check = checks.find((each) => each.step === step.id);
    if (check === undefined) {
      return [];
    }

    // A test that passed with no sign-in sent says that none is needed, not that one was not looked at.
    if (step.id === 'signedIn' && result.ok && asked.signIn === '' && check.result !== 'failed') {
      return [{ ...step, passed: 'No sign-in is needed', state: 'passed', detail: '' }];
    }

    // A server that answered with a certificate that is not trusted was reached.
    const words = step.id === 'answered' && check.reason?.startsWith('certificate') === true ? { ...step, failed: 'The connection is not trusted' } : step;

    const took = check.milliseconds === undefined || check.milliseconds === 0 ? '' : `, ${String(check.milliseconds)} ms`;
    const detail = step.id === 'answered' ? `${asked.host}${took}` : step.id === 'signedIn' ? asked.signIn : '';
    return [{ ...words, state: check.result, detail }];
  });
}
