import { Button } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import {
  recommendedRelease,
  registryInstallation,
  releaseChangeBlocked,
  releaseVerb,
  type Release,
  type ReleaseHistory,
} from './core/catalog';
import type { PluginsModel, RowView } from './core/model';
import type { State } from './core/types';
import type { Published } from './Detail';
import styles from './Detail.module.css';
import { useRow } from './hooks';
import { useRecommendation } from './registry';
import { StatusLane } from './StatusLane';

// The status lane of a plugin that needs an update, with what can be done about it. A plugin that waits for another says whom for and offers that one's update; where no update is offered, the sentence says why, so
// that no button is looked for. It is a chunk of its own: most windows never draw it.

const UNREAD = 'The registry could not be read.';

type Answer = { readonly isError: boolean; readonly data: ReleaseHistory | undefined };

/** Why no update is offered, or undefined while that is not known yet. `subject`, `release` and `versions` are how the sentence names the plugin and its list of releases. */
function noUpdate(
  published: Published,
  row: RowView,
  offered: Release | undefined,
  answer: Answer,
  subject: string,
  release: string,
  versions: string,
): string | undefined {
  if (offered !== undefined) {
    return undefined;
  }

  const { client, catalog } = published;
  if (registryInstallation(row, client.registry) === undefined) {
    return releaseChangeBlocked(row, client.registry);
  }

  if (catalog.fetchedAt === 0) {
    return catalog.failed ? UNREAD : undefined;
  }

  if (!catalog.entries.has(row.id)) {
    return `The registry does not list ${subject}.`;
  }

  if (answer.isError) {
    return UNREAD;
  }

  if (answer.data === undefined) {
    return undefined;
  }

  // Of an older format: every release behind it is older still.
  const newest = answer.data.versions[0];
  if (newest?.no_version_yet !== undefined) {
    return `${newest.no_version_yet}.`;
  }

  // With more releases behind the first page and none to recommend on it, the answer does not say that there is none newer.
  if (answer.data.more === true && recommendedRelease(answer.data) === undefined) {
    return `Look for a newer release in ${versions}.`;
  }

  // The newest release cannot run here either: its reason says which is needed.
  return newest !== undefined && !newest.compatible && newest.compatibility_reason !== ''
    ? newest.compatibility_reason
    : `The registry has no newer release of ${release} yet.`;
}

export default function OutdatedLane({
  health,
  state,
  model,
  published,
  registryMissing,
  update,
  recommendation,
  working,
  ownerWorking,
  releaseBusy,
  failure,
  notes,
  actions,
}: {
  /** The row of the installed package, which needs an update. */
  readonly health: RowView;
  /** What the lane says of it before the registry is asked: a plugin that waits is said with the other's name. */
  readonly state: State;
  readonly model: PluginsModel;
  readonly published: Published | undefined;
  /** The registry that the installed package came from is not configured any more. */
  readonly registryMissing: boolean;
  /** The update of this plugin that the registry offers, and the registry's answer about it. */
  readonly update: Release | undefined;
  readonly recommendation: Answer;
  readonly working: string | undefined;
  readonly ownerWorking: string | undefined;
  /** Why no release can be changed now. */
  readonly releaseBusy: string | undefined;
  /** What the page says of a release change that failed, in place of the lane. */
  readonly failure: ReactNode;
  readonly notes: { readonly label: string; readonly show: () => void } | undefined;
  /** The ways on of a plugin that does not fit, inside the lane. */
  readonly actions?: ReactNode;
  /** What the pane draws in this lane's place when this chunk cannot be loaded (Detail). */
  readonly plain: ReactNode;
}) {
  const { waitsFor } = health.state;
  const owner = useRow(model, waitsFor ?? '');
  const ownerRecommendation = useRecommendation(
    owner === undefined ? undefined : published?.client,
    waitsFor ?? '',
    owner?.plugin.releaseChannel ?? '',
  );
  const ownerName = owner?.plugin.name ?? waitsFor ?? '';
  const ownerPackage = registryInstallation(owner, published?.client.registry)?.plugin;
  const ownerRelease = recommendedRelease(ownerRecommendation.data);
  const ownerUpdate =
    ownerRelease !== undefined &&
    ownerPackage !== undefined &&
    releaseVerb(ownerPackage, ownerRelease) === 'Update'
      ? ownerRelease
      : undefined;
  const waits = waitsFor !== undefined;
  // While a release is being changed the versions on screen are on their way, and the registry has nothing to say of them yet.
  const reason = registryMissing
    ? 'The registry this plugin came from is not set up here.'
    : published === undefined || working !== undefined || ownerWorking !== undefined
      ? undefined
      : waits
        ? owner === undefined
          ? undefined
          : noUpdate(
              published,
              owner,
              ownerUpdate,
              ownerRecommendation,
              ownerName,
              ownerName,
              `the versions of ${ownerName}`,
            )
        : noUpdate(published, health, update, recommendation, 'this plugin', 'it', 'Versions');

  return (
    <>
      {ownerUpdate === undefined && ownerWorking === undefined ? null : (
        <div className={styles.offerLane} data-pl-part="owner-update">
          <Button
            size="row"
            icon="download"
            busy={ownerWorking !== undefined}
            disabledReason={
              ownerWorking !== undefined
                ? undefined
                : (releaseBusy ?? releaseChangeBlocked(owner, published?.client.registry))
            }
            onClick={() => {
              if (ownerUpdate !== undefined) {
                published?.onChoose(
                  ownerUpdate,
                  ownerRecommendation.data?.effectiveChannel ?? '',
                  true,
                  waitsFor,
                );
              }
            }}
          >
            {ownerWorking === undefined ? `Update ${ownerName}` : `${ownerName}: ${ownerWorking}`}
          </Button>
        </div>
      )}
      {reason !== UNREAD ? null : (
        <div className={styles.offerLane} data-pl-part="registry-reread">
          <Button size="row" icon="refresh" onClick={published?.catalog.refresh}>
            Check the registry again
          </Button>
        </div>
      )}
      {failure ?? (
        <StatusLane
          state={
            reason === undefined ? state : { ...state, sentence: `${state.sentence} ${reason}` }
          }
          working={health.op !== null || working !== undefined}
          update={notes}
          actions={actions}
        />
      )}
    </>
  );
}
