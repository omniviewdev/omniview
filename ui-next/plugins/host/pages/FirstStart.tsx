import { EmptyState, ErrorBody, PageHeader, ViewFrame } from '@omniviewdev/kit';
import { useContext, useSyncExternalStore, type ReactNode } from 'react';
import { useReportSettled } from '../../../shell';
import { UpdatesContext } from '../../../shell/updates/context';
import type { Updates } from '../../../shell/updates/store';
import { NO_PLUGIN_UPDATES } from '../../../shell/updates/types';
import type { LoadFailure } from '../../loader/failure';

// The two states a person can meet on a first start that lead somewhere: no plugin yet, and a plugin built for another Omniview. A chunk of their own: most windows show neither.

type Outdated = { readonly id: string; readonly name: string; readonly failure: LoadFailure };

export type FirstStartProps = {
  /** What stands where this window has nothing to lead to. */
  readonly fallback: ReactNode;
} & (
  | { readonly onBrowse: () => void; readonly outdated?: undefined }
  | { readonly outdated: Outdated }
);

export default function FirstStart(props: FirstStartProps): ReactNode {
  const updates = useContext(UpdatesContext)?.updates;
  if (props.outdated !== undefined) {
    return updates === undefined ? (
      props.fallback
    ) : (
      <OutdatedPlugin {...props.outdated} updates={updates} />
    );
  }

  return (
    <StatePage title="Plugins">
      <EmptyState
        icon="puzzle"
        title="Add a plugin"
        action={{ label: 'Browse plugins', onSelect: props.onBrowse }}
      />
    </StatePage>
  );
}

/** A state whose one command leads somewhere else, which a list page has no place for: the title over the kit's state with its button. */
function StatePage({ title, children }: { readonly title: string; readonly children: ReactNode }) {
  return (
    <ViewFrame label={`${title} content`} header={<PageHeader title={title} />}>
      {children}
    </ViewFrame>
  );
}

/** What happened, what to do, and the way to the update (`shell/updates`). A toast that told of the update goes; this page stays. */
function OutdatedPlugin({ id, name, failure, updates }: Outdated & { readonly updates: Updates }) {
  useReportSettled(true);
  const { plugins } = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  const waitsFor = failure.incompatibility?.waitsFor;
  const concerns = ({ pluginID }: { readonly pluginID: string }) =>
    pluginID === id || pluginID === waitsFor;
  const known = plugins.available.some(concerns);
  // The other two sentences say what to update already.
  const told = failure.kind === 'incompatible' || waitsFor !== undefined;
  let next = told ? '' : known ? ' Update the plugin to use it.' : ' Check for updates to use it.';
  // The updates were read and hold none for it. A lookup that failed says nothing of what there is.
  if (!known && plugins !== NO_PLUGIN_UPDATES) {
    next = plugins.failed.some(concerns)
      ? ' Omniview could not check for an update.'
      : ' No update for it is available yet.';
  }

  return (
    <StatePage title={name}>
      <ErrorBody
        title={`Couldn't load ${name}`}
        message={`${failure.message}${next}`}
        action={{
          label: known ? 'View updates' : 'Check for updates',
          onSelect: () => {
            updates.request({ check: !known });
          },
        }}
      />
    </StatePage>
  );
}
