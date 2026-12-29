import { slotsFor } from './bindings';
import { choicesOf, SAY, type EntryChoice, type SlotDeclaration } from './entry';
import { BOUNDS, countOf, exactly, plain } from './text';
import type { ChangeOutcome, Row, WireCandidate, WireIssuedRequest, WireIssuer } from './types';
import { ISSUED } from './words';
import { compareText } from '../../core/values';

// What the page makes of the issuers the plugins declare and the candidates an issuer offers, and what it checks of a recipe before it asks the host to keep one. Every text here is a plugin's own (the issuer's id, its parameters and inputs, a candidate's label, provenance,
// tier and claims): it is bounded and cleaned before it enters the page, and is drawn as text and nothing else. The host checks the same again and has the last word.

/**
 * A typed parameter of an issuer, with the words its plugin declares for it (`credential.presentation.v1`): what a person calls it (its name where the plugin states no label), one line that says what to enter, an example (shown where the field is empty and never sent), what the form
 * starts it with, where it stands in the form (from 1: those that state an order come first, the lowest first; 0 is none) and the values it offers, none for a parameter that offers none. A parameter is a setting, never a secret and never several lines.
 */
export type IssuerParameter = {
  readonly name: string;
  readonly required: boolean;
  readonly format: string;
  readonly label: string;
  readonly help: string;
  readonly placeholder: string;
  readonly initial: string;
  readonly order: number;
  readonly choices: readonly EntryChoice[];
};

/** An input of an issuer: the credential of the issuer's plugin it reads, by the name it declares it by, the ids of the types it takes, and what a person calls it (its name where its plugin states no title) and what it is for, in one line or none. */
export type IssuerInput = {
  readonly name: string;
  readonly accepts: readonly string[];
  readonly title: string;
  readonly description: string;
};

/** An issuer a running plugin declares, as the page holds it. `reason` is empty for one the host serves. */
export type IssuerFacts = {
  /** The issuer's identity: its plugin and its id. */
  readonly key: string;
  readonly plugin: string;
  readonly issuer: string;
  /** What a person calls the issuer: the title its plugin declares for it, else its id. */
  readonly title: string;
  /** One line that says what the issuer does, or empty. */
  readonly description: string;
  /** The category and the glyph the plugin declares for it (a category of the SDK's closed list, a name of the kit's glyphs), or empty: how the gallery groups and draws it. */
  readonly category: string;
  readonly icon: string;
  /** The id of the type of credential it makes. */
  readonly produces: string;
  readonly serving: boolean;
  /** Why the host does not serve it: `asks-a-person`, `revokes`, or `unknown` for a word of a newer host; empty when it is served. */
  readonly reason: string;
  readonly parameters: readonly IssuerParameter[];
  readonly inputs: readonly IssuerInput[];
};

/** One thing an issuer offers to make a credential of. */
export type CandidateFacts = {
  readonly key: string;
  readonly label: string;
  readonly provenance: string;
  readonly tier: { readonly scale: string; readonly ordinal: number } | undefined;
  readonly claims: ReadonlyArray<{ readonly kind: string; readonly value: string }>;
};

const MAX_ISSUERS = 64;
const MAX_NAMES = 32;
const MAX_ACCEPTS = 16;
const MAX_CANDIDATES = 200;
const MAX_CLAIMS = 8;

export const issuerKeyOf = (plugin: string, issuer: string): string =>
  JSON.stringify([plugin, issuer]);

const names = <T extends { readonly name: string }>(list: readonly T[]): readonly T[] => {
  const seen = new Set<string>();
  return list.filter((entry) => {
    if (entry.name === '' || seen.has(entry.name)) {
      return false;
    }

    seen.add(entry.name);
    return true;
  });
};

/** The parameters of an issuer in the order a form shows them: those that state an order first, the lowest first, then the others in the order they were declared. */
const inOrder = (list: readonly IssuerParameter[]): readonly IssuerParameter[] => [
  ...list.filter((parameter) => parameter.order > 0).sort((a, b) => a.order - b.order),
  ...list.filter((parameter) => parameter.order === 0),
];

