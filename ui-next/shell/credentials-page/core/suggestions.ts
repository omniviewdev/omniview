import { issuerKeyOf, type IssuerFacts } from './issuers';
import { BOUNDS, countOf, plain } from './text';
import { inSentence } from './titles';
import type { Row } from './types';

// What the page makes of the ways the host suggests to fill a slot that nothing is bound to. A way is only a suggestion: a person reads all of it, the plugin's id, the connection that holds the sign-in, what it signs in as and every setting, and chooses it. What is
// read is bounded and cleaned for the view; what is sent back on a person's yes is the value as the host said it, so that what is made is what was shown.

/** The most ways of one slot the page reads: the host gives four. */
const MAX_WAYS = 4;
/** The most settings of a way: those of an issuer. */
const MAX_SETTINGS = 16;
/** The longest value the host takes of a setting or an id, in bytes (`maxIssuerParameterBytes`); a view cuts nothing within it. */
const MAX_VALUE = 2048;

/** A setting of a way: what is sent, as the host said it, and what a person reads. */
export type Setting = { readonly name: string; readonly sent: string; readonly shown: string };

export type Way = {
  readonly action: 'bind' | 'create';
  readonly reason: 'audience' | 'sign-in' | 'unknown';
  /** The credential to bind; empty where one is to be made. */
  readonly credential: string;
  /** As the host said them: what is sent. */
  readonly issuerPlugin: string;
  readonly issuer: string;
  readonly candidate: string;
  readonly settings: readonly Setting[];
  /** The plugin and connection that hold the sign-in; empty for an audience. */
  readonly holderPlugin: string;
  readonly holderConnection: string;
};

export type SlotWays = {
  readonly ways: readonly Way[];
  readonly leftOut: number;
  /** An issuer that could have had a way for the slot did not say what it offers. */ readonly unanswered: boolean;
};

export const NO_WAYS: SlotWays = Object.freeze({ ways: [], leftOut: 0, unanswered: false });

export const SUGGESTED = Object.freeze({
  title: 'Suggested',
  reading: 'Reading suggestions\u2026',
  none: 'Nothing is suggested for this slot.',
  unread: "Couldn't read suggestions.",
  held: (label: string): string => `Use ${label}`,
  through: (plugin: string, connection: string): string =>
    `Sign in through ${plugin} ${connection}`,
  why: {
    audience: 'Its issuer says it is for the server of this connection.',
    // What the two plugins state, which the host did not check.
    'sign-in':
      'The plugins say that the two connections sign in alike. Omniview has not checked this.',
    unknown: '',
  },
  facts: {
    plugin: 'Plugin',
    issuer: 'Issuer',
    holder: 'Connection',
    candidate: 'Signs in as',
    target: 'For',
  },
  leftOut: (count: number): string =>
    count === 1 ? '1 more way is not shown.' : `${String(count)} more ways are not shown.`,
  /** The button of a way: it opens the sheet that says all of it again. */
  review: 'Review\u2026',
  create: 'Create and bind',
  made: 'A credential was created. It is not bound to this slot.',
  unanswered: 'An issuer did not answer. Refresh to ask again.',
  credential: 'Credential',
  no: (label: string): string => `No ${inSentence(label)}`,
  named: 'It is created already.',
  bind: 'Bind',
  next: 'The connection uses it from its next start.',
});

const looseOf = (value: unknown): Readonly<Record<string, unknown>> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};

const listOf = (value: unknown): readonly unknown[] =>
  Array.isArray(value) ? (value as readonly unknown[]) : [];

/** A value that is sent back as it came: text within the host's bound, or nothing. */
const sent = (value: unknown): string =>
  typeof value === 'string' && value.length <= MAX_VALUE ? value : '';

function wayOf(wire: unknown): Way | undefined {
  const way = looseOf(wire);
  const action = way.action === 'bind' || way.action === 'create' ? way.action : undefined;
  const parameters = Object.entries(looseOf(way.parameters));
  // A way with a setting the page cannot hold whole is not offered: what a person accepts is all of what they read.
  if (
    action === undefined ||
    parameters.length > MAX_SETTINGS ||
    parameters.some(([name, value]) => sent(name) === '' || sent(value) === '')
  ) {
    return undefined;
  }

  const read: Way = {
    action,
    reason: way.reason === 'audience' || way.reason === 'sign-in' ? way.reason : 'unknown',
    credential: sent(way.credential),
    issuerPlugin: sent(way.issuerPlugin),
    issuer: sent(way.issuer),
    candidate: sent(way.candidate),
    settings: parameters
      .map(([name, value]) => ({ name, sent: sent(value), shown: plain(value, MAX_VALUE) }))
      .sort((a, b) => (a.name < b.name ? -1 : 1)),
    holderPlugin: sent(way.holderPlugin),
    holderConnection: sent(way.holderConnection),
  };
  // A character that draws as nothing and that the cleaning of a view keeps (a Hangul filler) would make a value read as another: such a way is not offered.
  const unseen = [
    plain(read.candidate, MAX_VALUE),
    ...read.settings.map((setting) => setting.shown),
  ].some((value) => /\p{Default_Ignorable_Code_Point}/u.test(value));
  return unseen ||
    read.issuerPlugin === '' ||
    read.issuer === '' ||
    read.candidate === '' ||
    (action === 'bind' && read.credential === '')
    ? undefined
    : read;
}

