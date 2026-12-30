import type {
  ScopedSettingReadV1,
  ScopedSettingsV1,
  ScopedSetResultV1,
} from '@omniviewdev/runtime/ui/extensions/v2';
import type { CommitResult, FormStore, Json } from '../../core/fields';
import type { ScopeSession } from '../model/session';

// The one settings object a plugin's custom page is given (placement `settings-page`). It is made by the host for ONE plugin and ONE page, from that plugin's own form: the ids it will read or write are the page's declared settings and no others, so the host's settings,
// another plugin's, and even another page's of the same plugin are out of its reach by construction. Every write is the form's own `setValue(…, { commit: true })`, so it is validated and committed as a person's edit is (apply on change, the host's check, restart flags,
// the revert baseline); a secret is told as presence only and what the plugin writes to one is never read back. Each call carries the epoch it was made in: after the plugin reloads or stops the epoch moves and every call is refused (AGENTS rule 9, fencing).

/** The epoch the object was made in has ended: the plugin was reloaded, updated or stopped. */
export class ScopedSettingsStaleError extends Error {
  get code(): 'STALE_EPOCH' {
    return 'STALE_EPOCH';
  }

  constructor() {
    super('The plugin was reloaded or stopped, so this settings object is no longer valid.');
    this.name = 'ScopedSettingsStaleError';
  }
}

/** An id the page does not declare. */
export class ScopedSettingsAccessError extends Error {
  get code(): 'FORBIDDEN' {
    return 'FORBIDDEN';
  }

  constructor() {
    super('This page can reach only the settings it declares.');
    this.name = 'ScopedSettingsAccessError';
  }
}

export type ScopedSettingsOptions = {
  readonly pluginId: string;
  /** The ids of the settings the page declares. */
  readonly ids: readonly string[];
  readonly form: FormStore;
  readonly session: Pick<ScopeSession, 'validate'>;
  /** Whether the epoch the object was made in is still the current one. */
  readonly current: () => boolean;
};

const MESSAGES: Partial<Record<CommitResult['status'], string>> = {
  invalid: 'The value was not accepted.',
  failed: 'The value could not be saved.',
  unchecked: 'The value could not be checked.',
};

function resultOf(commit: CommitResult): ScopedSetResultV1 {
  switch (commit.status) {
    case 'applied':
      return { status: 'applied' };
    case 'same':
      return { status: 'unchanged' };
    case 'stale':
      return { status: 'stale' };
    case 'invalid':
      return { status: 'invalid', message: MESSAGES.invalid ?? '' };
    case 'unchecked':
      return { status: 'failed', message: MESSAGES.unchecked ?? '' };
    case 'checked':
    case 'failed':
    case 'refused':
      return { status: 'failed', message: MESSAGES.failed ?? '' };
  }
}

export function createScopedSettings({
  pluginId,
  ids,
  form,
  session,
  current,
}: ScopedSettingsOptions): ScopedSettingsV1 {
  const declared: ReadonlySet<string> = new Set(ids);
  const own = Object.freeze([...ids]);
  const guard = (id?: string): void => {
    if (!current()) {
      throw new ScopedSettingsStaleError();
    }

    if (id !== undefined && !declared.has(id)) {
      throw new ScopedSettingsAccessError();
    }
  };

  const isSecret = (id: string): boolean => {
    const field = form.field(id);
    return field?.kind === 'secret' || field?.sensitive === true;
  };

  /** What a check of one value may depend on: the visible settings of the form that are not secrets (the same a person's own edit sends). */
  const visibleValues = (): Record<string, Json> => {
    const values: Record<string, Json> = {};
    for (const field of form.getSnapshot().fields) {
      // A secret's field holds no value, so it has no entry here.
      if (field.visible && field.value !== undefined) {
        values[field.id] = field.value;
      }
    }

    return values;
  };

  const read = (id: string): ScopedSettingReadV1 => {
    guard(id);
    const field = form.field(id);
    if (field === undefined) {
      throw new ScopedSettingsAccessError();
    }

    // A secret is told as presence only. Nothing of its draft or its stored value is read from the field.
    if (field.kind === 'secret' || field.sensitive) {
      return Object.freeze({ id, secret: true, present: field.secret?.presence === 'set' });
    }

    return Object.freeze({ id, secret: false, value: field.value });
  };

  const answers = (): string =>
    JSON.stringify(
      own.map((id) => {
        const field = form.field(id);
        return field === undefined
          ? null
          : field.kind === 'secret' || field.sensitive
            ? { present: field.secret?.presence === 'set' }
            : (field.value ?? null);
      }),
    );

  return Object.freeze({
    pluginId,
    ids: () => {
      guard();
      return own;
    },
    get: read,
    set: async (id: string, value: unknown): Promise<ScopedSetResultV1> => {
      guard(id);
      const attempt = form.setValue(id, value, { commit: true });
      if (attempt.status === 'refused') {
        return { status: 'refused', message: 'The setting does not take a value now.' };
      }

      // A draft the host did not take stays in the form, so the same value asked again is a noop that still has to be committed.
      const pending =
        attempt.status === 'noop'
          ? form.field(id)?.dirty === true
            ? form.commit(id)
            : undefined
          : attempt.commit;
      if (attempt.status === 'noop' && pending === undefined) {
        return { status: 'unchanged' };
      }

      const result =
        pending === undefined ? { status: 'unchanged' as const } : resultOf(await pending);
      // A write that was answered after the epoch ended is the old plugin's: the host has applied it as the form's, and the plugin is not told it succeeded.
      if (!current()) {
        throw new ScopedSettingsStaleError();
      }

      return result;
    },
    validate: async (id: string, value: unknown) => {
      guard(id);
      // A secret is checked by the host when it is committed; asking about one here would make this a probe of a stored value.
      if (isSecret(id)) {
        throw new ScopedSettingsAccessError();
      }

      const answer = await session.validate(id, value as Json, visibleValues());
      if (!current()) {
        throw new ScopedSettingsStaleError();
      }

      return { valid: answer.valid, message: answer.message ?? '' };
    },
    subscribe: (listener: () => void) => {
      guard();
      // Told only when what `get` would answer for a declared id differs from what it answered last (a value, or whether a secret is held), so a draft being typed into a secret, or into a setting of another page, says nothing.
      let last = answers();
      return form.subscribe(() => {
        if (!current()) {
          return;
        }

        const now = answers();
        if (now !== last) {
          last = now;
          listener();
        }
      });
    },
  });
}
