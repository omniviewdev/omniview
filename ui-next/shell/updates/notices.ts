import type { NoticesStore } from '../../shell';
import type { NoticeInput, NoticesState } from '../core/notices/types';
import type { Updates } from './store';

// What the window's notices say of updates: one for each version and phase, and one for each set of plugin updates. A phase the person watches in the open dialog, and one a restored record already said, raises none.

type Notices = Pick<NoticesStore, 'notify' | 'remove' | 'getSnapshot'>;

const titles = {
  available: (version: string) => `Omniview ${version} is available`,
  ready: (version: string) => `Omniview ${version} is ready to install`,
};

const VIEW_UPDATES = 'View updates';
type Posted = NoticesState['recent'][number];

// The records this feature posts, by what it writes on them: the app's titles, and for plugins a title of availability over its own action.
const isAppRecord = (record: Posted): boolean => /^Omniview \S+ is (available|ready to install)$/u.test(record.name);
const isPluginRecord = (record: Posted): boolean => /(is|are) available$/u.test(record.name) && record.actions.some((action) => action.label === VIEW_UPDATES);
const isAppliedRecord = (record: Posted): boolean => /plugins? (was|were) updated$/u.test(record.name) && record.actions.some((action) => action.label === VIEW_UPDATES);

/** Watches `updates` and posts to `notices`; answers what ends the watch. */
export function watchUpdateNotices(updates: Updates, notices: Notices): () => void {
  const told = new Set<string>();
  const toldPlugins = new Set<string>();
  let toldApplied = false;
  let swept = false;
  // What this watch posted: every other record of the feature was restored, and its buttons are dead.
  const mine = new Set<string>();

  const remove = (matches: (record: Posted) => boolean): void => {
    const { active, recent } = notices.getSnapshot();
    for (const record of [...active, ...recent]) {
      if (matches(record)) {
        notices.remove(record.id);
      }
    }
  };

  const post = (title: string, actions: NonNullable<NoticeInput['actions']>): void => {
    mine.add(notices.notify({ title, severity: 'info', initiator: 'system', actions }).id);
  };

  const sweep = (): void => {
    if (swept || updates.getSnapshot().status === undefined) {
      return;
    }

    swept = true;
    remove((record) => !mine.has(record.id) && (isAppRecord(record) || isPluginRecord(record) || isAppliedRecord(record)));
  };

  const app = (): void => {
    const { status, open } = updates.getSnapshot();
    // A check under way says nothing yet of what there is.
    if (status === undefined || status.state === 'checking') {
      return;
    }

    const version = status.availableVersion;
    const phase = version === '' ? undefined
      : status.state === 'ready' ? 'ready'
        : status.state === 'available' && (status.installProblem !== '' || status.mode === 'check_only' || status.mode === 'manual') ? 'available' : undefined;
    const title = phase === undefined ? undefined : titles[phase](version);
    // What was said of another version or phase no longer holds, and its buttons would do something else.
    remove((record) => isAppRecord(record) && record.name !== title);
    if (title === undefined || told.has(title)) {
      return;
    }

    told.add(title);
    if (open) {
      remove(isAppRecord);
      return;
    }

    post(title, phase === 'available'
      ? [{ id: 'view', label: 'View update', primary: true, run: () => {
        updates.request();
      } }]
      : [{ id: 'restart', label: 'Restart to update', primary: true, run: () => {
        updates.request({ restart: true });
      } }, { id: 'new', label: 'See what’s new', run: () => {
        updates.request();
      } }]);
  };

  const view = [{ id: 'view', label: VIEW_UPDATES, primary: true, run: () => {
    updates.request();
  } }];

  const plugins = (): void => {
    const { plugins: { available, applied }, open } = updates.getSnapshot();
    if (available.length === 0) {
      remove(isPluginRecord);
    }

    const fresh = available.filter((item) => !toldPlugins.has(`${item.pluginID}@${item.version}`));
    if (fresh.length > 0) {
      for (const item of fresh) {
        toldPlugins.add(`${item.pluginID}@${item.version}`);
      }

      const [first] = available;
      const title = available.length === 1 && first !== undefined ? `${first.name} ${first.version} is available` : `${available.length} plugin updates are available`;
      if (!open) {
        remove(isPluginRecord);
        post(title, view);
      }
    }

    if (!toldApplied && applied.length > 0) {
      toldApplied = true;
      const title = applied.length === 1 ? '1 plugin was updated' : `${applied.length} plugins were updated`;
      if (!open) {
        post(title, view);
      }
    }
  };

  let seen = updates.getSnapshot();
  const evaluate = (): void => {
    sweep();
    app();
    plugins();
  };

  evaluate();
  return updates.subscribe(() => {
    const now = updates.getSnapshot();
    const changed = now.status !== seen.status || now.plugins !== seen.plugins || now.open !== seen.open;
    seen = now;
    if (changed) {
      evaluate();
    }
  });
}
