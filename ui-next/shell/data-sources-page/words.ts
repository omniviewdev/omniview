import { parseAppError } from '../../../packages/omniviewdev-runtime/src/errors/parseAppError';

/** What the host said of a call that failed, in its own words. */
export const sentenceOf = (error: unknown): string => parseAppError(error).detail || 'Omniview did not answer.';
