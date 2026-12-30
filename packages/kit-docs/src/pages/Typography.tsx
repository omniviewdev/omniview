import { useMemo, useState } from 'react';
import { Button, Slider } from '@omniviewdev/kit';
import type { ScalesFile, TokensFile } from '../../scripts/foundations';
import { useAppearance } from '../appearance';
import { useAnchor, useArrival } from '../arrival';
import { usePageData } from '../data';
import { PageToc } from '../PageToc';
import { Section } from '../Section';
import { PageData } from './PageData';
import { PageHead } from './PageHead';
import type { PageProps } from './types';

/** The sections of the page, which the table of contents lists. */
const toc = [
  { id: 'fonts', label: 'Fonts' },
  { id: 'type', label: 'Type ramp' },
  { id: 'spacing', label: 'Spacing' },
  { id: 'radii', label: 'Radii' },
  { id: 'shadows', label: 'Shadows' },
  { id: 'motion', label: 'Motion' },
  { id: 'density', label: 'Density' },
] as const;

const SAMPLE = 'The quick brown fox jumps over the lazy dog';

/** `lh-N` is the size times the text scale, rounded to whole pixels, so that rows stay on the pixel grid at every text size. */
const lineHeightAt = (lineHeight: number, scale: number) => Math.round(lineHeight * scale);

const pixels = (value: number) => `${Number(value.toFixed(2))}px`;

function Fonts({ file }: { file: ScalesFile }) {
  return (
    <Section id="fonts" title="Fonts">
      <div className="font-cards">
        <div className="font-card">
          <p className="font-sample" style={{ fontFamily: 'var(--ov-font-ui)' }}>
            {SAMPLE}
          </p>
          <p>
            <strong>Interface</strong> <code>--ov-font-ui</code>
          </p>
          <p className="muted">
            <code>{file.fonts.ui}</code>
          </p>
        </div>
        <div className="font-card">
          <p className="font-sample" style={{ fontFamily: 'var(--ov-font-code)' }}>
            {SAMPLE}
          </p>
          <p>
            <strong>Code</strong> <code>--ov-font-code</code>
          </p>
          <p className="muted">
            <code>{file.fonts.code}</code>
          </p>
        </div>
      </div>
      <p className="muted">
        Every text turns contextual alternates off (
        <code>font-feature-settings: {file.fonts.features}</code>, <code>--ov-font-features</code>):
        a name reads as it is stored, and <code>-&gt;</code> stays two characters.
      </p>
    </Section>
  );
}

