import {
  Button,
  ErrorBody,
  Field,
  Line,
  LoadingBody,
  SecretInput,
  Stack,
  Text,
  TextInput,
} from '@omniviewdev/kit';
import { Events } from '@omniviewdev/runtime/runtime';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import * as RegistryService from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/registryservice';
import {
  REGISTRIES_CHANGED,
  REGISTRY_DIRECTORY_KEY,
  readRegistryDirectory,
  useRegistryDirectory,
  type ConfiguredRegistry,
} from '../../registryDirectory';
import styles from './PluginRegistrySettings.module.css';
import { useHeldDraft } from '../../useHeldDraft';
import { Question } from '../../Question';

type Edit =
  | { readonly kind: 'registry'; readonly registry?: ConfiguredRegistry }
  | { readonly kind: 'token' | 'clear' | 'remove'; readonly registry: ConfiguredRegistry };

type Commit = (operation: () => Promise<void>) => void;

const SAVING = 'Wait for the current change to finish.';

function RegistryFields({
  registry,
  busy,
  commit,
  close,
}: {
  readonly registry: ConfiguredRegistry | undefined;
  readonly busy: boolean;
  readonly commit: Commit;
  readonly close: () => void;
}) {
  const [name, setName] = useState(registry?.name ?? '');
  const [endpoint, setEndpoint] = useState(registry?.url ?? '');
  const [publicKey, setPublicKey] = useState(registry?.publicKey ?? '');
  useHeldDraft(
    name === (registry?.name ?? '') &&
      endpoint === (registry?.url ?? '') &&
      publicKey === (registry?.publicKey ?? '')
      ? undefined
      : name.trim() === ''
        ? 'Plugin registry'
        : name.trim(),
  );
  const disabled = busy
    ? SAVING
    : name.trim() === '' || endpoint.trim() === ''
      ? 'Enter a name and registry URL.'
      : undefined;
  const save = () => {
    if (disabled === undefined) {
      commit(async () =>
        RegistryService.SaveRegistry(registry?.source ?? '', name, endpoint, publicKey),
      );
    }
  };

  return (
    <Stack gap={8}>
      <Text variant="title">
        {registry === undefined ? 'Add a registry' : `Edit ${registry.name}`}
      </Text>
      <Field label="Registry name" required>
        <TextInput autoFocus value={name} onValueChange={setName} maxLength={80} />
      </Field>
      <Field label="Registry URL" required>
        <TextInput
          value={endpoint}
          onValueChange={setEndpoint}
          maxLength={1024}
          readOnly={registry !== undefined}
          mono
        />
      </Field>
      <Field label="Signing key (optional)">
        <TextInput
          value={publicKey}
          onValueChange={setPublicKey}
          maxLength={64}
          onCommit={save}
          mono
        />
      </Field>
      <Text as="p" tone="muted" variant="caption">
        Use the registry’s hexadecimal Ed25519 public key. Leave it blank to trust Omniview’s
        registry keys.
      </Text>
      <Line gap={8}>
        <Button variant="primary" busy={busy} disabledReason={disabled} onClick={save}>
          Save registry
        </Button>
        <Button disabledReason={busy ? SAVING : undefined} onClick={close}>
          Cancel
        </Button>
      </Line>
    </Stack>
  );
}

function TokenFields({
  registry,
  busy,
  commit,
  close,
}: {
  readonly registry: ConfiguredRegistry;
  readonly busy: boolean;
  readonly commit: Commit;
  readonly close: () => void;
}) {
  const token = useRef('');
  const [changed, setChanged] = useState(false);
  useHeldDraft(changed ? `Token for ${registry.name}` : undefined);
  const clear = () => {
    token.current = '';
    setChanged(false);
  };

  const save = () => {
    if (busy || token.current === '') {
      return;
    }

    const value = token.current;
    clear();
    commit(async () => RegistryService.SetRegistryToken(registry.source, value));
  };

  return (
    <Stack gap={8}>
      <Text variant="title">{`Token for ${registry.name}`}</Text>
      <Field label="Bearer token" required>
        <SecretInput
          data-registry-token=""
          presence={registry.hasToken ? 'set' : 'unset'}
          changed={changed}
          onValueChange={(value) => {
            token.current = value;
            setChanged(value !== '');
          }}
          onCommit={save}
          onRevert={clear}
          disabledReason={busy ? SAVING : undefined}
        />
      </Field>
      <Text as="p" tone="muted" variant="caption">
        Omniview keeps this token in the system keychain. It sends it only to this registry’s API.
      </Text>
      <Line gap={8}>
        <Button
          variant="primary"
          busy={busy}
          disabledReason={busy ? SAVING : changed ? undefined : 'Enter a new token.'}
          onClick={save}
        >
          Save token
        </Button>
        <Button
          disabledReason={busy ? SAVING : undefined}
          onClick={() => {
            clear();
            close();
          }}
        >
          Cancel
        </Button>
      </Line>
    </Stack>
  );
}

