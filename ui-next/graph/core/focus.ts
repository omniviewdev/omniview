import type { SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { GraphSnapshot } from './model';

export function focusOf(_state: Pick<GraphSnapshot, 'request' | 'selection' | 'inspector'>): SubjectV1 | undefined {
  return undefined;
}
