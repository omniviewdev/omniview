// @vitest-environment node
import { mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterAll, afterEach, describe, expect, it, vi } from 'vitest';

import { copyContract } from './copy-contract.ts';

const repository = path.resolve(import.meta.dirname, '../../..');
const work = mkdtempSync(path.join(tmpdir(), 'omniview contract '));
afterAll(() => rmSync(work, { recursive: true, force: true }));
afterEach(() => vi.unstubAllEnvs());

const json = (file: string): Record<string, unknown> => JSON.parse(readFileSync(file, 'utf8')) as Record<string, unknown>;
/** The release that the source says it is, between releases. */
const baseline = /sourceCompatibilityVersion = "([^"]+)"/.exec(readFileSync(path.join(repository, 'internal/version/version.go'), 'utf8'))?.[1];
const pinned = /github\.com\/omniviewdev\/plugin-sdk (\S+)/.exec(readFileSync(path.join(repository, 'go.mod'), 'utf8'))?.[1];

describe('the contract in the runtime package', () => {
  it('says which app it is, and holds the index of the SDK that the app is built with', { timeout: 300_000 }, () => {
    const to = path.join(work, 'nightly');
    const app = copyContract(to, '0.0.0-nightly.20261227.1.1');
    expect(app).toEqual({ version: '0.0.0-nightly.20261227.1.1', comparesAs: baseline, sdk: pinned });
    expect(json(path.join(to, 'app.json'))).toEqual(app);
    expect(json(path.join(to, 'index.json')).build).toEqual({ owner: 'host', version: '0.0.0-nightly.20261227.1.1' });
    expect(json(path.join(to, 'sdk/pkg/contract/index.json')).build).toMatchObject({ owner: 'sdk' });
    expect(readdirSync(path.join(to, 'sdk/pkg/contract/snapshots')).length).toBeGreaterThan(0);
    // Written anew, not copied with the module cache's read-only mode, so that the next build can write over it.
    expect(statSync(path.join(to, 'sdk/pkg/contract/index.json')).mode & 0o200).not.toBe(0);
    expect(copyContract(to, '0.37.0')?.comparesAs).toBe('0.37.0');
  });

  it('is copied without Go, with no word of an app', () => {
    vi.stubEnv('PATH', work);
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const to = path.join(work, 'without');
    expect(copyContract(to, '1.0.0')).toBeUndefined();
    expect(warned).toHaveBeenCalledWith(expect.stringContaining('left out'));
    expect(readdirSync(to).sort()).toEqual(['index.json', 'snapshots']);
    warned.mockRestore();
  });

  it('takes no version that is not one', () => {
    expect(() => copyContract(path.join(work, 'bad'), '1.0.0 -X main.x=y')).toThrow('is no version');
  });
});
