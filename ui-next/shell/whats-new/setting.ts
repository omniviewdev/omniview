import { SettingsService } from '@omniviewdev/runtime/api';
import { HOST_SCOPE } from '../settings/model/types';
import type { NewsSetting } from './core/view';

/** The person's choice of how an update is told (`general.whats_new`). `undefined`: it could not be read. */
export async function readNewsSetting(): Promise<NewsSetting | undefined> {
  try {
    const { categories } = await SettingsService.GetSnapshot(HOST_SCOPE);
    const value: unknown = categories.general?.settings.whats_new?.value;
    return value === 'always' || value === 'never' ? value : 'large';
  } catch (error) {
    console.warn('[whats-new] the setting could not be read', error);
    return undefined;
  }
}
