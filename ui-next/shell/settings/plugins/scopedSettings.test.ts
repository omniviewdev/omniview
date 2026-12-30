import { describe, expect, it, vi } from 'vitest';
import { makeForm, schemaOf, SENTINEL } from '../../core/fields/testing';
import { metadataOf } from './pluginSlots';
import {
  createScopedSettings,
  ScopedSettingsAccessError,
  ScopedSettingsStaleError,
} from './scopedSettings';

const SCHEMA = schemaOf(
  { id: 'name', kind: 'text', label: 'Name', default: 'api' },
  { id: 'size', kind: 'number', label: 'Size', default: 3, constraints: { min: 1, max: 10 } },
  { id: 'token', kind: 'secret', label: 'Token' },
  { id: 'elsewhere', kind: 'text', label: 'Another page', default: 'x' },
);

function scoped(ids: readonly string[] = ['name', 'size', 'token'], live = { current: true }) {
  const fixture = makeForm(SCHEMA, { mode: 'apply-on-change', presence: { token: true } });
  const validate = vi.fn(
    async (_id: string, value: unknown, _values?: Readonly<Record<string, unknown>>) => ({
      valid: value !== 'bad',
      message: value === 'bad' ? 'No.' : undefined,
    }),
  );
  const settings = createScopedSettings({
    pluginId: 'acme',
    ids,
    form: fixture.store,
    session: { validate },
    current: () => live.current,
  });
  return { fixture, settings, validate, live };
}

describe('the settings object a plugin page is given', () => {
  it("refuses an id the page does not declare, though the form holds it: the same plugin's other pages are out of reach too", async () => {
    const { settings } = scoped();
    expect(() => settings.get('elsewhere')).toThrow(ScopedSettingsAccessError);
    await expect(settings.set('elsewhere', 'y')).rejects.toBeInstanceOf(ScopedSettingsAccessError);
    expect(() => settings.get('missing')).toThrow(ScopedSettingsAccessError);
  });

  it('tells a secret as whether one is held, and nothing of it ever: not after the plugin writes one, not through subscribe', async () => {
    const { settings, fixture } = scoped();
    expect(settings.get('token')).toEqual({ id: 'token', secret: true, present: true });
    const told: unknown[] = [];
    settings.subscribe(() => told.push(settings.get('token')));
    fixture.store.setValue('token', SENTINEL);
    const everything = JSON.stringify([settings.get('token'), told, settings.ids()]);
    expect(everything).not.toContain(SENTINEL);
    expect(settings.get('token')).toMatchObject({ secret: true });
    expect(Object.keys(settings.get('token'))).not.toContain('value');
  });

  it("sends a write through the form's own checks: a value the schema does not allow is not committed", async () => {
    const { settings, fixture } = scoped();
    const before = fixture.store.field('size')?.value;
    const answer = await settings.set('size', 99);
    expect(answer.status).not.toBe('applied');
    expect(fixture.store.field('size')?.value === 99 && fixture.submits.length > 0).toBe(false);
    expect(before).toBe(3);
  });

  it("passes a validation to the host's check and gives back its words", async () => {
    const { settings, validate } = scoped();
    await expect(settings.validate('name', 'bad')).resolves.toEqual({
      valid: false,
      message: 'No.',
    });
    expect(validate).toHaveBeenCalledWith('name', 'bad', expect.any(Object));
  });

  it('refuses every call, and stops listening, once its epoch has ended', async () => {
    const live = { current: true };
    const { settings, fixture } = scoped(undefined, live);
    const heard = vi.fn();
    settings.subscribe(heard);
    fixture.store.setValue('name', 'a');
    expect(heard).toHaveBeenCalled();
    heard.mockClear();
    live.current = false;
    fixture.store.setValue('name', 'b');
    expect(heard).not.toHaveBeenCalled();
    expect(() => settings.get('name')).toThrow(ScopedSettingsStaleError);
    expect(() => settings.ids()).toThrow(ScopedSettingsStaleError);
    await expect(settings.set('name', 'c')).rejects.toBeInstanceOf(ScopedSettingsStaleError);
    await expect(settings.validate('name', 'c')).rejects.toBeInstanceOf(ScopedSettingsStaleError);
  });

  it('is frozen: a plugin cannot replace a method', () => {
    const { settings } = scoped();
    expect(Object.isFrozen(settings)).toBe(true);
    expect(() => {
      (settings as { get: unknown }).get = () => undefined;
    }).toThrow();
  });
});

describe('what a plugin page is told of changes and may ask the host', () => {
  it('is told when a declared value changes or a secret is stored, and is told nothing of a draft typed into a secret or of a setting it does not declare', () => {
    const { settings, fixture } = scoped();
    const heard = vi.fn();
    settings.subscribe(heard);
    fixture.store.setValue('token', 'typing-a-secret');
    fixture.store.setValue('elsewhere', 'y');
    expect(heard).not.toHaveBeenCalled();
    fixture.store.setValue('name', 'other');
    expect(heard).toHaveBeenCalledTimes(1);
    fixture.store.setValue('name', 'other');
    expect(heard).toHaveBeenCalledTimes(1);
  });

  it('refuses to check a value of a secret, so a check cannot probe what is stored', async () => {
    const { settings, validate } = scoped();
    await expect(settings.validate('token', 'guess')).rejects.toBeInstanceOf(
      ScopedSettingsAccessError,
    );
    expect(validate).not.toHaveBeenCalled();
  });

  it("gives the host's check the visible settings of the form, and none of a secret", async () => {
    const { settings, validate, fixture } = scoped();
    fixture.store.setValue('token', SENTINEL);
    await settings.validate('name', 'x');
    const values = validate.mock.calls.at(-1)?.[2];
    expect(values).toMatchObject({ name: 'api', size: 3 });
    expect(JSON.stringify(values)).not.toContain(SENTINEL);
    expect(Object.keys(values ?? {})).not.toContain('token');
  });
});

describe('what a plugin editor is told of a setting', () => {
  it('says a secret is sensitive and carries no value of it and no default', () => {
    const { fixture } = scoped();
    fixture.store.setValue('token', SENTINEL);
    const field = fixture.store.field('token');
    expect(field).toBeDefined();
    if (field === undefined) {
      return;
    }

    expect(field.value).toBeUndefined();
    expect(metadataOf(field).sensitive).toBe(true);
    expect(JSON.stringify([field.value, metadataOf(field)])).not.toContain(SENTINEL);
    expect(Object.keys(metadataOf(field))).not.toContain('default');
  });
});