/** The issuers the host listed, in its order, one for each plugin and id, each with its parameters and inputs once by name and the words its plugin declares for them. */
export function issuersOf(wire: readonly WireIssuer[] | null | undefined): readonly IssuerFacts[] {
  const seen = new Set<string>();
  return (wire ?? []).slice(0, MAX_ISSUERS).flatMap((entry): IssuerFacts[] => {
    const plugin = plain(entry.plugin, BOUNDS.plugin);
    const issuer = plain(entry.issuer, BOUNDS.issuer);
    const key = issuerKeyOf(plugin, issuer);
    if (plugin === '' || issuer === '' || seen.has(key)) {
      return [];
    }

    seen.add(key);
    return [
      {
        key,
        plugin,
        issuer,
        title: plain(entry.title, SAY.title) || issuer,
        description: plain(entry.description, SAY.description),
        category: plain(entry.category, BOUNDS.type),
        icon: plain(entry.icon, BOUNDS.type),
        produces: plain(entry.produces, BOUNDS.type),
        serving: entry.serving,
        reason: entry.serving
          ? ''
          : entry.reason === 'asks-a-person' || entry.reason === 'revokes'
            ? entry.reason
            : 'unknown',
        parameters: inOrder(
          names(
            (entry.parameters ?? []).slice(0, MAX_NAMES).map((parameter): IssuerParameter => {
              const name = plain(parameter.name, BOUNDS.slot);
              return {
                name,
                required: parameter.required,
                format: plain(parameter.format, BOUNDS.type),
                label: plain(parameter.label, SAY.label) || name,
                help: plain(parameter.help, SAY.help),
                placeholder: plain(parameter.placeholder, SAY.placeholder),
                initial: exactly(parameter.default, SAY.initial),
                order: countOf(parameter.order),
                choices: choicesOf(parameter.choices),
              };
            }),
          ),
        ),
        inputs: names(
          (entry.inputs ?? []).slice(0, MAX_NAMES).map((input): IssuerInput => {
            const name = plain(input.name, BOUNDS.slot);
            return {
              name,
              accepts: (input.accepts ?? [])
                .slice(0, MAX_ACCEPTS)
                .map((id) => plain(id, BOUNDS.type))
                .filter((id) => id !== ''),
              title: plain(input.title, SAY.title) || name,
              description: plain(input.description, SAY.description),
            };
          }),
        ),
      },
    ];
  });
}

/**
 * The candidates an issuer offered, in the order a person reads them: by the scale of the privilege tier and, within a scale, the lower level first (a tier orders the candidates of one issuer, for display: it is never a grant), a candidate with no tier after
 * those that have one, then by what it is called. A candidate with no key cannot be asked for and is left out, and a key that appears twice is one candidate.
 */
export function candidatesOf(
  wire: readonly WireCandidate[] | null | undefined,
): readonly CandidateFacts[] {
  const seen = new Set<string>();
  return (wire ?? [])
    .slice(0, MAX_CANDIDATES)
    .flatMap((entry): CandidateFacts[] => {
      // What a recipe asks the issuer for, so it is kept as declared: cleaning would change it, and the host would not find it.
      const key = exactly(entry.key, BOUNDS.candidate);
      if (key === '' || seen.has(key)) {
        return [];
      }

      seen.add(key);
      const tier =
        entry.privilegeTier === null || entry.privilegeTier === undefined
          ? undefined
          : {
              scale: plain(entry.privilegeTier.scale, BOUNDS.slot),
              ordinal: countOf(entry.privilegeTier.ordinal),
            };
      return [
        {
          key,
          label: plain(entry.identityLabel, BOUNDS.label) || plain(key, BOUNDS.label),
          provenance: plain(entry.provenance, BOUNDS.label),
          tier,
          claims: (entry.targetClaims ?? [])
            .slice(0, MAX_CLAIMS)
            .map((claim) => ({
              kind: plain(claim.kind, BOUNDS.slot),
              value: plain(claim.value, BOUNDS.label),
            }))
            .filter((claim) => claim.kind !== '' || claim.value !== ''),
        },
      ];
    })
    .sort((a, b) => {
      if (a.tier === undefined || b.tier === undefined) {
        return a.tier === b.tier
          ? compareText(a.label.toLowerCase(), b.label.toLowerCase())
          : a.tier === undefined
            ? 1
            : -1;
      }

      return (
        compareText(a.tier.scale, b.tier.scale) ||
        a.tier.ordinal - b.tier.ordinal ||
        compareText(a.label.toLowerCase(), b.label.toLowerCase()) ||
        compareText(a.key, b.key)
      );
    });
}

