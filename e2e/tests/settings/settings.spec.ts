import type { Page } from '@playwright/test';
import { test, expect } from '../fixtures/app.fixture';
import { openSettingsWindow, openSettingsCategory, saveSettings, settingRow, chooseSetting } from '../fixtures/helpers';
import { hostSettingsValues } from '../fixtures/wails';

async function storedValue(page: Page, id: string): Promise<unknown> {
  return (await hostSettingsValues(page.request))[id];
}

test.describe('Settings', () => {
  test('a targeted category opens without navigating the main window', async ({ appPage: page }) => {
    await expect(page).toHaveURL(/#\/$/);
    const mainURL = page.url();
    const settings = await openSettingsWindow(page, '/settings?category=terminal');
    await expect(settingRow(settings, 'terminal.fontSize')).toBeVisible();
    await expect(settingRow(settings, 'editor.fontSize')).toBeHidden();
    expect(page.url()).toBe(mainURL);
  });

  test('saves a text setting to the backend and shows it after a reload', async ({ appPage }) => {
    const settings = await openSettingsCategory(appPage, 'Advanced');
    const input = settingRow(settings, 'developer.registry_url').getByRole('textbox');
    await input.fill('https://registry.e2e.test');
    await saveSettings(settings);

    expect(await storedValue(settings, 'developer.registry_url')).toBe('https://registry.e2e.test');

    await settings.reload();
    await settings.getByRole('option', { name: 'Advanced', exact: true }).click();
    await expect(settingRow(settings, 'developer.registry_url').getByRole('textbox'))
      .toHaveValue('https://registry.e2e.test');
  });

  test('saves a number setting as a number', async ({ appPage }) => {
    const settings = await openSettingsCategory(appPage, 'Terminal');
    await settingRow(settings, 'terminal.fontSize').getByRole('spinbutton').fill('17');
    await saveSettings(settings);

    expect(await storedValue(settings, 'terminal.fontSize')).toBe(17);
  });

  test('saves a toggle setting', async ({ appPage }) => {
    const before = await storedValue(appPage, 'editor.minimapEnabled');
    const settings = await openSettingsCategory(appPage, 'Editor');

    const toggle = settingRow(settings, 'editor.minimapEnabled').getByRole('checkbox');
    await expect(toggle).toBeChecked({ checked: before === true });
    await toggle.click();
    await saveSettings(settings);

    expect(await storedValue(settings, 'editor.minimapEnabled')).toBe(!before);
    await expect(toggle).toBeChecked({ checked: !before });
  });

  test('saves a select setting', async ({ appPage }) => {
    const settings = await openSettingsCategory(appPage, 'Terminal');
    await chooseSetting(settings, 'terminal.cursorStyle', 'Underline');
    await saveSettings(settings);

    expect(await storedValue(settings, 'terminal.cursorStyle')).toBe('underline');
  });

  test('saves several edits in one go', async ({ appPage }) => {
    const settings = await openSettingsCategory(appPage, 'Terminal');
    await settingRow(settings, 'terminal.fontSize').getByRole('spinbutton').fill('13');
    await chooseSetting(settings, 'terminal.cursorStyle', 'Bar');
    await saveSettings(settings);

    expect(await storedValue(settings, 'terminal.fontSize')).toBe(13);
    expect(await storedValue(settings, 'terminal.cursorStyle')).toBe('bar');
  });

  test('Discard puts back the stored values and saves nothing', async ({ appPage }) => {
    const before = await storedValue(appPage, 'developer.gopath');
    if (before !== null && before !== undefined && typeof before !== 'string') {
      throw new Error('Stored developer.gopath must be a string');
    }

    const settings = await openSettingsCategory(appPage, 'Advanced');

    const input = settingRow(settings, 'developer.gopath').getByRole('textbox');
    await input.fill('/tmp/e2e-discarded');
    await settings.getByRole('button', { name: 'Discard' }).click();

    await expect(input).toHaveValue(before ?? '');
    expect(await storedValue(settings, 'developer.gopath')).toBe(before);
  });

  test('switching category keeps each page to its own settings', async ({ appPage }) => {
    const settings = await openSettingsCategory(appPage, 'Terminal');
    await expect(settingRow(settings, 'terminal.fontSize')).toBeVisible();

    await settings.getByRole('option', { name: 'Editor', exact: true }).click();
    await expect(settingRow(settings, 'editor.fontSize')).toBeVisible();
    await expect(settingRow(settings, 'terminal.fontSize')).toBeHidden();
  });

  test('saves your own telemetry endpoint', async ({ appPage }) => {
    const settings = await openSettingsCategory(appPage, 'Privacy & Diagnostics');
    await settingRow(settings, 'telemetry.endpoint').getByRole('textbox').fill('collector.example.test:4318');
    await saveSettings(settings);

    expect(await storedValue(settings, 'telemetry.endpoint')).toBe('collector.example.test:4318');
  });
});
