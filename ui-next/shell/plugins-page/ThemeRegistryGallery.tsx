import { Chip, ErrorBody, LoadingBody, Text } from '@omniviewdev/kit';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useRef, useState } from 'react';
import { REGISTRY_DIRECTORY_KEY } from '../registryDirectory';
import type { CatalogPlugin, RegistryClient, Release, RegistryThemeVariant } from './core/catalog';
import { registryKey, registryReadOptions } from './registry';
import styles from './ThemeRegistryGallery.module.css';

const SWATCHES = [
  ['bg-window', 'Window'],
  ['bg-island', 'Surface'],
  ['fg', 'Text'],
  ['accent', 'Accent'],
  ['link', 'Link'],
] as const;
const HEX_SWATCH = /^#(?:[0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})$/i;

function Colors({ swatches }: { readonly swatches: RegistryThemeVariant['swatches'] }) {
  const colors = SWATCHES.flatMap(([role, label]) => {
    const color = swatches?.[role];
    return color !== undefined && HEX_SWATCH.test(color) ? [{ label, color }] : [];
  });
  if (colors.length === 0) {
    return null;
  }

  return (
    <svg
      className={styles.swatches}
      viewBox={`0 0 ${colors.length * 24} 16`}
      role="img"
      aria-label={colors.map(({ label, color }) => `${label} ${color}`).join(', ')}
    >
      {colors.map(({ label, color }, index) => (
        <rect key={label} x={index * 24} width={24} height={16} fill={color} />
      ))}
    </svg>
  );
}

type ImageProps = {
  readonly pluginID: string;
  readonly release: Release;
  readonly family: string;
  readonly variant: RegistryThemeVariant;
  readonly image: NonNullable<RegistryClient['themeImage']>;
};

function GalleryFailure({ error, retry }: { readonly error: unknown; readonly retry: () => void }) {
  const client = useQueryClient();
  if (parseAppError(error).type !== 'omniview:plugin/selection-changed') {
    return <ErrorBody title="Couldn’t verify the theme preview" onRetry={retry} />;
  }

  return (
    <ErrorBody
      title="This release changed"
      onRetry={() => {
        void client.invalidateQueries({ queryKey: REGISTRY_DIRECTORY_KEY });
        void client.resetQueries({ queryKey: registryKey });
      }}
    />
  );
}

function VerifiedImage({ pluginID, release, family, variant, image }: ImageProps) {
  const query = useQuery({
    ...registryReadOptions,
    gcTime: 0,
    queryKey: [
      ...registryKey,
      'theme-image',
      release.registry_source,
      pluginID,
      release.version,
      release.artifact_checksum,
      family,
      variant.id,
      variant.preview_sha256,
    ],
    queryFn: async ({ signal }) => image(pluginID, release, family, variant, signal),
  });
  if (query.isError) {
    return (
      <GalleryFailure
        error={query.error}
        retry={() => {
          void query.refetch();
        }}
      />
    );
  }

  if (!query.data) {
    return null;
  }

  return <img className={styles.preview} src={query.data} alt={`${variant.name} UI preview`} />;
}

// A large collection can contain 128 previews. Only keep nearby verified PNGs in memory.
function LazyImage(props: ImageProps) {
  const slot = useRef<HTMLDivElement>(null);
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    if (!slot.current) {
      return;
    }

    const observer = new IntersectionObserver(
      ([entry]) => {
        setVisible(entry?.isIntersecting);
      },
      { rootMargin: '320px' },
    );
    observer.observe(slot.current);
    return () => {
      observer.disconnect();
    };
  }, []);
  return (
    <div ref={slot} className={styles.imageSlot}>
      {visible ? <VerifiedImage {...props} /> : null}
    </div>
  );
}

function Variant(props: ImageProps) {
  const { variant } = props;
  const scheme = variant.scheme === 'dark' ? 'Dark' : 'Light';
  return (
    <li className={styles.variant}>
      <h5>
        <Text variant="title">{variant.name}</Text>
      </h5>
      <div className={styles.meta}>
        <Chip>{scheme}</Chip>
        {variant.contrast === 'high' ? <Chip>High contrast</Chip> : null}
      </div>
      <Colors swatches={variant.swatches} />
      <Text tone="muted">Contrast result not provided</Text>
      {variant.warnings > 0 ? (
        <Text tone="muted">
          Registry reports {variant.warnings} accessibility{' '}
          {variant.warnings === 1 ? 'warning' : 'warnings'}
        </Text>
      ) : null}
      <LazyImage {...props} />
    </li>
  );
}

export function ThemeRegistryGallery({
  plugin,
  release,
  read,
  image,
}: {
  readonly plugin: CatalogPlugin;
  readonly release: Release;
  readonly read: NonNullable<RegistryClient['themePresentation']>;
  readonly image: NonNullable<RegistryClient['themeImage']>;
}) {
  const {
    data: theme,
    isPending,
    isError,
    error,
    refetch,
  } = useQuery({
    ...registryReadOptions,
    queryKey: [
      ...registryKey,
      'theme-gallery',
      release.registry_source,
      plugin.id,
      release.version,
      release.artifact_checksum,
    ],
    queryFn: async ({ signal }) => read(plugin.id, release, signal),
  });
  if (isPending) {
    return <LoadingBody label="theme gallery" columns={1} />;
  }

  if (isError) {
    return (
      <GalleryFailure
        error={error}
        retry={() => {
          void refetch();
        }}
      />
    );
  }

  if (!theme?.families?.length) {
    return null;
  }

  const text = (value: string | undefined) => (value === '' ? undefined : value);
  const author =
    text(theme.authors?.join(', ')) ?? text(plugin.author_name) ?? plugin.publisher_name;
  const license = text(theme.license) ?? plugin.license;
  const description = text(theme.description) ?? plugin.description;
  return (
    <section className={styles.gallery} aria-label="Theme gallery">
      <Text as="h3" variant="heading">
        Theme gallery
      </Text>
      {theme.name && theme.name !== plugin.name ? <Text variant="title">{theme.name}</Text> : null}
      {description ? <Text as="p">{description}</Text> : null}
      <div className={styles.meta}>
        {author ? <Text tone="muted">Author: {author}</Text> : null}
        {license ? <Text tone="muted">License: {license}</Text> : null}
      </div>
      {theme.families.map((family) => (
        <div key={family.id} className={styles.family}>
          <div className={styles.meta}>
            <Text as="h4" variant="title">
              {family.name}
            </Text>
            <Chip>{`Contract ${family.contract}`}</Chip>
          </div>
          {family.description ? <Text>{family.description}</Text> : null}
          {family.author && family.author !== author ? (
            <Text tone="muted">Author: {family.author}</Text>
          ) : null}
          <ul className={styles.variants}>
            {family.variants?.map((variant) => (
              <Variant
                key={variant.id}
                pluginID={plugin.id}
                release={release}
                family={family.id}
                variant={variant}
                image={image}
              />
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}