/** What a candidate's tier says: a level of the issuer's own scale. It is for order and for reading, never a grant. */
export const tierWords = (tier: { readonly scale: string; readonly ordinal: number }): string =>
  `level ${String(tier.ordinal)} of ${tier.scale}`;

/** A claim as the sheet shows it: its kind, and what the issuer says of it. */
export const claimWords = (claim: { readonly kind: string; readonly value: string }): string =>
  claim.kind === ''
    ? claim.value
    : claim.value === ''
      ? claim.kind
      : `${claim.kind}: ${claim.value}`;

/** The plugins a credential of this issuer may be made for: the ones that have a slot that takes the type the issuer makes. The others are listed with why. */
export function pluginsFor(
  issuer: IssuerFacts,
  offering: ReadonlyArray<{ readonly id: string; readonly name: string }>,
  slotsOf: (plugin: string) => ReadonlyArray<Pick<SlotDeclaration, 'accepts'>>,
): ReadonlyArray<{ readonly id: string; readonly name: string; readonly takes: boolean }> {
  return offering.map((plugin) => ({
    ...plugin,
    takes: slotsFor(slotsOf(plugin.id), issuer.produces).length > 0,
  }));
}

/**
 * The credentials of the issuer's plugin a person may choose for an input: the ones that were ENTERED (a person entered it for that plugin: an issued credential does not fill an input) and that the host can read, of a type the input takes, by name.
 */
export function inputChoices(
  rows: readonly Row[],
  issuerPlugin: string,
  accepts: readonly string[],
): readonly Row[] {
  return rows
    .filter(
      (row) =>
        row.plugin === issuerPlugin &&
        row.form === 'credential' &&
        row.kind === 'stored' &&
        accepts.includes(row.type),
    )
    .sort(
      (a, b) =>
        compareText(a.label.toLowerCase(), b.label.toLowerCase()) ||
        compareText(a.label, b.label) ||
        compareText(a.id, b.id),
    );
}

// ---------------------------------------------------------------------------------------------------------------------------
// What a person typed and chose, and what is wrong with it before anything is sent.

/** The longest the host keeps of a typed parameter's value. */
export const MAX_PARAMETER_BYTES = 2048;
/** The bounds of the longest lease, in seconds, besides 0 for the host's default. */
export const LEASE_MIN = 2;
export const LEASE_MAX = 86_400;

const encoder = new TextEncoder();
const bytesOf = (text: string): number => encoder.encode(text).length;

/** What was chosen and typed for a recipe. The lease is the text of its seconds (a preset's, or what the person typed). */
export type IssuedDraft = {
  readonly plugin: string;
  readonly candidate: string;
  readonly label: string;
  readonly lease: string;
  readonly parameters: ReadonlyMap<string, string>;
  readonly inputs: ReadonlyMap<string, string>;
};

/** What is wrong with a draft, in short "Problem. Fix." lines: for the name, the lease, each parameter and each input by its name. A value is never in a message. */
export type IssuedProblems = {
  readonly label: string | undefined;
  readonly lease: string | undefined;
  readonly parameters: ReadonlyMap<string, string>;
  readonly inputs: ReadonlyMap<string, string>;
};

export const hasIssuedProblems = (problems: IssuedProblems): boolean =>
  problems.label !== undefined ||
  problems.lease !== undefined ||
  problems.parameters.size > 0 ||
  problems.inputs.size > 0;

/** The seconds a text says, when it is a whole number of them: `undefined` for anything else. */
export function secondsOf(text: string): number | undefined {
  const trimmed = text.trim();
  return /^\d{1,9}$/.test(trimmed) ? Number(trimmed) : undefined;
}

/** A lease is 0, for the host's default, or from 2 to 86,400 seconds. */
export function leaseProblem(text: string): string | undefined {
  const seconds = secondsOf(text);
  return seconds !== undefined && (seconds === 0 || (seconds >= LEASE_MIN && seconds <= LEASE_MAX))
    ? undefined
    : ISSUED.problems.seconds;
}

