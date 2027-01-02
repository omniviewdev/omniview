import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';

type Commands = ListPageViewV1<never>['commands'];

/** A list page's commands: those of its hook (`ListPageViewV1.commands`) in place of the definition's, member by member. A member the hook names wins, also when it names it as `undefined`. */
export function pageCommands(declared: Commands, now: Commands): Commands {
  return typeof now === 'object' && now !== null ? { ...declared, ...now } : declared;
}
