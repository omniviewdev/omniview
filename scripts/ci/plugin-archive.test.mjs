import assert from 'node:assert/strict';
import { test } from 'node:test';
import { archiveUI } from '../../bench/app/plugin-bundle.mjs';

const branch = 'refs/heads/feature/ui-next';
const candidate = '0.21.3-feature-ui-next.176.1';

test('a ui-next channel build and a later attempt use the new production shell', () => {
  assert.equal(archiveUI(branch, candidate), 'next');
  assert.equal(archiveUI(branch, '1.2.30-feature-ui-next.201.12'), 'next');
});

test('a channel ref cannot silently smoke a stable, foreign or malformed archive', () => {
  for (const version of ['0.21.2', '0.21.3-feature-other.176.1', '0.21.3-feature-ui-next-beta.176.1',
    '0.21.3-feature-ui-next.176', `${candidate}.2`, `${candidate}+build`, '0.21.3-feature-ui-next.01.1']) {
    assert.throws(() => archiveUI(branch, version), /feature\/ui-next/, version);
  }
});

test('an archive alone cannot choose the new shell, even on a lookalike ref', () => {
  for (const ref of [undefined, 'refs/heads/main', 'refs/tags/feature/ui-next', `${branch}-beta`, 'refs/pull/12/merge']) {
    assert.throws(() => archiveUI(ref, candidate), /feature\/ui-next/, ref);
  }
});

test('stable tags, manual releases, owned builds and other feature streams retain the current shell', () => {
  assert.equal(archiveUI('refs/tags/v0.21.2', '0.21.2'), 'current');
  assert.equal(archiveUI('refs/heads/main', '0.21.3-rc.1'), 'current');
  assert.equal(archiveUI(undefined, '0.21.2'), 'current');
  assert.equal(archiveUI(`${branch}-beta`, '0.21.3-feature-ui-next-beta.176.1'), 'current');
});
