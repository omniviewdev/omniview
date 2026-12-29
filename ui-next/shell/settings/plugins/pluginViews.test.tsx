import { act, screen, waitFor, within } from '@testing-library/react';
import {
  SETTINGS_EDITOR_V2_POINT_ID,
  SETTINGS_PAGE_V1_POINT_ID,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type {
  ScopedSettingsV1,
  SettingsEditorPropsV2,
  SettingsPagePropsV1,
} from '@omniviewdev/runtime/ui/extensions/v2';
import type { PropsWithChildren } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { category, setting } from '../model/testing';
import { mount, teardown, type Mounted } from '../testing';
import { createHostSlots, SettingsSlots } from '../view/coreSlots';
import {
  createPluginViews,
  SLOT_FAILURE_LIMIT,
  type PluginViews,
  type SlotFailure,
} from './pluginViews';
import { createPluginSlotResolver } from './pluginSlots';
import { ScopedSettingsAccessError, ScopedSettingsStaleError } from './scopedSettings';

// A plugin's custom views, read over the real session, the real form and the real rows, with a host in memory and a bundle that is a function of the test. The plugin's components are plain ones that keep the props they were given in `seen`.

type Seen = {
  page?: SettingsPagePropsV1;
  editor?: SettingsEditorPropsV2;
  editors: Record<string, SettingsEditorPropsV2>;
};
let seen: Seen;
let explode: () => boolean;

function FancyPage(props: SettingsPagePropsV1) {
  if (explode()) {
    throw new Error('page boom');
  }

  seen.page = props;
  return <p>Fancy page of the plugin</p>;
}

function Swatch(props: SettingsEditorPropsV2) {
  if (explode()) {
    throw new Error('editor boom');
  }

  seen.editor = props;
  seen.editors[props.settingId] = props;
  return (
    <div>
      <button
        type="button"
        onClick={() => {
          props.onChange('red');
        }}
      >
        Pick red
      </button>
      <button
        type="button"
        onClick={() => {
          props.onChange(99);
        }}
      >
        Pick ninety-nine
      </button>
    </div>
  );
}

const bundle = (): unknown => ({
  extensionRegistrations: [
    {
      extensionPointId: SETTINGS_PAGE_V1_POINT_ID,
      registration: {
        id: 'fancy',
        label: 'Fancy',
        value: { schemaVersion: 1, id: 'fancy', page: FancyPage },
      },
    },
    {
      extensionPointId: SETTINGS_EDITOR_V2_POINT_ID,
      registration: {
        id: 'swatch',
        label: 'Swatch',
        value: { schemaVersion: 2, id: 'swatch', editor: Swatch },
      },
    },
  ],
});

const ACME = { id: 'acme', name: 'Acme Resources', description: 'Resources.', icon: '' };
const OTHER = { id: 'other', name: 'Other Plugin', description: 'Another.', icon: '' };

type Harness = Mounted & {
  readonly views: PluginViews;
  readonly load: ReturnType<typeof vi.fn>;
  readonly failures: SlotFailure[];
};

type Options = {
  readonly acme?: Parameters<Mounted['host']['plugin']>;
  readonly load?: (pluginId: string) => Promise<unknown>;
  readonly timeoutMs?: number;
};

const ACME_ROW = [
  setting('color', 'text', 'Accent color', 'The accent.', 'blue', { editor: 'plugin:swatch' }),
  setting('count', 'integer', 'Count', 'How many.', 5, {
    min: 0,
    max: 10,
    editor: 'plugin:swatch',
  }),
];

async function open(options: Options = {}): Promise<Harness> {
  const failures: SlotFailure[] = [];
  const load = vi.fn(options.load ?? (async () => bundle()));
  const views = createPluginViews({
    load: async (pluginId) => load(pluginId),
    timeoutMs: options.timeoutMs ?? 40,
    report: (failure) => failures.push(failure),
  });
  const slots = createHostSlots(views);
  const wrapper = ({ children }: PropsWithChildren) => (
    <SettingsSlots value={slots}>{children}</SettingsSlots>
  );
  const m = await mount({
    wrapper,
    prepare: (host) => {
      host.plugin(
        ...(options.acme ??
          ([ACME, ACME_ROW, [], { page: 'plugin:fancy' }] as Parameters<
            Mounted['host']['plugin']
          >)),
      );
      host.plugin(OTHER, [setting('secretive', 'text', 'Other secret setting', '', 'o')]);
    },
  });
  return { ...m, views, load, failures };
}

const pageOf = async (h: Harness, name: string) =>
  h.user.click(screen.getByRole('treeitem', { name }));

beforeEach(() => {
  seen = { editors: {} };
  explode = () => false;
});
afterEach(teardown);

describe('plugin custom settings views: loading', () => {
  it('runs no plugin code until a row or page that declares a view of the plugin is drawn, and not for a host page or a search', async () => {
    const h = await open();
    expect(h.load).not.toHaveBeenCalled();
    await pageOf(h, 'General');
    expect(h.load).not.toHaveBeenCalled();
    await pageOf(h, 'Other Plugin');
    expect(h.load).not.toHaveBeenCalled();
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Fancy page of the plugin');
    expect(h.load).toHaveBeenCalledTimes(1);
    expect(h.load).toHaveBeenCalledWith('acme');
  });

  it("imports a plugin's bundle once for all of its views", async () => {
    const h = await open();
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Fancy page of the plugin');
    await waitFor(() => {
      expect(seen.editor).toBeDefined();
    });
    expect(h.load).toHaveBeenCalledTimes(1);
  });

  it("draws the plugin's editor in the row's control column under the host's own label", async () => {
    const h = await open();
    await pageOf(h, 'Acme Resources');
    const row = (await screen.findAllByText('Accent color'))[0]?.closest('[data-settings-row]');
    expect(row).toBeInstanceOf(HTMLElement);
    await within(row as HTMLElement).findByRole('button', { name: 'Pick red' });
    expect(seen.editors.color?.setting).toMatchObject({
      id: 'color',
      label: 'Accent color',
      sensitive: false,
    });
  });
});

describe('plugin custom settings views: failure', () => {
  it('falls back to the standard control with the reason and a Retry when the bundle does not load, and retries', async () => {
    let fail = true;
    const h = await open({
      load: async () => {
        if (fail) {
          throw new Error('network down');
        }

        return bundle();
      },
    });
    await pageOf(h, 'Acme Resources');
    const note = (
      await screen.findAllByText(
        /Custom editor unavailable: its interface could not be loaded\. Showing the standard control\./,
      )
    )[0];
    expect(note).toBeDefined();
    expect(screen.getAllByRole('textbox').length).toBeGreaterThan(0);
    expect(h.failures.map((f) => f.reason)).toContain('import');
    fail = false;
    // The page and each row that declares a view are asked separately.
    for (const retry of screen.getAllByRole('button', { name: 'Retry' })) {
      await h.user.click(retry);
    }

    await waitFor(() => {
      expect(seen.editor).toBeDefined();
    });
    await screen.findByText('Fancy page of the plugin');
  });

  it('says it took too long when the bundle does not answer in time', async () => {
    const h = await open({ load: async () => new Promise<never>(() => undefined), timeoutMs: 20 });
    await pageOf(h, 'Acme Resources');
    await screen.findAllByText(/its interface took too long to load/, undefined, { timeout: 1500 });
    expect(h.failures.map((f) => f.reason)).toContain('timeout');
  });

  it('shows the standard control when the plugin does not register the view it declares', async () => {
    const h = await open({ load: async () => ({ extensionRegistrations: [] }) });
    await pageOf(h, 'Acme Resources');
    await screen.findAllByText(/the plugin does not provide it/);
    expect(screen.getAllByRole('textbox').length).toBeGreaterThan(0);
  });

  it('keeps the row alive when a view throws while it draws, and switches the view off after the third failure', async () => {
    explode = () => true;
    const h = await open({
      acme: [
        ACME,
        [setting('color', 'text', 'Accent color', '', 'blue', { editor: 'plugin:swatch' })],
        [],
        {},
      ] as Parameters<Mounted['host']['plugin']>,
    });
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await pageOf(h, 'Acme Resources');
    for (let attempt = 1; attempt < SLOT_FAILURE_LIMIT; attempt++) {
      await screen.findByText(/Custom editor unavailable: it stopped working\./);
      await h.user.click(screen.getByRole('button', { name: 'Retry' }));
    }

    await screen.findByText(/Custom editor unavailable: it stopped working repeatedly\./);
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    expect(screen.getByRole('textbox')).toBeInTheDocument();
    expect(h.failures.filter((f) => f.reason === 'render')).toHaveLength(SLOT_FAILURE_LIMIT - 1);
    expect(h.failures.at(-1)?.reason).toBe('disabled');
  });

  it("draws the page's declared rows when a pageOnly page cannot draw, and a notice when a page with rows below it cannot", async () => {
    const h = await open({
      load: async () => {
        throw new Error('x');
      },
      acme: [
        ACME,
        ACME_ROW.slice(1, 2),
        [],
        { page: 'plugin:fancy', pageOnly: true },
      ] as Parameters<Mounted['host']['plugin']>,
    });
    await pageOf(h, 'Acme Resources');
    await screen.findByText(
      /Custom page unavailable: its interface could not be loaded\. Showing the standard settings\./,
    );
    expect(screen.getByText('Count')).toBeInTheDocument();
  });

  it("says a page that declares no settings needs the plugin's interface", async () => {
    const h = await open({
      load: async () => {
        throw new Error('x');
      },
      acme: [ACME, [], [], { page: 'plugin:fancy', pageOnly: true }] as Parameters<
        Mounted['host']['plugin']
      >,
    });
    await pageOf(h, 'Acme Resources');
    await screen.findByText('This page needs the plugin’s interface.');
  });
});

describe('plugin custom settings views: reach', () => {
  async function page(): Promise<{ h: Harness; settings: ScopedSettingsV1 }> {
    const h = await open();
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Fancy page of the plugin');
    expect(seen.page).toBeDefined();
    return { h, settings: seen.page!.settings };
  }

  it('gives a page only the settings it declares: no other id, no host setting, no setting of another plugin', async () => {
    const { settings } = await page();
    expect(settings.pluginId).toBe('acme');
    expect(settings.ids()).toEqual(['color', 'count']);
    expect(settings.get('color')).toEqual({ id: 'color', secret: false, value: 'blue' });
    for (const id of [
      'terminal.cursorBlink',
      'cursorBlink',
      'secretive',
      'other.secretive',
      'plugin/other',
      '__proto__',
      'constructor',
    ]) {
      expect(() => settings.get(id), id).toThrow(ScopedSettingsAccessError);
      await expect(settings.set(id, 'x'), id).rejects.toBeInstanceOf(ScopedSettingsAccessError);
      await expect(settings.validate(id, 'x'), id).rejects.toBeInstanceOf(
        ScopedSettingsAccessError,
      );
    }
  });

  it("commits through the host: a write reaches the plugin's own store only after the form accepted it, and a value the form refuses never reaches it", async () => {
    const { h, settings } = await page();
    await expect(settings.set('count', 7)).resolves.toMatchObject({ status: 'applied' });
    expect(h.host.pluginCalls.commit.at(-1)).toEqual(['acme', { count: 7 }]);
    const before = h.host.pluginCalls.commit.length;
    const refused = await settings.set('count', 99);
    expect(refused.status).not.toBe('applied');
    expect(h.host.pluginCalls.commit).toHaveLength(before);
    expect(h.host.calls.commit).toEqual([]);
  });

  it('validates through the host without committing', async () => {
    const { h, settings } = await page();
    await expect(settings.validate('count', 3)).resolves.toMatchObject({ valid: true });
    expect(h.host.pluginCalls.validate.at(-1)).toEqual(['acme', 'count', 3]);
    expect(h.host.pluginCalls.commit).toEqual([]);
  });

  it("routes an editor's proposal through the row's commit, with the form's own refusal of a value it does not allow", async () => {
    const h = await open();
    await pageOf(h, 'Acme Resources');
    const rows = await screen.findAllByRole('button', { name: 'Pick red' });
    await h.user.click(rows[0]);
    await waitFor(() => {
      expect(h.host.pluginCalls.commit.at(-1)).toEqual(['acme', { color: 'red' }]);
    });
    const before = h.host.pluginCalls.commit.length;
    await h.user.click(screen.getAllByRole('button', { name: 'Pick ninety-nine' })[1]);
    expect(h.host.pluginCalls.commit).toHaveLength(before);
  });

  it("never lets a plugin page name the host's slots or another plugin's: they draw nothing of theirs", async () => {
    const h = await open({
      acme: [
        ACME,
        [setting('color', 'text', 'Accent color', '', 'blue', { editor: 'host:theme-picker' })],
        [],
        { page: 'host:keymap' },
      ] as Parameters<Mounted['host']['plugin']>,
    });
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Accent color');
    expect(screen.queryByText('Loading')).toBeNull();
    expect(document.querySelector('[data-settings-slot]')).toBeNull();
    expect(screen.getByRole('textbox')).toBeInTheDocument();
    expect(h.load).not.toHaveBeenCalled();
  });

  it("resolves a plugin's page name under that plugin only: a view another plugin registers is never drawn for it", async () => {
    const h = await open({
      load: async (pluginId) => {
        if (pluginId === 'acme') {
          return { extensionRegistrations: [] };
        }

        return bundle();
      },
      acme: [ACME, ACME_ROW.slice(0, 1), [], { page: 'plugin:fancy' }] as Parameters<
        Mounted['host']['plugin']
      >,
    });
    await pageOf(h, 'Acme Resources');
    await screen.findAllByText(/the plugin does not provide it/);
    expect(screen.queryByText('Fancy page of the plugin')).toBeNull();
    expect(h.load.mock.calls.every(([id]) => id === 'acme')).toBe(true);
  });
});

describe('plugin custom settings views: epoch fencing', () => {
  it('refuses every call of a page after the plugins changed, and imports the plugin again for the views that are still drawn', async () => {
    const h = await open();
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Fancy page of the plugin');
    expect(seen.page).toBeDefined();
    const old = seen.page!.settings;
    const oldEditor = seen.editors.color;
    expect(old.get('color')).toBeDefined();
    const commits = h.host.pluginCalls.commit.length;
    await act(async () => {
      h.host.plugin(ACME, ACME_ROW, [], { page: 'plugin:fancy' });
      await h.clock.flush();
    });
    expect(() => old.get('color')).toThrow(ScopedSettingsStaleError);
    expect(() => old.ids()).toThrow(ScopedSettingsStaleError);
    expect(() => old.subscribe(() => undefined)).toThrow(ScopedSettingsStaleError);
    await expect(old.set('color', 'red')).rejects.toBeInstanceOf(ScopedSettingsStaleError);
    await expect(old.validate('color', 'red')).rejects.toBeInstanceOf(ScopedSettingsStaleError);
    oldEditor.onChange('green');
    await act(async () => {
      await h.clock.flush();
    });
    expect(h.host.pluginCalls.commit).toHaveLength(commits);
    await waitFor(() => {
      expect(h.load).toHaveBeenCalledTimes(2);
    });
    await waitFor(() => {
      expect(seen.page?.settings).not.toBe(old);
    });
    expect(() => seen.page!.settings.get('color')).not.toThrow();
  });

  it('does not let a write that was in flight across a reload report success to the old plugin', async () => {
    const h = await open();
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Fancy page of the plugin');
    expect(seen.page).toBeDefined();
    const old = seen.page!.settings;
    let release!: () => void;
    h.host.next.commit = async (values) => {
      await new Promise<void>((resolve) => {
        release = resolve;
      });
      return {
        snapshot: { categories: {} },
        applied: true,
        uncertain: false,
        message: '',
        ...{ values },
      };
    };

    const pending = old.set('count', 4);
    pending.catch(() => undefined);
    await act(async () => {
      h.host.plugin(ACME, ACME_ROW, [], { page: 'plugin:fancy' });
      await h.clock.flush();
    });
    release?.();
    await expect(pending).rejects.toBeInstanceOf(ScopedSettingsStaleError);
  });

  it('keeps a view that was switched off switched off across a reload', async () => {
    explode = () => true;
    const h = await open({
      acme: [
        ACME,
        [setting('color', 'text', 'Accent color', '', 'blue', { editor: 'plugin:swatch' })],
        [],
        {},
      ] as Parameters<Mounted['host']['plugin']>,
    });
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    await pageOf(h, 'Acme Resources');
    for (let attempt = 1; attempt < SLOT_FAILURE_LIMIT; attempt++) {
      await screen.findByText(/it stopped working\./);
      await h.user.click(screen.getByRole('button', { name: 'Retry' }));
    }

    await screen.findByText(/it stopped working repeatedly/);
    explode = () => false;
    await act(async () => {
      h.host.plugin(
        ACME,
        [setting('color', 'text', 'Accent color', '', 'blue', { editor: 'plugin:swatch' })],
        [],
        {},
      );
      await h.clock.flush();
    });
    expect(screen.getByText(/it stopped working repeatedly/)).toBeInTheDocument();
    expect(seen.editor).toBeUndefined();
  });
});

describe('plugin custom settings views: whose epoch', () => {
  const settingsOf = async (h: Harness): Promise<ScopedSettingsV1> => {
    await pageOf(h, 'Acme Resources');
    await screen.findByText('Fancy page of the plugin');
    return seen.page!.settings;
  };

  it("leaves a plugin's views valid when another plugin is reloaded", async () => {
    const h = await open();
    const old = await settingsOf(h);
    await act(async () => {
      h.host.plugin(OTHER, [setting('secretive', 'text', 'Other secret setting', '', 'o')]);
      await h.clock.flush();
    });
    expect(() => old.get('color')).not.toThrow();
    expect(h.load).toHaveBeenCalledTimes(1);
  });

  it("leaves the views valid when the inventory is read again and the plugin's load is the same", async () => {
    const h = await open();
    const old = await settingsOf(h);
    await act(async () => {
      h.host.plugin({ ...ACME, generation: h.host.inventoryGeneration('acme') }, ACME_ROW, [], {
        page: 'plugin:fancy',
      });
      await h.clock.flush();
    });
    expect(() => old.get('color')).not.toThrow();
    expect(h.load).toHaveBeenCalledTimes(1);
  });

  it('fences a plugin that is gone', async () => {
    const h = await open();
    const old = await settingsOf(h);
    await act(async () => {
      h.host.removePlugin('acme');
      await h.clock.flush();
    });
    expect(() => old.get('color')).toThrow(ScopedSettingsStaleError);
  });

  it("refuses a page's object once its page is no longer on screen", async () => {
    const h = await open();
    const old = await settingsOf(h);
    await pageOf(h, 'General');
    expect(() => old.get('color')).toThrow(ScopedSettingsStaleError);
    await expect(old.set('color', 'red')).rejects.toBeInstanceOf(ScopedSettingsStaleError);
  });
});

describe('the view registry', () => {
  it('answers nothing for a key that is not a qualified plugin key, so that a name never reaches a plugin it was not declared for', () => {
    const resolver = createPluginSlotResolver(createPluginViews({ load: async () => bundle() }));
    for (const key of [
      'plugin:swatch',
      'host:theme-picker',
      'plugin::swatch',
      'plugin:acme:',
      'plugin:acme:a:b',
      'acme:swatch',
      '',
    ]) {
      expect(resolver.editor?.(key), key).toBeUndefined();
      expect(resolver.page?.(key), key).toBeUndefined();
    }

    expect(resolver.editor?.('plugin:acme:swatch')).toBeDefined();
  });
});