/** The ways of the slot in the host's answer, and how many of the ways that fit it are not among them. */
export function slotWaysOf(wire: unknown, slot: string): SlotWays {
  const entry = listOf(wire)
    .map(looseOf)
    .find((candidate) => plain(candidate.slot, BOUNDS.slot) === slot);
  if (entry === undefined) {
    return NO_WAYS;
  }

  const listed = listOf(entry.ways);
  const ways = listed.slice(0, MAX_WAYS).flatMap((way) => wayOf(way) ?? []);
  return {
    ways,
    leftOut: countOf(entry.leftOut) + listed.length - ways.length,
    unanswered: entry.unanswered === true,
  };
}

export type Fact = {
  readonly label: string;
  readonly value: string;
  /** The connection the value is the name of. */
  readonly connection?: { readonly plugin: string; readonly key: string } | undefined;
};

/** A way as a person reads it. */
export type Offered = {
  readonly way: Way;
  readonly title: string;
  readonly why: string;
  readonly facts: readonly Fact[];
  /** The name a new credential starts with. */ readonly name: string;
};

export type Naming = {
  /** The plugin of the connection the ways are for. */
  readonly plugin: string;
  readonly rows: readonly Row[];
  readonly issuers: readonly IssuerFacts[];
  readonly pluginName: (id: string) => string | undefined;
  readonly connectionName: (plugin: string, key: string) => string | undefined;
};

/** The way in words, or nothing where the page cannot say what it would bind: a credential it does not list. */
export function offeredOf(way: Way, naming: Naming): Offered | undefined {
  const issuerPlugin = plain(way.issuerPlugin, BOUNDS.plugin);
  const issuer = naming.issuers.find(
    (candidate) => candidate.key === issuerKeyOf(issuerPlugin, plain(way.issuer, BOUNDS.issuer)),
  );
  const pluginName = naming.pluginName(issuerPlugin) ?? issuerPlugin;
  const holder =
    way.holderPlugin === ''
      ? undefined
      : (naming.connectionName(way.holderPlugin, way.holderConnection) ?? 'Unlisted connection');
  const bound =
    way.action === 'bind'
      ? naming.rows.find(
          (row) =>
            row.plugin === naming.plugin && row.id === way.credential && row.form === 'credential',
        )
      : undefined;
  if (way.action === 'bind' && bound === undefined) {
    return undefined;
  }

  const candidate = plain(way.candidate, MAX_VALUE);
  const issuerTitle = issuer?.title ?? plain(way.issuer, BOUNDS.issuer);
  return {
    way,
    title:
      bound !== undefined
        ? SUGGESTED.held(bound.label)
        : SUGGESTED.through(pluginName, holder ?? candidate),
    why: SUGGESTED.why[way.reason],
    // What it signs in as and then its settings, the role first: credentials of one profile are told apart by their names.
    name: plain(
      [
        candidate,
        ...way.settings
          .toReversed()
          .map((setting) => setting.shown.slice(setting.shown.lastIndexOf('/') + 1)),
      ].join(' '),
      BOUNDS.candidate,
    ),
    facts: [
      {
        label: SUGGESTED.facts.plugin,
        value: pluginName === issuerPlugin ? issuerPlugin : `${pluginName} (${issuerPlugin})`,
      },
      { label: SUGGESTED.facts.issuer, value: issuerTitle },
      ...(holder === undefined
        ? []
        : [
            {
              label: SUGGESTED.facts.holder,
              value: holder,
              connection: { plugin: way.holderPlugin, key: way.holderConnection },
            },
          ]),
      ...(bound === undefined ? [] : [{ label: SUGGESTED.credential, value: bound.label }]),
      { label: SUGGESTED.facts.candidate, value: candidate },
      ...way.settings.map((setting) => ({
        label:
          issuer?.parameters.find(
            (parameter) => parameter.name === plain(setting.name, BOUNDS.slot),
          )?.label ?? plain(setting.name, BOUNDS.slot),
        value: setting.shown,
      })),
      // A setting the issuer takes and the way does not give is said: a role that is not set is another identity than one that is.
      ...(issuer?.parameters ?? [])
        .filter(
          (parameter) =>
            !parameter.required &&
            way.settings.every((setting) => plain(setting.name, BOUNDS.slot) !== parameter.name),
        )
        .map((parameter) => ({ label: parameter.label, value: SUGGESTED.no(parameter.label) })),
    ],
  };
}
