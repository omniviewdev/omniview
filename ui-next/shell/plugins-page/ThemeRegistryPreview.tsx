import { Button, Field, Select, Stack, Text, useTheme } from '@omniviewdev/kit';
import type { CompileThemeFamily } from '@omniviewdev/kit/theme';
import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useRef, useState } from 'react';
import { PreviewRegistryTheme } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/themeservice';
import {
  RegistryThemeAdmissionError,
  useRegistryThemePreview,
  type RegistryThemePreviewSession,
} from '../../registryThemePreview';
import { availableRelease, channelOf, type CatalogPlugin, type Release } from './core/catalog';

async function readPreview(
  id: string,
  release: Release,
  signal: AbortSignal,
): Promise<readonly CompileThemeFamily[]> {
  signal.throwIfAborted();
  const call = PreviewRegistryTheme(id, {
    version: release.version,
    channel: channelOf(release),
    registrySource: release.registry_source,
    artifactChecksum: release.artifact_checksum,
  });
  const cancel = () => {
    void call.cancel().catch(() => undefined);
  };

  signal.addEventListener('abort', cancel, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', cancel);
  }
}

function previewFailure(error: unknown): string {
  if (error instanceof RegistryThemeAdmissionError) {
    return 'This theme did not pass Omniview’s color checks.';
  }

  switch (parseAppError(error).type) {
    case 'omniview:plugin/selection-changed':
      return 'The registry package changed. Refresh the listing before trying it.';
    case 'omniview:plugin/verification-failed':
      return 'Verification failed. Omniview did not preview this package.';
    case 'omniview:settings/invalid-config':
      return 'Check the signing key for this registry.';
    case 'omniview:resource/forbidden':
      return 'Open the registry in a local Omniview window to try this theme.';
    case 'omniview:validation':
      return 'This release is not a valid data-only theme package or exceeds the preview size limit.';
    default:
      return 'Couldn’t download the theme. Try again.';
  }
}

function PreviewControl({
  id,
  release,
  selection,
  session,
}: {
  readonly id: string;
  readonly release: Release;
  readonly selection: string;
  readonly session: RegistryThemePreviewSession;
}) {
  const { activeTheme } = useTheme();
  const [working, setWorking] = useState(false);
  const [error, setError] = useState<string>();
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => request.current?.abort(), []);

  const active = session.current?.key === selection ? session.current : undefined;
  const disabledReason =
    availableRelease(release) && release.registry_source !== ''
      ? undefined
      : 'No verified theme release for this platform.';
  const start = async () => {
    if (request.current !== undefined || disabledReason !== undefined) {
      return;
    }

    const pending = new AbortController();
    request.current = pending;
    setError(undefined);
    setWorking(true);
    try {
      await session.tryTheme(
        selection,
        {
          scheme: activeTheme.scheme,
          highContrast: matchMedia('(prefers-contrast: more)').matches,
        },
        pending.signal,
        async (signal) => readPreview(id, release, signal),
      );
    } catch (failure) {
      if (!pending.signal.aborted) {
        setError(previewFailure(failure));
      }
    } finally {
      if (request.current === pending) {
        request.current = undefined;
        setWorking(false);
      }
    }
  };

  return (
    <Stack gap={8}>
      <Stack direction="row" align="center" gap={8}>
        <Button
          icon="paintbrush"
          size="row"
          busy={working}
          disabledReason={active ? undefined : disabledReason}
          onClick={
            active
              ? session.close
              : () => {
                  void start();
                }
          }
        >
          {active ? 'Close preview' : 'Try theme'}
        </Button>
        {working ? (
          <Button
            size="row"
            onClick={() => {
              request.current?.abort();
              request.current = undefined;
              setWorking(false);
            }}
          >
            Cancel
          </Button>
        ) : null}
        {active ? (
          <span role="status">
            <Text tone="muted">Preview only · not saved</Text>
          </span>
        ) : null}
      </Stack>
      {active && active.variants.length > 1 ? (
        <Field label="Preview variant" layout="stacked">
          <Select
            value={active.variant.id}
            onValueChange={(variant) => {
              session.chooseVariant(selection, variant);
            }}
            options={active.variants.map((variant) => ({
              value: variant.id,
              label: `${variant.family!.name} · ${variant.name} · ${variant.scheme}${variant.contrast === 'high' ? ' · high contrast' : ''}`,
            }))}
          />
        </Field>
      ) : null}
      {error ? (
        <div role="alert">
          <Text>{error}</Text>
        </div>
      ) : null}
    </Stack>
  );
}

export function ThemeRegistryPreview({
  listing,
  release,
}: {
  readonly listing: CatalogPlugin;
  readonly release: Release;
}) {
  const session = useRegistryThemePreview();
  const capabilities = release.capabilities ?? listing.capabilities;
  if (
    !session ||
    !capabilities?.includes('themes') ||
    capabilities.some((capability) => capability !== 'themes' && capability !== 'visuals')
  ) {
    return null;
  }

  const selection = JSON.stringify([
    listing.id,
    release.registry_source,
    release.version,
    channelOf(release),
    release.artifact_checksum,
  ]);
  return (
    <PreviewControl
      key={selection}
      id={listing.id}
      release={release}
      selection={selection}
      session={session}
    />
  );
}
