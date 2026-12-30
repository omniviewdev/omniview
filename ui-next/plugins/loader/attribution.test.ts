import { afterEach, describe, expect, it } from 'vitest';
import { pluginOfScript, registerPluginScripts, unregisterPluginScripts } from './attribution';

const APP = window.location.origin;
const DEV = 'http://127.0.0.1:5173';

afterEach(() => {
  unregisterPluginScripts('alpha');
  unregisterPluginScripts('beta');
});

describe('pluginOfScript', () => {
  it("maps a script under the plugin's installed directory to the plugin while it is loaded", () => {
    registerPluginScripts('alpha');
    expect(pluginOfScript(`${APP}/_/plugins/alpha/assets/entry.js`)).toBe('alpha');
    expect(pluginOfScript(`${APP}/_/plugins/alpha/assets/chunk-a1.js?v=2#x`)).toBe('alpha');
    unregisterPluginScripts('alpha');
    expect(pluginOfScript(`${APP}/_/plugins/alpha/assets/entry.js`)).toBeUndefined();
  });

  it('maps the dev lease origin to the plugin it was leased to, and to no other', () => {
    registerPluginScripts('alpha', DEV);
    expect(pluginOfScript(`${DEV}/__omniview/page/v1/assets/entry.js`)).toBe('alpha');
    expect(pluginOfScript(`${DEV}/src/main.ts`)).toBeUndefined();
    expect(
      pluginOfScript('http://127.0.0.1:5174/__omniview/page/v1/assets/entry.js'),
    ).toBeUndefined();
    unregisterPluginScripts('alpha');
    expect(pluginOfScript(`${DEV}/__omniview/page/v1/assets/entry.js`)).toBeUndefined();
  });

  it('keeps two plugins apart', () => {
    registerPluginScripts('alpha');
    registerPluginScripts('beta', DEV);
    expect(pluginOfScript(`${APP}/_/plugins/beta/assets/entry.js`)).toBe('beta');
    unregisterPluginScripts('beta');
    expect(pluginOfScript(`${APP}/_/plugins/beta/assets/entry.js`)).toBeUndefined();
    expect(pluginOfScript(`${APP}/_/plugins/alpha/assets/entry.js`)).toBe('alpha');
  });

  it('refuses look-alikes', () => {
    registerPluginScripts('alpha', DEV);
    const refused = [
      'https://evil.example/_/plugins/alpha/assets/entry.js',
      `${APP}.evil.example/_/plugins/alpha/assets/entry.js`,
      `${APP}/other/_/plugins/alpha/assets/entry.js`,
      `${APP}/_/plugins//assets/entry.js`,
      `${APP}/_/plugins/Bad%20Id/assets/entry.js`,
      `${APP}/_/plugins/-alpha/assets/entry.js`,
      `${APP}/_/plugins/alpha%2F..%2Fother/assets/entry.js`,
      `${APP}/_/plugins/alpha`,
      `${APP}/_/plugins/%E0%A4%A/assets/entry.js`,
      `${APP}/_/plugins/unloaded/assets/entry.js`,
      `${APP}/_/plugins/../assets/index.js`,
      `${APP}/_/plugins/alpha/../../../assets/index.js`,
      `${APP}/_/plugins/alpha/%2e%2e/%2e%2e/%2e%2e/assets/index.js`,
      `${DEV}/__omniview/page/v1/../../src/main.ts`,
      `${DEV}/__omniview/page/v10/assets/entry.js`,
      'file:///_/plugins/alpha/assets/entry.js',
      'not a url',
      '',
    ];
    for (const url of refused) {
      expect(pluginOfScript(url), url).toBeUndefined();
    }
  });
});
