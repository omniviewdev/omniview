import { Button, Disclosure, Field, Select, TextInput } from '@omniviewdev/kit';
import {
  inspectContrastPair,
  type ColorRole,
  type CompileThemeFamily,
  type CompiledThemeDefinition,
  type ContrastFinding,
  type ContrastPair,
  type ThemeCompileContext,
  type ThemeCompileResult,
} from '@omniviewdev/kit/theme';
import { useId, useMemo, useState } from 'react';
import { ThemeColorField } from './ThemeColorField';
import {
  fixRoleLightness,
  paletteReference,
  roleGroups,
  rolePairs,
  roleSource,
  withRoleColor,
  type DraftEdits,
} from './themeDraft';
import styles from './CustomizeThemes.module.css';

type RoleData = {
  readonly family: CompileThemeFamily;
  readonly variant: CompileThemeFamily['variants'][number];
  readonly result: ThemeCompileResult;
  readonly definition: CompiledThemeDefinition;
  readonly resolveParent: NonNullable<ThemeCompileContext['resolveParent']>;
  readonly edits: DraftEdits;
};

function findingsOf(result: ThemeCompileResult) {
  const findings = new Map<string, ContrastFinding>();
  for (const finding of result.report.warnings) {
    findings.set(finding.id, finding);
  }

  if (!result.ok) {
    for (const error of result.errors) {
      if (error.code === 'contrast_failed') {
        findings.set(error.finding.id, error.finding);
      }
    }
  }

  return findings;
}

