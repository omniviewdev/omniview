import type {
  MenuItem,
  PageHeaderCommand,
  PageHeaderCommands,
  PageHeaderMenuItem,
} from '@omniviewdev/kit';
import { useCallback, useMemo } from 'react';
import { useNotices } from '../../../shell';
import { failureNotice } from '../notices/notices';

// A failed action of a PAGE is the one real source of the toast layer (O1b-1; ch16 S75, S77, S85): the commands of a page's header are the plugin's callbacks (`onSelect`, typed as returning nothing, and a plugin's
// handler is `async`), and what happens when one fails is the host's to say, because the plugin's own handler has no place to say it: a throw in an event handler ends at the window's error report, and a rejected
// promise at an unhandled rejection. So the host wraps each command where it draws the header. A throw, or a rejection, is the plugin's failure notice (`notices.ts`: the host's `apperror` as a toast), with a way to ask
// again that runs the same command by the same path, so a second failure is a count on the one toast. A command that works is called through untouched. The Refresh of the header is the page's own and fails into the
// page's own words (a stale view with a Retry): it is not wrapped, and a passive refresh failure is never a toast (S85).

/** What the host is told when a command failed: the error, a way to run the same command again, and what the command is called. */
export type CommandFailure = (
  error: unknown,
  retry: () => void,
  command: { readonly id: string; readonly label: string },
) => void;

// The contract types `onSelect` as returning nothing, and a plugin's handler may return a promise anyway: what it answers is read as unknown.
type Guardable = { readonly id: string; readonly label: string; readonly onSelect: () => unknown };
type ProtectCommand = <TCommand extends Guardable>(command: TCommand) => TCommand;
/** Capture the origin at invocation, then check it again for any Retry. Undefined refuses the invocation. */
type CaptureCommand = () => (() => boolean) | undefined;

const isThenable = (value: unknown): value is PromiseLike<unknown> =>
  typeof value === 'object' &&
  value !== null &&
  'then' in value &&
  typeof value.then === 'function';

function commandRunner(
  command: Guardable,
  failed: CommandFailure,
  current?: () => boolean,
): () => void {
  const run = (): void => {
    if (current?.() === false) {
      return;
    }

    const fail = (error: unknown): void => {
      try {
        failed(error, run, { id: command.id, label: command.label });
      } catch (problem) {
        // The report of a failure is not worth the page: a window that cannot tell the person still has its page.
        console.error('[page] the report of a failed command failed', problem);
      }
    };

    try {
      const answer: unknown = command.onSelect();
      if (isThenable(answer)) {
        answer.then(undefined, fail);
      }
    } catch (error) {
      fail(error);
    }
  };

  return run;
}

function guard<TCommand extends Guardable>(
  command: TCommand,
  failed: CommandFailure,
  capture: CaptureCommand | undefined,
): TCommand {
  const onSelect =
    capture === undefined
      ? commandRunner(command, failed)
      : () => {
          const current = capture();
          if (current !== undefined) {
            commandRunner(command, failed, current)();
          }
        };

  return { ...command, onSelect };
}

/** The items of a menu with the action of each target guarded, in groups and submenus at any depth: what a person chooses in a command's menu is the plugin's callback like the command's own. A checkbox or a radio group holds a value, not a command: it is left as it is. */
function guardItems(items: readonly MenuItem[], protect: ProtectCommand): readonly MenuItem[] {
  return items.map((item) => {
    switch (item.kind) {
      case 'action':
        return protect(item);
      case 'group':
      case 'submenu':
        return { ...item, items: guardItems(item.items, protect) };
      case 'checkbox':
      case 'radio':
      case 'separator':
        return item;
    }
  });
}

/** A command with its `onSelect` guarded and, when it has targets, the action of each of them. */
function guardCommand(command: PageHeaderCommand, protect: ProtectCommand): PageHeaderCommand {
  const guarded = protect(command);
  return command.menu === undefined
    ? guarded
    : { ...guarded, menu: guardItems(command.menu, protect) };
}

/** An entry of the overflow menu: the entry that runs is guarded, and the one that opens a submenu has no callback of its own, so its items are. */
function guardEntry(entry: PageHeaderMenuItem, protect: ProtectCommand): PageHeaderMenuItem {
  return entry.items === undefined
    ? protect(entry)
    : { ...entry, items: guardItems(entry.items, protect) };
}

/** The commands of a header with every callback a person can press guarded: the `onSelect` of the primary, the secondary ones, the danger one and the overflow menu, and the action of each target in a command's menu or a submenu entry. Nothing in, nothing out. */
export function guardCommands(
  commands: Omit<PageHeaderCommands, 'utility'> | undefined,
  failed: CommandFailure,
  capture?: CaptureCommand,
): Omit<PageHeaderCommands, 'utility'> | undefined {
  if (commands === undefined) {
    return undefined;
  }

  const protect: ProtectCommand = (command) => guard(command, failed, capture);
  return {
    ...commands,
    ...(commands.primary === undefined ? {} : { primary: guardCommand(commands.primary, protect) }),
    ...(commands.secondary === undefined
      ? {}
      : { secondary: commands.secondary.map((command) => guardCommand(command, protect)) }),
    ...(commands.danger === undefined ? {} : { danger: guardCommand(commands.danger, protect) }),
    ...(commands.menu === undefined
      ? {}
      : { menu: commands.menu.map((entry) => guardEntry(entry, protect)) }),
  };
}

/** What a plugin's failed command becomes in this window: its failure notice, with the way to ask again. */
function usePageFailures(plugin: string) {
  const { store } = useNotices();
  return useCallback(
    (error: unknown, retry: (() => void) | undefined) => {
      failureNotice(store, plugin, error, retry);
    },
    [store, plugin],
  );
}

let nextSelectionRun = 0;

/** Selection commands rerun through their current selection and visit guards, if those still hold. */
export function useRunPageCommand(plugin: string) {
  const { store } = useNotices();
  return useCallback(
    (command: Guardable, canRetry: () => boolean) => {
      const group = `selection-command:${++nextSelectionRun}`;
      commandRunner(command, (error, retry) => {
        if (!canRetry()) {
          failureNotice(store, plugin, error, undefined, `${group}:retired`);
          return;
        }

        failureNotice(
          store,
          plugin,
          error,
          () => {
            if (!canRetry()) {
              const detail = 'The selection is no longer current. Select the rows again.';
              throw Object.assign(new Error(detail), {
                type: 'omniview:selection/changed',
                title: 'Selection changed',
                status: 409,
                detail,
              });
            }

            retry();
          },
          group,
        );
      })();
    },
    [store, plugin],
  );
}

/** Guard only the commands; copying the whole view could invoke getters in an unrelated extension outlet. */
export function useGuardedHeader(
  commands: Omit<PageHeaderCommands, 'utility'> | undefined,
  plugin: string,
  capture?: CaptureCommand,
) {
  const failed = usePageFailures(plugin);
  return useMemo(() => guardCommands(commands, failed, capture), [commands, failed, capture]);
}
