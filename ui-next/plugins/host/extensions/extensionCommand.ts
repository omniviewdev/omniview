import type { NoticesStore } from '../../../shell';
import { line } from '../../../shell/core/notices/text';
import type { ExtensionAuthority, ExtensionBinding, ExtensionDemand } from './extensionAuthority';
import { tell } from './extensionDiagnostics';

// A command is a contributor's code that runs because a person chose a menu item. When the offer requires it, the native broker must approve the choice before the host loads contributor code. The command runs with the facts of the point and the few things the host offers
// (`CommandContextV1`), gives up after a deadline, and tells what came of it. Until the run STARTS (the person answered, the surface verified what it must) it depends on the choice: its contributor, its offer, the facts it asked for and the page it was chosen in must stand, or nothing runs
// and nothing is said. From then on it depends on none of that, and four things stop it (`ExtensionAuthority.beginRun`): its contributor's load ending, its offer being turned off, the window's connection to the host being lost, and the deadline, which alone is told.
// What a command asks of its own plugin's backend it asks through its copy of the runtime (`extensionRuntime.ts`); the owner's page, credentials and connection are not here. What runs a command is `extensionCommandRun.ts`, loaded with the first one chosen.

/** What the window offers a command beyond the facts: the name of the plugin it is from, and a page of that plugin to open. */
export type CommandHost = {
  readonly name: (contributor: string) => string;
  /** Opens a page of the contributor in a new tab, read in `connection` when it names one. False when the contributor has no such page. */
  readonly openPage: (
    contributor: string,
    page: string,
    params: Readonly<Record<string, string>>,
    connection: string | undefined,
  ) => boolean;
  /** Whether a toast of this window tells of a run of the contributor that began since `since` and failed (`activity/notice`). Absent: it tells of none. */
  readonly tells?: ((contributor: string, since: number) => Promise<boolean>) | undefined;
};

export const contributorOf = (binding: ExtensionBinding): string =>
  binding.offer.slice(0, binding.offer.indexOf('/'));

/**
 * What a run is recorded under in the window's record of what runs: the offer at its point, the contributor's load, and what it was chosen for. A menu says its subject, its connection and the scope key of its row or page. An item of a bar is chosen for the host alone and has
 * none of the rest, so it runs once at a time in the window, whatever tab the person is in.
 */
export function commandKey(
  binding: ExtensionBinding,
  chosenFor: {
    readonly subject: string;
    readonly connection?: string | undefined;
    readonly scopeKey?: string | undefined;
  },
): string {
  return JSON.stringify([
    binding.point,
    binding.offer,
    binding.contributorGeneration,
    chosenFor.subject,
    chosenFor.connection ?? null,
    chosenFor.scopeKey ?? null,
  ]);
}

/** The items currently busy in this window, including commands waiting for native consent. */
export type ExtensionCommands = {
  /** Whether the item runs now. A key names the item and what it was chosen for (`extensionMenu.ts`). */
  readonly running: (key: string) => boolean;
  /** Marks the item as running and answers the function that ends it; nothing when it runs already. */
  readonly begin: (key: string) => (() => void) | undefined;
  /** Called after each change of what runs. Answers the stop. */
  readonly subscribe: (listener: () => void) => () => void;
};

function createExtensionCommands(): ExtensionCommands {
  const running = new Set<string>();
  const runs = new Set<() => void>();

  return {
    running: (key) => running.has(key),
    begin: (key) => {
      if (running.has(key)) {
        return undefined;
      }

      running.add(key);
      tell(runs);
      let ended = false;
      return () => {
        if (!ended) {
          ended = true;
          running.delete(key);
          tell(runs);
        }
      };
    },
    subscribe: (listener) => {
      runs.add(listener);
      return () => {
        runs.delete(listener);
      };
    },
  };
}

const windows = new WeakMap<ExtensionAuthority, ExtensionCommands>();

/** The commands of the window that an authority belongs to: one record for every menu of it, made when it is first asked for. A contribution is given neither the authority nor this. */
export function commandsOf(authority: ExtensionAuthority): ExtensionCommands {
  let commands = windows.get(authority);
  if (!commands) {
    windows.set(authority, (commands = createExtensionCommands()));
  }

  return commands;
}

/** What the menu helper tells a surface of a command that was chosen: how to end the item's busy state, and what it was chosen for, in the words a person reads (the owner's name for the row, the title of the page, a terminal's title), or nothing when nobody has such words. Never a key. */
export type CommandChosen = { readonly release: () => void; readonly about: string | undefined };

/** What a surface hands over with the choice of a command. */
export type CommandChoice = CommandChosen & {
  readonly authority: ExtensionAuthority;
  readonly notices: NoticesStore;
  readonly host: CommandHost;
  /** Whether the surface the item was chosen in still stands: asked until the command starts, and not after. */
  readonly current: () => boolean;
  /** Asked before the code is given the facts: a surface that must check them first says whether they may be given. */
  readonly authorize?: () => Promise<boolean>;
};

/** What a title of a notice holds at most (`LIMITS.title` of the notices model), and what joins the item to what it was chosen for. */
const TITLE = 80;
const JOIN = ' · ';
/** What the subject keeps of a title when the item and the subject do not both fit: a name of that many characters is whole. The item is cut to the rest. */
const SUBJECT_KEPT = 40;

/**
 * The title of the notice that tells what a chosen item came to: the item, and what it was chosen for when the surface has words for it (`<item> · <subject>`), in at most 80 characters. When the two do not fit it is the item that is cut, and the subject keeps its words (up to 40
 * characters, and what the item leaves unused when that is more), so that the same item chosen for two things is two notices, not one that repeats, however long its label is.
 */
export function noticeTitle(label: string, about: string | undefined): string {
  const item = line(label, TITLE);
  const subject = line(about, TITLE);
  if (subject === '') {
    return item;
  }

  const room = TITLE - JOIN.length;
  const kept = line(subject, Math.max(room - item.length, SUBJECT_KEPT));
  return `${line(item, room - kept.length)}${JOIN}${kept}`;
}

/** Carries out a chosen command (`carryOutCommand`), whose code is loaded with the first one. A choice whose code cannot be loaded is told to the person and ends, as a run does. */
export function runChosen(choice: CommandChoice, demand: ExtensionDemand): void {
  void import('./extensionCommandRun').then(
    async ({ carryOutCommand }) => carryOutCommand(choice, demand),
    (error: unknown) => {
      console.error('[extensions] a command could not be carried out', error);
      choice.notices
        .forSource(contributorOf(demand.binding))
        .notify({
          title: noticeTitle(demand.binding.declaration.label, choice.about),
          detail: 'It did not load.',
          severity: 'error',
          initiator: 'user',
        });
      choice.release();
      choice.authority.endDemand(demand);
    },
  );
}
