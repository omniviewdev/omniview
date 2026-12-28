import { SettingsService } from '@omniviewdev/runtime/api';
import { HOST_SCOPE, type HostSnapshot } from '../../../shell/settings/model/types';

// Whether the window reopens the tabs it had (`general.restoreSession`, "Reopen tabs on launch"). It is read once, before the window draws, because the tabs are the first frame: a person who turned it off must not see the old tabs for a
// moment. The wait is bounded and the answer, whatever goes wrong, is yes: a window never loses its tabs for want of an answer, and a host that declares no such setting restores as it always did.

/** How long the host's answer is waited for. */
const DEADLINE_MS = 1_500;

export type RestoreSessionOptions = {
  readonly deadline?: number | undefined;
  /** Where a failure is said. Default: the console. */
  readonly warn?: ((message: string, error: unknown) => void) | undefined;
};

/** Only an explicit `false` of the host's setting turns the restore off. */
export async function readRestoreSession(
  snapshot: () => Promise<HostSnapshot> = async () => SettingsService.GetSnapshot(HOST_SCOPE),
  options: RestoreSessionOptions = {},
): Promise<boolean> {
  const warn =
    options.warn ??
    ((message: string, error: unknown): void => {
      console.warn(message, error);
    });
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<undefined>((resolve) => {
    timer = setTimeout(() => {
      resolve(undefined);
    }, options.deadline ?? DEADLINE_MS);
  });
  try {
    const answer = await Promise.race([snapshot(), late]);
    return answer?.categories.general?.settings.restoreSession?.value !== false;
  } catch (error) {
    warn(
      '[session] the setting that decides whether the tabs come back could not be read; they come back',
      error,
    );
    return true;
  } finally {
    clearTimeout(timer);
  }
}
