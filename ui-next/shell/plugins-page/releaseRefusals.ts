import type { AppError } from '@omniviewdev/runtime/ui/v2';
import type { ReleaseFailure } from './Detail';

// What the window says of the host's refusals of a release change, by the error's class. A rejected review or an uncertain commit needs an explicit decision, never a blind retry.
export const RELEASE_REFUSALS: Readonly<Record<string, ReleaseFailure>> = {
  'omniview:plugin/committed-cleanup-pending': {
    title: 'Release applied; cleanup pending',
    detail: 'The host installed the selected release. Installation cleanup remains.',
  },
  'omniview:plugin/commit-uncertain': {
    title: 'Release change needs recovery',
    detail:
      'The host could not confirm which release became active. Check the current version after recovery.',
  },
  'omniview:plugin/selection-changed': {
    title: 'The registry or plugin changed',
    detail: 'Refresh and review the current release before trying again.',
  },
  'omniview:plugin/verification-failed': {
    title: 'Package verification failed',
    detail:
      'The package did not match the registry’s signed release. Nothing was installed. Refresh the listing or contact the registry administrator.',
  },
  'omniview:plugin/theme-consent-mismatch': {
    title: 'Package is not a data-only theme',
    detail:
      'The signed package did not match the reviewed theme capabilities. Nothing was installed. Refresh the listing or contact the registry administrator.',
  },
  'omniview:settings/invalid-config': {
    title: 'Invalid registry signing key',
    detail: 'Check the signing key for this registry in Developer settings.',
  },
};

/** What the window says of a refused release change, or undefined where it has no words for it. A refusal that names another plugin, the Omniview a release needs, or a release that is not for this one, is in the host's words: only the host knows those. */
export function releaseRefusal({
  type,
  title,
  detail,
  status,
}: AppError): ReleaseFailure | undefined {
  if (
    type === 'omniview:plugin/owner-update-needed' ||
    type === 'omniview:plugin/needs-newer-omniview' ||
    type === 'omniview:plugin/incompatible' ||
    // The registry that did not give the package: the host never quotes its answer.
    (type === 'omniview:plugin/install-failed' && status === 502)
  ) {
    return { title, detail };
  }

  return Object.hasOwn(RELEASE_REFUSALS, type) ? RELEASE_REFUSALS[type] : undefined;
}
