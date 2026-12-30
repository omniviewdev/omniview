import type { ModifierEvent } from '../core/tabs';

// Where a row of Problems or Operations goes (ch16 S121: "Open {target}"): the thing the row is about. The tools know no address grammar and no tab disposition: the host opens a subject, by the open model's rules.

/**
 * What a row is about: a plugin (its own page says what happened and offers the Retry), one connection of a plugin (chosen the way Home and the picker choose one: started first, then opened), a page of the host itself, by its id (the page that says
 * what the row's source knows more of: the Dev plugins page for a build that failed), or one resource of a connection (its plugin's page of it).
 */
export type Subject =
  | { readonly kind: 'plugin'; readonly plugin: string }
  | { readonly kind: 'connection'; readonly plugin: string; readonly connection: string }
  | {
      readonly kind: 'host';
      readonly page: string;
      readonly params?: Readonly<Record<string, string>> | undefined;
    }
  | {
      readonly kind: 'resource';
      readonly plugin: string;
      readonly connection: string;
      readonly address: {
        readonly provider: string;
        readonly type: string;
        readonly id: string;
        readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
      };
    };

/** Opens a subject. `event` is the click or the key that chose it: its modifiers pick the disposition (smart open, a background tab, a new tab); `undefined` is the plain one. */
export type OpenSubject = (subject: Subject, event: ModifierEvent | undefined) => void;
