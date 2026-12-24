import { useContext } from 'react';
import { SettingsWindowShown } from '../settings/context';
import { productionChecksSettingsApi } from './api';
import { ChecksSettings, type ChecksSettingsProps } from './ChecksSettings';

/** The Checks page as the window draws it, over the host's own calls. Nothing is read while Settings is not on screen. */
export default function ChecksPage({ level, form }: Omit<ChecksSettingsProps, 'api'>) {
  return useContext(SettingsWindowShown) ? <ChecksSettings level={level} form={form} api={productionChecksSettingsApi} /> : null;
}