export function PluginRegistrySettings({ level }: { readonly level: 'h3' | 'h4' }) {
  const list = useRegistryDirectory(readRegistryDirectory);
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState<Edit | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const active = useRef(false);
  // A typed token does not wait on a page that is left (Settings keeps a page that holds a draft): its editor goes when the page does.
  useLayoutEffect(
    () => () => {
      setEditing((current) => (current?.kind === 'token' ? null : current));
    },
    [],
  );
  useEffect(
    () =>
      Events.On(REGISTRIES_CHANGED, () => {
        void queryClient.invalidateQueries(
          { queryKey: REGISTRY_DIRECTORY_KEY },
          { cancelRefetch: false },
        );
      }),
    [queryClient],
  );

  const section = useRef<HTMLElement>(null);
  const opener = useRef<HTMLButtonElement | undefined>(undefined);
  const edit = (next: Edit | null, trigger?: HTMLButtonElement) => {
    if (next !== null) {
      opener.current = trigger;
    }

    setError('');
    setEditing(next);
  };

  useLayoutEffect(() => {
    if (editing?.kind === 'token') {
      // A saved token stays locked until the user explicitly chooses Replace.
      const target = editing.registry.hasToken ? '[data-ov-slot="action"]' : 'input';
      section.current?.querySelector<HTMLElement>(`[data-registry-token] ${target}`)?.focus();
    } else if (editing === null) {
      // A save can finish after focus has moved elsewhere.
      if (document.activeElement === document.body) {
        opener.current?.focus();
      }

      opener.current = undefined;
    }
  }, [editing]);

  const commit: Commit = (operation) => {
    if (active.current) {
      return;
    }

    active.current = true;
    setBusy(true);
    setError('');
    void operation()
      .then(
        async () => {
          edit(null);
          await queryClient.invalidateQueries(
            { queryKey: REGISTRY_DIRECTORY_KEY },
            { cancelRefetch: false },
          );
        },
        (failure: unknown) => {
          setError(
            failure instanceof Error
              ? failure.message
              : 'Couldn’t save the registry change. Try again.',
          );
        },
      )
      .finally(() => {
        active.current = false;
        setBusy(false);
      });
  };

  const removing = editing?.kind === 'remove';
  const confirmation = removing || editing?.kind === 'clear' ? editing.registry : undefined;
  const disabled = busy ? SAVING : undefined;
  const canStoreTokens = list.data?.canStoreTokens === true;

  return (
    <section ref={section} className={styles.section} aria-label="Plugin registries">
      <Stack gap={8}>
        <Text as={level} variant="title">
          Plugin registries
        </Text>
        <Text as="p" tone="muted" variant="caption">
          Browse public and private plugin catalogs. Select a registry in Plugins → Registry.
        </Text>
        {list.isPending ? (
          <LoadingBody label="plugin registries" columns={1} />
        ) : list.data === undefined ? (
          <ErrorBody
            title="Couldn’t load plugin registries"
            onRetry={() => {
              void list.refetch();
            }}
          />
        ) : (
          <>
            <ul className={styles.registries}>
              {list.data.registries.map((registry) => (
                <li key={registry.id} className={styles.registry}>
                  <Text variant="title">{registry.name}</Text>
                  <Text as="p" tone="muted" variant="caption" data-ov-selectable="">
                    {registry.url}
                  </Text>
                  <Text as="p" tone="muted" variant="caption">
                    {registry.builtin
                      ? 'Built-in registry'
                      : registry.hasToken
                        ? 'Token saved in system keychain'
                        : 'No token'}
                  </Text>
                  {registry.builtin ? null : (
                    <div className={styles.actions}>
                      <Button
                        size="row"
                        disabledReason={disabled}
                        onClick={(event) => {
                          edit({ kind: 'registry', registry }, event.currentTarget);
                        }}
                      >
                        Edit registry
                      </Button>
                      <Button
                        size="row"
                        disabledReason={
                          disabled ?? (canStoreTokens ? undefined : 'No system keychain available.')
                        }
                        onClick={(event) => {
                          edit({ kind: 'token', registry }, event.currentTarget);
                        }}
                      >
                        {registry.hasToken ? 'Replace token' : 'Set token'}
                      </Button>
                      {registry.hasToken ? (
                        <Button
                          size="row"
                          disabledReason={disabled}
                          onClick={() => {
                            edit({ kind: 'clear', registry });
                          }}
                        >
                          Remove token
                        </Button>
                      ) : null}
                      <Button
                        size="row"
                        tone="danger"
                        variant="ghost"
                        disabledReason={disabled}
                        onClick={() => {
                          edit({ kind: 'remove', registry });
                        }}
                      >
                        Remove registry
                      </Button>
                    </div>
                  )}
                </li>
              ))}
            </ul>
            <div>
              <Button
                icon="plus"
                disabledReason={disabled}
                onClick={(event) => {
                  edit({ kind: 'registry' }, event.currentTarget);
                }}
              >
                Add registry
              </Button>
            </div>
          </>
        )}
        {editing?.kind === 'registry' ? (
          <RegistryFields
            key={editing.registry?.id ?? 'new'}
            registry={editing.registry}
            busy={busy}
            commit={commit}
            close={() => {
              edit(null);
            }}
          />
        ) : null}
        {editing?.kind === 'token' ? (
          <TokenFields
            key={editing.registry.id}
            registry={editing.registry}
            busy={busy}
            commit={commit}
            close={() => {
              edit(null);
            }}
          />
        ) : null}
        {confirmation === undefined && error !== '' ? (
          <div role="alert">
            <Text>{error}</Text>
          </div>
        ) : null}
        {confirmation === undefined ? null : (
          <Question
            of="registry"
            title={
              removing
                ? `Remove ${confirmation.name}?`
                : `Remove the token for ${confirmation.name}?`
            }
            message={
              removing
                ? 'Omniview will remove this registry and its saved token. Installed plugins keep their source and won’t switch registries.'
                : 'Omniview will erase this token from the system keychain. This registry may require a new token.'
            }
            confirmLabel={removing ? 'Remove registry' : 'Remove token'}
            tone="danger"
            busy={busy}
            error={error === '' ? undefined : error}
            onCancel={() => {
              edit(null);
            }}
            onConfirm={() => {
              commit(async () =>
                removing
                  ? RegistryService.RemoveRegistry(confirmation.source)
                  : RegistryService.SetRegistryToken(confirmation.source, ''),
              );
            }}
          />
        )}
      </Stack>
    </section>
  );
}
