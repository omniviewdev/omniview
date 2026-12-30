import { cleanup, render, screen } from '@testing-library/react';
import type { SettingsPagePropsV1, ScopedSettingsV1 } from '@omniviewdev/runtime/ui/extensions/v2';
import { SETTINGS_PAGE_V1_POINT_ID } from '@omniviewdev/runtime/internal/extensions-v2';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { makeForm, schemaOf } from '../../core/fields/testing';
import type { PageSlotContext } from '../view/slots';
import { PluginPage } from './pluginSlots';
import { createPluginViews } from './pluginViews';
import { ScopedSettingsStaleError } from './scopedSettings';

afterEach(cleanup);

let given: ScopedSettingsV1 | undefined;
function Page({ settings }: SettingsPagePropsV1) {
  given = settings;
  return <p>the plugin&apos;s page</p>;
}

const exports = {
  extensionRegistrations: [
    {
      extensionPointId: SETTINGS_PAGE_V1_POINT_ID,
      registration: { value: { schemaVersion: 1, id: 'p', page: Page } },
    },
  ],
};
const formOf = () =>
  makeForm(schemaOf({ id: 'name', kind: 'text', label: 'Name', default: 'a' }), {
    mode: 'apply-on-change',
  }).store;
const FIELDS = ['name'];
const contextOf = (form: ReturnType<typeof formOf>): PageSlotContext => ({
  pageId: 'plugin/acme',
  fields: FIELDS,
  level: 'h3',
  form,
  pluginId: 'acme',
  session: { validate: vi.fn() } as unknown as PageSlotContext['session'],
});

describe('the settings object of a mounted plugin page', () => {
  it('is refused when the form or the session under the page is replaced, and when the page goes', async () => {
    const handle = createPluginViews({ load: async () => exports }).handle('page', 'acme', 'p');
    const first = contextOf(formOf());
    const view = render(<PluginPage handle={handle} context={first} />);
    await screen.findByText("the plugin's page");
    const old = given!;
    expect(() => old.get('name')).not.toThrow();
    view.rerender(<PluginPage handle={handle} context={contextOf(formOf())} />);
    expect(() => old.get('name')).toThrow(ScopedSettingsStaleError);
    const current = given!;
    expect(current).not.toBe(old);
    expect(() => current.get('name')).not.toThrow();
    view.unmount();
    expect(() => current.get('name')).toThrow(ScopedSettingsStaleError);
  });
});
