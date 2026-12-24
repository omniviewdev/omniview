import { expect, it } from 'vitest';
import { makeNotices, savedOperation } from './testing';

it('leaves the operation slot empty for notices, restored history and missing records', () => {
  const { store } = makeNotices({ initial: { records: [savedOperation()], muted: {} } });
  const notice = store.notify({ title: 'A' });
  expect(store.selectors.pageOperation(notice.id)).toBeNull();
  expect(store.selectors.pageOperation('n1')).toBeNull();
  expect(store.selectors.pageOperation('gone')).toBeNull();
  expect(store.selectors.pageOperation('')).toBeNull();
});
