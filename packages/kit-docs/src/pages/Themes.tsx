import { useMemo, useState } from 'react';
import { Button, Chip, ThemeCatalog, ThemeGallery, type ThemeId } from '@omniviewdev/kit';
import type { ThemeFacts, ThemesFile } from '../../scripts/foundations';
import { setAppearance, useAppearance } from '../appearance';
import { useAnchor, useArrival } from '../arrival';
import { CopyButton } from '../CopyButton';
import { usePageData } from '../data';
import { anchorName, anchors } from '../links';
import { useLocation } from '../router';
import { Section } from '../Section';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';

/** How many themes the gallery draws at once: two are for comparing. */
const MAX_SHOWN = 2;

/** A window of the theme in a few bars, painted by the theme itself: the element carries `data-ov-theme`, so the tokens inside it are that theme's. */
function Preview({ id }: { id: string }) {
  return (
    <div className="theme-preview" data-ov-theme={id} aria-hidden="true">
      <div className="mini-rail">
        <i />
        <i />
        <i />
      </div>
      <div className="mini-island">
        <span className="mini-title" />
        <span className="mini-line" />
        <span className="mini-line short" />
        <div className="mini-row">
          <span className="mini-button" />
          <span className="mini-dot" data-tone="success" />
          <span className="mini-dot" data-tone="warning" />
          <span className="mini-dot" data-tone="error" />
          <span className="mini-link" />
        </div>
      </div>
    </div>
  );
}

type TileProps = { theme: ThemeFacts; applied: boolean; shown: boolean; onShow: () => void };

function Tile({ theme, applied, shown, onShow }: TileProps) {
  const { stats } = theme;
  const snippet = `data-ov-theme="${theme.id}"`;
  return (
    <li id={anchors.theme(theme.id)} className="theme-tile" data-applied={applied ? '' : undefined}>
      <Preview id={theme.id} />
      <div className="theme-body">
        <h3>
          {theme.name}
          <Chip size="small" tone={theme.scheme === 'dark' ? 'muted' : 'info'}>
            {theme.scheme}
          </Chip>
          {theme.contrast === 'high' && (
            <Chip size="small" tone="warning">
              high contrast
            </Chip>
          )}
        </h3>
        <dl className="theme-stats">
          <div>
            <dt>Text</dt>
            <dd>{stats.text.toFixed(1)}:1</dd>
          </div>
          <div>
            <dt>Muted</dt>
            <dd>{stats.muted.toFixed(1)}:1</dd>
          </div>
          <div>
            <dt>On accent</dt>
            <dd>{stats.onAccent.toFixed(1)}:1</dd>
          </div>
        </dl>
        <p className="muted theme-checks">
          {stats.passing} of {stats.checks} contrast checks pass
          {stats.exempt ? `, ${stats.exempt} exempt` : ''}.
        </p>
        <p className="icon-snippet">
          <code>{snippet}</code>
          <CopyButton text={snippet} label={`Copy ${snippet}`} />
        </p>
        <div className="theme-actions">
          <Button
            size="compact"
            variant={applied ? 'primary' : 'secondary'}
            pressed={applied}
            onClick={() => setAppearance({ theme: theme.id as ThemeId })}
          >
            {applied ? 'Applied to site' : 'Apply to site'}
          </Button>
          <Button size="compact" variant="ghost" pressed={shown} onClick={onShow}>
            {shown ? 'In the gallery' : 'Show in gallery'}
          </Button>
        </div>
      </div>
    </li>
  );
}

function Browser({ file }: { file: ThemesFile }) {
  const appearance = useAppearance();
  const { hash } = useLocation();
  const named = anchorName(hash, 'theme-');
  const catalog = useMemo(() => new ThemeCatalog(), []);
  const [shown, setShown] = useState<string[]>([
    file.themes.some(({ id }) => id === named) ? named! : appearance.theme,
  ]);
  const [seen, setSeen] = useState(hash);

  // A link to a theme puts it in the gallery.
  if (hash !== seen) {
    setSeen(hash);
    if (named !== undefined && file.themes.some(({ id }) => id === named) && !shown.includes(named))
      setShown([...shown, named].slice(-MAX_SHOWN));
  }
  useAnchor(true);

  const toggle = (id: string) =>
    setShown(
      shown.includes(id) ? shown.filter((entry) => entry !== id) : [...shown, id].slice(-MAX_SHOWN),
    );

  return (
    <>
      <ul className="theme-tiles" role="list">
        {file.themes.map((theme) => (
          <Tile
            key={theme.id}
            theme={theme}
            applied={appearance.theme === theme.id}
            shown={shown.includes(theme.id)}
            onShow={() => toggle(theme.id)}
          />
        ))}
      </ul>
      <Section id="gallery" title="Gallery">
        <p className="section-intro">
          The sample workspace of Kit, in the themes you show: pick a second one to compare them
          side by side. Each is drawn in a scope of its own, so the site keeps its theme.
        </p>
        {shown.length === 0 && (
          <p className="inline-status" role="status">
            Show a theme in the gallery to see it here.
          </p>
        )}
        <div className="gallery-grid" data-count={shown.length}>
          {shown.map((id) => {
            const definition = catalog.getDefinition(id);
            const theme = file.themes.find((entry) => entry.id === id);
            return definition && theme ? (
              <div key={id} className="gallery-pane">
                <h3>{theme.name}</h3>
                <div className="gallery-scroll">
                  <ThemeGallery definition={definition} label={`${theme.name} theme gallery`} />
                </div>
              </div>
            ) : null;
          })}
        </div>
      </Section>
    </>
  );
}

export default function Themes({ nav, page, section }: PageProps) {
  useArrival();
  const data = usePageData<ThemesFile>('foundations/themes.json', nav.revision);
  return (
    <article className="doc site-page" data-wide>
      <PageHead section={section} title={page.label} summary={page.description} />
      <PageData result={data}>{(file) => <Browser file={file} />}</PageData>
    </article>
  );
}
