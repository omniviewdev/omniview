import pages from '../../../../.changes/pages.json';
import type { Opener } from '../../../shell/whats-new/parts';
import { allHostPages, openHostPage, type HostPageProps } from '../../../shell/hostPages';

/** Answers what opens the page a change names (`open`), or nothing where this window does not have it. */
export function openerOf({
  tabs,
  openSettings,
}: Pick<HostPageProps, 'tabs' | 'openSettings'>): Opener {
  const targets: Readonly<Record<string, string>> = pages;
  return (name) => {
    const target = Object.hasOwn(targets, name) ? targets[name] : undefined;
    if (target?.startsWith('/settings') === true) {
      return openSettings === undefined
        ? undefined
        : () => {
            openSettings(target);
          };
    }

    const page = allHostPages().find(
      ({ id, unavailable }) => id === target && unavailable?.() === undefined,
    );
    return page === undefined
      ? undefined
      : () => {
          openHostPage(tabs, page, 'whats-new', 'new');
        };
  };
}
