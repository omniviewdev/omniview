import { Activity, useContext } from 'react';
import { SettingsWindowShown } from '../settings/context';
import { productionChecksSettingsApi } from './api';
import { ChecksSettings, type ChecksSettingsProps } from './ChecksSettings';

/** The Checks page as the window draws it, over the host's own calls. Nothing is read while Settings is not on screen; what a person changed of a check stays. */
export default function ChecksPage({ level, form }: Omit<ChecksSettingsProps, 'api'>) {
  const shown = useContext(SettingsWindowShown);
  return (
    <Activity mode={shown ? 'visible' : 'hidden'}>
      <ChecksSettings level={level} form={form} api={productionChecksSettingsApi} />
    </Activity>
  );
}