/**
 * Whether the host keeps a typed text as it is: every character is one that Go's `unicode.IsPrint` says is printable (`validIssuerParameter`, `validCredentialLabel`): a letter, a mark, a number, a punctuation mark, a symbol, or the ASCII space. A tab, a line break, any other
 * space (a no-break one, an em space, an ideographic one), a zero-width or other format character (a joiner too), a private-use character and an unassigned one are not, and neither is half of a surrogate pair, which is no well-formed text. The page says no to exactly what the
 * host says no to, so that a person is not sent to the host to learn it, by a parameter's name, for a character that cannot be seen. (Two tables of Unicode are two tables: a character that one has assigned and the other has not is the one difference left, and the host has the last word.)
 */
export const printable = (text: string): boolean => /^[\p{L}\p{M}\p{N}\p{P}\p{S} ]*$/u.test(text);

export function problemsOfIssued(
  issuer: IssuerFacts,
  draft: IssuedDraft,
  choices: (input: string) => readonly Row[],
  maxLabel: number,
): IssuedProblems {
  const parameters = new Map<string, string>();
  for (const parameter of issuer.parameters) {
    // What was typed is what is sent: the host keeps a value as it is (a space at its end is a character of it), so nothing is trimmed here, and only an empty value is no value.
    const value = draft.parameters.get(parameter.name) ?? '';
    if (value === '') {
      if (parameter.required) {
        parameters.set(parameter.name, ISSUED.problems.value);
      }
    } else if (bytesOf(value) > MAX_PARAMETER_BYTES) {
      parameters.set(
        parameter.name,
        `Too long. Use ${String(MAX_PARAMETER_BYTES)} bytes or fewer.`,
      );
    } else if (!printable(value)) {
      parameters.set(parameter.name, ISSUED.problems.line);
    }
  }

  const inputs = new Map<string, string>();
  for (const input of issuer.inputs) {
    const chosen = draft.inputs.get(input.name) ?? '';
    if (chosen === '' || !choices(input.name).some((row) => row.id === chosen)) {
      inputs.set(input.name, ISSUED.problems.input);
    }
  }

  return {
    label: labelProblem(draft.label, maxLabel),
    lease: leaseProblem(draft.lease),
    parameters,
    inputs,
  };
}

/** A name is trimmed as the entry form trims it (it is a name, not a value an issuer reads), and what is checked is what is sent. */
export function labelProblem(text: string, maxLabel: number): string | undefined {
  const label = text.trim();
  return label === ''
    ? ISSUED.problems.name
    : bytesOf(label) > maxLabel
      ? `Too long. Use ${String(maxLabel)} bytes or fewer.`
      : !printable(label)
        ? ISSUED.problems.line
        : undefined;
}

/** What is sent to the host for a draft that has no problem: the issuer, the candidate and the cap, the values that were given exactly as they were typed (an optional parameter nobody gave is not sent: the host refuses an empty one), the credentials for the inputs, and the name. */
export function requestOf(issuer: IssuerFacts, draft: IssuedDraft): WireIssuedRequest {
  const issuerParameters: Record<string, string> = {};
  for (const parameter of issuer.parameters) {
    const value = draft.parameters.get(parameter.name) ?? '';
    if (value !== '') {
      issuerParameters[parameter.name] = value;
    }
  }

  const inputs: Record<string, string> = {};
  for (const input of issuer.inputs) {
    inputs[input.name] = draft.inputs.get(input.name) ?? '';
  }

  return {
    issuerPlugin: issuer.plugin,
    issuer: issuer.issuer,
    parameters: { candidate: draft.candidate, maxLeaseSeconds: secondsOf(draft.lease) ?? 0 },
    issuerParameters,
    inputs,
    label: draft.label.trim(),
  };
}

// ---------------------------------------------------------------------------------------------------------------------------
// How it ended, in the words of the window's short confirmation.

/** What the window says when the host kept the recipe: nothing is issued yet. */
export const createdOutcome = (): ChangeOutcome => ({
  severity: 'success',
  ...ISSUED.outcome.created,
});

/** What the window says of asking the issuer again: the host says whether it had stopped asking. Where it asked, it is under way: the lease is the issuer's to answer. */
export const askedOutcome = (reset: boolean): ChangeOutcome => ({
  severity: 'info',
  ...(reset ? ISSUED.outcome.asked : ISSUED.outcome.notStopped),
});

/** What the window says when the host refused to ask again, with its own sentence. There is no sheet to say it in. */
export const refusedAskOutcome = (text: string): ChangeOutcome => ({
  severity: 'error',
  title: ISSUED.outcome.refused.again,
  line: text,
});