function TypeRamp({ file }: { file: ScalesFile }) {
  const { textSize } = useAppearance();
  const [index, setIndex] = useState(
    Math.max(
      file.textSizes.findIndex(({ id }) => id === textSize),
      0,
    ),
  );
  const size = file.textSizes[index] ?? file.textSizes[0]!;
  const labels = useMemo(() => file.textSizes.map(({ id }) => `${id}%`), [file]);

  return (
    <Section
      id="type"
      title="Type ramp"
      tools={
        <div className="size-control">
          <Slider
            label="Text size"
            value={index}
            min={0}
            max={file.textSizes.length - 1}
            step={1}
            stopLabels={labels}
            onValueChange={setIndex}
            onCommit={setIndex}
          />
        </div>
      }
    >
      <p className="section-intro">
        The type scale is closed: {file.fontSizes.map((value) => `${value}`).join(', ')} px for
        sizes and {file.lineHeights.join(', ')} px for line heights, at text size 100%. Text size
        scales them all by one number, and line heights are rounded to whole pixels. Weights are 400
        and 600.
      </p>
      <div className="ramp" role="table" aria-label={`Text variants at ${size.id}%`}>
        {file.variants.map((variant) => (
          <div className="ramp-row" role="row" key={variant.name}>
            <div role="cell" className="ramp-name">
              <strong>{variant.name}</strong>
              <code>
                fs-{variant.size} / lh-{variant.lineHeight} · {variant.weight}
              </code>
            </div>
            <div
              role="cell"
              className="ramp-sample"
              style={{
                fontSize: variant.size * size.scale,
                lineHeight: `${lineHeightAt(variant.lineHeight, size.scale)}px`,
                fontWeight: variant.weight,
              }}
            >
              {variant.name === 'heading' ? 'Deployment history' : SAMPLE}
            </div>
            <div role="cell" className="ramp-px">
              {pixels(variant.size * size.scale)} / {lineHeightAt(variant.lineHeight, size.scale)}px
            </div>
          </div>
        ))}
      </div>
      <div className="scale-tables">
        <table className="scale-table">
          <caption>Sizes at {size.id}%</caption>
          <tbody>
            {file.fontSizes.map((value) => (
              <tr key={value}>
                <th scope="row">
                  <code>--ov-fs-{value}</code>
                </th>
                <td>{pixels(value * size.scale)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <table className="scale-table">
          <caption>Line heights at {size.id}%</caption>
          <tbody>
            {file.lineHeights.map((value) => (
              <tr key={value}>
                <th scope="row">
                  <code>--ov-lh-{value}</code>
                </th>
                <td>{lineHeightAt(value, size.scale)}px</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Section>
  );
}

function Spacing({ file }: { file: ScalesFile }) {
  return (
    <Section id="spacing" title="Spacing">
      <p className="section-intro">
        The steps are the only spacing Kit uses, as <code>gap</code> and <code>pad</code> of a
        Stack, in padding and in margins. The bars are drawn ten times as wide as the step.
      </p>
      <table className="spacing-table">
        <tbody>
          {file.spacing.map(({ step, token, note }) => (
            <tr key={step}>
              <th scope="row">
                <code>{token}</code>
              </th>
              <td className="step">{step}px</td>
              <td className="bar-cell">
                <span className="bar" style={{ width: step * 10 }} />
              </td>
              <td className="note">{note}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Section>
  );
}

function Radii({
  file,
  tokens,
  labels,
}: {
  file: ScalesFile;
  tokens: TokensFile;
  labels: ReadonlyMap<string, string>;
}) {
  const owners = useMemo(
    () =>
      new Map(
        tokens.groups
          .flatMap(({ tokens: members }) => members)
          .map(({ name, usedBy }) => [name, usedBy] as const),
      ),
    [tokens],
  );
  return (
    <Section id="radii" title="Radii">
      <p className="section-intro">
        A corner radius belongs to the kind of part that has it, so that the corners of a control, a
        tab and a popup stay in step wherever they are used.
      </p>
      <ul className="radii" role="list">
        {file.radii.map(({ role, value, token }) => {
          const used = owners.get(token) ?? [];
          return (
            <li key={role}>
              <span
                className="radius-tile"
                style={{ borderRadius: `var(${token})` }}
                aria-hidden="true"
              />
              <strong>{role}</strong>
              <code>{token}</code>
              <span>{value}</span>
              <small className="muted">
                {used.length === 0
                  ? 'No part reads it.'
                  : `${used
                      .slice(0, 4)
                      .map((part) => labels.get(part) ?? part)
                      .join(', ')}${used.length > 4 ? ` and ${used.length - 4} more` : ''}`}
              </small>
            </li>
          );
        })}
      </ul>
    </Section>
  );
}

function Shadows({ file }: { file: ScalesFile }) {
  return (
    <Section id="shadows" title="Shadows">
      <p className="section-intro">
        Elevation is two shadows, and their ink is the theme's <code>--ov-shadow-color</code>.
      </p>
      <ul className="shadows" role="list">
        {file.shadows.map(({ role, token, value }) => (
          <li key={role}>
            <span
              className="shadow-tile"
              style={{ boxShadow: `var(${token})` }}
              aria-hidden="true"
            />
            <strong>{role}</strong>
            <code>{token}</code>
            <small className="muted">
              <code>{value}</code>
            </small>
          </li>
        ))}
      </ul>
    </Section>
  );
}

function Motion({ file }: { file: ScalesFile }) {
  const [moved, setMoved] = useState(false);
  return (
    <Section
      id="motion"
      title="Motion"
      tools={
        <Button variant="ghost" size="compact" icon="play" onClick={() => setMoved(!moved)}>
          Play
        </Button>
      }
    >
      <p className="section-intro">
        A part that moves uses these two, so that under reduced motion every duration is 0 ms and
        nothing runs.
      </p>
      <div className="motion-track" aria-hidden="true">
        <span className="motion-dot" data-moved={moved ? '' : undefined} />
      </div>
      <table className="scale-table motion-table">
        <tbody>
          {file.durations.map(({ role, ms, token }) => (
            <tr key={token}>
              <th scope="row">
                <code>{token}</code>
              </th>
              <td>{ms} ms</td>
              <td className="muted">
                How long a part takes to follow the pointer inside itself ({role}).
              </td>
            </tr>
          ))}
          {file.easings.map(({ role, value, token }) => (
            <tr key={token}>
              <th scope="row">
                <code>{token}</code>
              </th>
              <td colSpan={2}>
                <code>{value}</code> <span className="muted">({role})</span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Section>
  );
}

function Density({ file }: { file: ScalesFile }) {
  const height = (token: string, density: string) =>
    file.rows.find((row) => row.token === token)?.values[density] ?? 0;
  const headerHeight = (density: string) => height('--ov-table-header-height', density);
  return (
    <Section id="density" title="Density">
      <p className="section-intro">
        Density changes the rows of lists and tables only: controls, icons, chrome and type keep
        their sizes. A control is always {file.controlHeight}px.
      </p>
      <div className="density-demo">
        {file.densities.map((density) => (
          <div key={density} className="density-card">
            <h3>
              {density[0]!.toUpperCase() + density.slice(1)}
              {density === file.defaultDensity ? <small> default</small> : null}
            </h3>
            <div className="mock-table" role="img" aria-label={`Rows at ${density} density`}>
              <div className="mock-head" style={{ height: headerHeight(density) }}>
                Name
              </div>
              {['frontend', 'backend', 'worker', 'scheduler'].map((name) => (
                <div
                  key={name}
                  className="mock-row"
                  style={{ height: height('--ov-row-height', density) }}
                >
                  {name}
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
      <div
        className="density-scroll"
        role="region"
        aria-label="Row heights by density"
        tabIndex={0}
      >
        <table className="scale-table density-table">
          <thead>
            <tr>
              <th scope="col">Token</th>
              {file.densities.map((density) => (
                <th key={density} scope="col">
                  {density}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {file.rows.map(({ token, values }) => (
              <tr key={token}>
                <th scope="row">
                  <code>{token}</code>
                </th>
                {file.densities.map((density) => (
                  <td key={density}>{values[density]}px</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Section>
  );
}

function Scales({
  file,
  tokens,
  labels,
}: {
  file: ScalesFile;
  tokens: TokensFile;
  labels: ReadonlyMap<string, string>;
}) {
  useAnchor(true);
  return (
    <>
      <Fonts file={file} />
      <TypeRamp file={file} />
      <Spacing file={file} />
      <Radii file={file} tokens={tokens} labels={labels} />
      <Shadows file={file} />
      <Motion file={file} />
      <Density file={file} />
    </>
  );
}

export default function Typography({ nav, page, section, placements }: PageProps) {
  useArrival();
  const scales = usePageData<ScalesFile>('foundations/scales.json', nav.revision);
  const tokens = usePageData<TokensFile>('foundations/tokens.json', nav.revision);
  const labels = useMemo(
    () => new Map([...placements].map(([part, { label }]) => [part, label])),
    [placements],
  );
  // The radii name the parts that read them, which is in the token file: the page waits for both.
  const both =
    scales && tokens
      ? 'error' in scales
        ? scales
        : 'error' in tokens
          ? tokens
          : { data: { scales: scales.data, tokens: tokens.data } }
      : undefined;
  return (
    <>
      <article className="doc site-page">
        <PageHead section={section} title={page.label} summary={page.description} />
        <PageData result={both}>
          {({ scales: file, tokens: tokenFile }) => (
            <Scales file={file} tokens={tokenFile} labels={labels} />
          )}
        </PageData>
      </article>
      <PageToc items={toc} />
    </>
  );
}
