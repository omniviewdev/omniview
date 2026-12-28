import type { Declared } from './entry';
import { issuerKeyOf, type IssuerFacts } from './issuers';
import { typeTitle } from './titles';

// What a person reads of the types, slots, issuers and inputs the page names: the words a plugin declares for them first (`credential.presentation.v1`, read once for the window: `GetCredentialDeclarations` and `ListCredentialIssuers`), the page's own after (`titles.ts`:
// its table for the host's types, any other id read as words), and the id or the name last. A title is only ever drawn: the id and the name are what the host is asked by, and are kept wherever they are matched. Pure: a plain value of what was read.

/** What a type, a slot, an issuer and an input are called to a person. Each answers its words whether or not the plugin declared any. */
export type Presentation = {
  /** A type's title: the one a plugin declares (the SDK's for the host's own types, the plugin's for its own), else the page's word for it. */
  readonly typeTitle: (type: string) => string;
  /** A plugin's slot: its declared title, else its name. */
  readonly slotTitle: (plugin: string, slot: string) => string;
  /** An issuer of a plugin: its declared title, else its id. */
  readonly issuerTitle: (plugin: string, issuer: string) => string;
  /** An input of an issuer: its declared title, else its name. */
  readonly inputTitle: (plugin: string, issuer: string, input: string) => string;
};

/** The page's own words, for a page that has read nothing: the types by `titles.ts`, the others by their names. */
export const NO_WORDS: Presentation = {
  typeTitle,
  slotTitle: (_plugin, slot) => slot,
  issuerTitle: (_plugin, issuer) => issuer,
  inputTitle: (_plugin, _issuer, input) => input,
};

/**
 * The words of what was read: the declarations of each plugin, by its id, and the issuers the plugins declare. A type is titled once for all plugins (a type of a plugin's own is named under its owner and a canonical one is the SDK's, so the same id reads the same wherever it is
 * declared); a slot is its plugin's, and an issuer and its inputs are the issuer's. What was not read, or that its plugin states no title for, is the page's own.
 */
export function presentationOf(
  declared: ReadonlyMap<string, Declared>,
  issuers: readonly IssuerFacts[],
): Presentation {
  const types = new Map<string, string>();
  const slots = new Map<string, string>();
  for (const [plugin, entry] of declared) {
    for (const type of entry.types) {
      if (!types.has(type.id)) {
        types.set(type.id, type.word);
      }
    }

    for (const slot of entry.slots) {
      slots.set(JSON.stringify([plugin, slot.name]), slot.title);
    }
  }

  const titles = new Map<string, string>();
  const inputs = new Map<string, string>();
  for (const issuer of issuers) {
    titles.set(issuer.key, issuer.title);
    for (const input of issuer.inputs) {
      inputs.set(JSON.stringify([issuer.key, input.name]), input.title);
    }
  }

  return {
    typeTitle: (type) => types.get(type) ?? typeTitle(type),
    slotTitle: (plugin, slot) => slots.get(JSON.stringify([plugin, slot])) ?? slot,
    issuerTitle: (plugin, issuer) => titles.get(issuerKeyOf(plugin, issuer)) ?? issuer,
    inputTitle: (plugin, issuer, input) =>
      inputs.get(JSON.stringify([issuerKeyOf(plugin, issuer), input])) ?? input,
  };
}
