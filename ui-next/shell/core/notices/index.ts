// The notification model and persisted history. See README.md.
export { createNoticesStore } from './store';
export type { NoticesOptions, NoticesStore, Restored, Selectors } from './store';
export { createNoticesSaver } from './saver';
export type { NoticesSaverOptions, Saver } from './saver';
export { MIGRATIONS, restoreNotices, serialiseNotices } from './persist';
export type { RestoreOptions, RestoreResult } from './persist';
export { noticeFromHostError } from './error';
export { foldsOf, pilesOf } from './folds';
export type { Folds } from './folds';
export { byNeed } from './order';
export { capped } from './summary';
export type { Needs } from './order';
export * from './types';
