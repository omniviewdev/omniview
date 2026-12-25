import '@omniviewdev/kit/styles.css';
import { mountConsent } from '../../consent-ui/ConsentPage';
import { ActionConfirm } from './ActionConfirm';
import { paintTheme } from './theme';

mountConsent(ActionConfirm, paintTheme);