function RoleContrast({
  role,
  definition,
  findings,
  onFix,
  disabledReason,
}: {
  readonly role: ColorRole;
  readonly definition: CompiledThemeDefinition;
  readonly findings: ReadonlyMap<string, ContrastFinding>;
  readonly onFix: (pair: ContrastPair) => void;
  readonly disabledReason: string | undefined;
}) {
  const pairs = rolePairs(role).flatMap((pair) => {
    const reading = inspectContrastPair(definition, pair);
    return reading ? [{ pair, reading, finding: findings.get(pair.id) }] : [];
  });
  const vision = [...findings.values()].flatMap((finding) => {
    if (
      finding.kind !== 'distance' ||
      (finding.foreground !== role && finding.background !== role)
    ) {
      return [];
    }

    const suffix = /@(protanopia|deuteranopia|tritanopia)$/.exec(finding.id);
    return suffix ? [{ finding, simulation: suffix[1] }] : [];
  });
  if (pairs.length === 0) {
    return <p className={styles.note}>No contrast pairs use this role.</p>;
  }

  pairs.sort(
    (a, b) =>
      Number(b.finding?.level === 'error') - Number(a.finding?.level === 'error') ||
      Number(Boolean(b.finding)) - Number(Boolean(a.finding)),
  );
  return (
    <div className={styles.contrast}>
      <strong>Contrast</strong>
      <p className={styles.note}>
        WCAG 2 sets pass or fail. APCA Lc and color vision results are advisory.
      </p>
      <ul className={styles.pairList}>
        {pairs.map(({ pair, reading, finding }) => {
          const label = `${pair.foreground} / ${pair.background}`;
          const unit = pair.kind === 'ratio' ? ':1' : '';
          const measure =
            reading.measured === null
              ? 'Cannot measure'
              : `${pair.kind === 'ratio' ? 'WCAG ' : 'ΔE '}${reading.measured.toFixed(2)}${unit}`;
          const requirement =
            reading.policy.level === 'info' ? 'Exempt' : `Needs ${reading.policy.min}${unit}`;
          const status =
            finding?.level === 'error'
              ? 'Error'
              : finding
                ? 'Warning'
                : reading.policy.level === 'info'
                  ? ''
                  : 'Pass';
          return (
            <li key={pair.id} className={styles.pair}>
              <span>{label}</span>
              <span className={styles.note}>
                {measure} · {requirement}
                {status ? ` · ${status}` : ''}
                {reading.apca === null ? '' : ` · APCA Lc ${reading.apca.toFixed(1)}`}
              </span>
              {finding && pair.kind === 'ratio' && reading.policy.level !== 'info' ? (
                <Button
                  size="row"
                  variant="ghost"
                  description={`${label} · ${requirement}`}
                  disabledReason={disabledReason}
                  onClick={() => {
                    onFix(pair);
                  }}
                >
                  Fix lightness
                </Button>
              ) : null}
            </li>
          );
        })}
        {vision.map(({ finding, simulation }) => (
          <li className={styles.pair} key={finding.id}>
            {finding.foreground} / {finding.background}
            <span className={styles.note}>
              {simulation} · ΔE {finding.measured?.toFixed(1)} · Target {finding.min}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function RoleDetail({
  data,
  role,
  id,
  findings,
}: {
  readonly data: RoleData;
  readonly role: ColorRole;
  readonly id: string;
  readonly findings: ReadonlyMap<string, ContrastFinding>;
}) {
  const { family, variant, result, definition, resolveParent, edits } = data;
  const [fixMessage, setFixMessage] = useState('');
  const source = definition.report.roles[role];
  const color = definition.colors[role];
  const inputKey = `role:${variant.id}:${role}`;
  const invalid = edits.invalid.get(inputKey);
  const link = source?.kind === 'authored' ? (source.paletteKey ?? '') : '';
  const palette = Object.keys(family.palette ?? {}).sort();
  const disabledReason = edits.disabledReason;

  return (
    <div className={styles.roleDetail} id={id}>
      <ThemeColorField
        label={`Color for ${role}`}
        value={invalid ?? color}
        resolved={color}
        invalid={invalid !== undefined}
        disabledReason={disabledReason}
        onChange={(text) => {
          setFixMessage('');
          edits.color(inputKey, text, (current, hex) =>
            withRoleColor(current, variant.id, role, hex),
          );
        }}
        onRevert={() => {
          edits.color(inputKey, color);
        }}
      />
      {palette.length > 0 ? (
        <Field label={`Palette for ${role}`} layout="stacked" disabledReason={disabledReason}>
          <Select
            value={link}
            onValueChange={(value) => {
              setFixMessage('');
              edits.color(inputKey, color, (current) =>
                withRoleColor(
                  current,
                  variant.id,
                  role,
                  value ? paletteReference(value) : (color as `#${string}`),
                ),
              );
            }}
            options={[
              { value: '', label: 'No palette link' },
              ...palette.map((name) => ({ value: name, label: name })),
            ]}
          />
        </Field>
      ) : null}
      {source?.kind === 'authored' && variant.extends ? (
        <Button
          size="row"
          variant="ghost"
          disabledReason={disabledReason}
          onClick={() => {
            setFixMessage('');
            edits.color(inputKey, color, (current) =>
              withRoleColor(current, variant.id, role, undefined),
            );
          }}
        >
          Reset role
        </Button>
      ) : null}
      <RoleContrast
        role={role}
        definition={definition}
        findings={findings}
        disabledReason={disabledReason}
        onFix={(pair) => {
          const fixed = fixRoleLightness(
            family,
            variant.id,
            role,
            pair,
            result,
            definition,
            resolveParent,
          );
          if (fixed === undefined) {
            setFixMessage(
              'No lightness adjustment fixes this pair without new contrast errors. Try changing its other color or the opacity.',
            );
          } else {
            edits.color(inputKey, fixed, (current, hex) =>
              withRoleColor(current, variant.id, role, hex),
            );
            setFixMessage(
              link
                ? 'Adjusted lightness and removed this role’s palette link.'
                : 'Adjusted lightness.',
            );
          }
        }}
      />
      <p className={styles.note} role="status">
        {fixMessage}
      </p>
    </div>
  );
}

export function ThemeRoles(data: RoleData) {
  const { definition, result, variant, edits } = data;
  const [search, setSearch] = useState('');
  const [activeRole, setActiveRole] = useState<ColorRole>();
  const ids = useId();
  const query = search.trim().toLowerCase();
  const groups = roleGroups.flatMap(([group, roles]) => {
    const shown = group.includes(query) ? roles : roles.filter((role) => role.includes(query));
    return shown.length ? [{ group, roles: shown }] : [];
  });
  const findings = useMemo(() => findingsOf(result), [result]);
  const levels = useMemo(() => {
    const roles = new Map<ColorRole, 'Error' | 'Warning'>();
    for (const finding of findings.values()) {
      for (const role of [finding.foreground, finding.background]) {
        if (roles.get(role) !== 'Error') {
          roles.set(role, finding.level === 'error' ? 'Error' : 'Warning');
        }
      }
    }

    return roles;
  }, [findings]);

  return (
    <div className={styles.roles}>
      <Field label="Search roles" layout="stacked">
        <TextInput value={search} onValueChange={setSearch} placeholder="Find a color role" />
      </Field>
      {groups.length === 0 ? (
        <p className={styles.note} role="status">
          No color roles match.
        </p>
      ) : null}
      {groups.map(({ group, roles }) => (
        <Disclosure
          key={`${group}:${query !== ''}`}
          title={group[0].toUpperCase() + group.slice(1)}
          count={roles.length}
          defaultOpen={query !== '' || group === 'accent'}
        >
          <ul className={styles.rolesList}>
            {roles.map((role) => {
              const open = activeRole === role;
              const id = `${ids}-${role}`;
              const mark = `${id}-source`;
              const level = edits.invalid.has(`role:${variant.id}:${role}`)
                ? 'Invalid color'
                : levels.get(role);
              return (
                <li key={role}>
                  <button
                    type="button"
                    tabIndex={0}
                    className={styles.role}
                    aria-label={role}
                    aria-describedby={mark}
                    aria-expanded={open}
                    aria-controls={open ? id : undefined}
                    onClick={() => {
                      setActiveRole(open ? undefined : role);
                    }}
                  >
                    <svg aria-hidden="true" className={styles.swatch} viewBox="0 0 16 16">
                      <rect width="16" height="16" fill={definition.colors[role]} />
                    </svg>
                    <span className={styles.roleName}>{role}</span>
                    <span className={styles.marker} id={mark}>
                      {roleSource(definition.report.roles[role])}
                      {level ? <span data-theme-editor-level={level}> · {level}</span> : null}
                    </span>
                  </button>
                  {open ? <RoleDetail data={data} role={role} id={id} findings={findings} /> : null}
                </li>
              );
            })}
          </ul>
        </Disclosure>
      ))}
    </div>
  );
}
