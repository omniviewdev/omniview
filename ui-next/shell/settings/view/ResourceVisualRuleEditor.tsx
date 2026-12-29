import {
  Button,
  Field,
  FileButton,
  IconButton,
  KindTile,
  Notice,
  Select,
  Stack,
  Text,
  TextInput,
  Toggle,
  isIconName,
  type IconName,
  type KindTileTone,
  type TileVisual,
} from '@omniviewdev/kit';
import { useEffect, useState } from 'react';
import {
  MAX_CONDITION_VALUES,
  MAX_CONDITIONS,
  NAMED_FACTS,
  VISUAL_TONES,
  assetSource,
  visualProblem,
  type VisualAsset,
  type VisualCatalog,
  type VisualEngineClient,
  type VisualFactField,
  type VisualFactKind,
  type VisualOp,
  type VisualPreview,
  type VisualRule,
  type VisualRuleTone,
  type VisualScalar,
  type VisualSelector,
  type VisualStyle,
  type VisualTarget,
} from '../model/visualRules';
import styles from './ResourceVisualSettings.module.css';
import { useHeldDraft } from '../../useHeldDraft';

// One rule of the person's, as a form: what it applies to (a type of resource, or a plugin's connections or folders), when (conditions on the facts the engine has), and what it draws (a glyph or an image, a tone,
// the name a reader hears). The tile beside the form is the draft drawn here; the preview under it is the engine's answer for the draft, asked a moment after the person stops changing it.

const GLYPHS: readonly IconName[] = [
  'activity',
  'archive',
  'blocks',
  'box',
  'boxes',
  'code',
  'cpu',
  'database',
  'folder',
  'globe',
  'hard-drive',
  'key-round',
  'layers',
  'network',
  'package',
  'rocket',
  'server',
  'shield',
  'table',
  'target',
  'wrench',
];
const FROM_RULES = { value: '', label: 'From other rules' };
const capital = (word: string): string => word.charAt(0).toUpperCase() + word.slice(1);
const TONE_OPTIONS = [
  FROM_RULES,
  ...VISUAL_TONES.map((value) => ({ value, label: capital(value) })),
];
const OPERATORS: ReadonlyArray<{ readonly value: VisualOp; readonly label: string }> = [
  { value: 'eq', label: 'Equals' },
  { value: 'in', label: 'Is one of' },
  { value: 'present', label: 'Is present' },
];
const BOOLEANS = [
  { value: 'true', label: 'True' },
  { value: 'false', label: 'False' },
];
const TARGET_KINDS = [
  { value: 'type', label: 'Resources of a type' },
  { value: 'connection', label: 'Connections of a plugin' },
  { value: 'folder', label: 'Folders of a plugin' },
];
const WHOLE = { value: '', label: 'The resource itself' };

/** How long the draft must stay the same before the engine is asked what it would do. */
const PREVIEW_WAIT = 300;

/** The largest image the host takes. */
const IMAGE_LIMIT = 256 * 1024;

type TargetKind = 'type' | 'connection' | 'folder';

/** A condition as the form edits it. `kind` is its fact's kind as the stored condition says it (a key: a map; a number; a boolean), which holds while the engine knows no facts of the target. */
type Condition = {
  readonly id: number;
  readonly field: string;
  readonly key: string;
  readonly op: VisualOp;
  readonly values: readonly string[];
  readonly kind?: VisualFactKind | undefined;
};

function storedKind(selector: VisualSelector): VisualFactKind | undefined {
  const first = selector.value ?? selector.values?.[0];
  return selector.key !== undefined
    ? 'stringMap'
    : typeof first === 'number'
      ? 'number'
      : typeof first === 'boolean'
        ? 'bool'
        : undefined;
}

let conditionIds = 0;

const conditionOf = (selector: VisualSelector): Condition => ({
  id: ++conditionIds,
  field: selector.field,
  key: selector.key ?? '',
  op: selector.op,
  values: (selector.op === 'in'
    ? (selector.values ?? [])
    : selector.value === undefined
      ? ['']
      : [selector.value]
  ).map(String),
  kind: storedKind(selector),
});

/** The facts a form offers when the engine knows none of the target's (a type no connection has shown yet): the facts its conditions name, of the kinds they say. */
const factsOf = (conditions: readonly Condition[]): readonly VisualFactField[] => [
  ...new Map(
    conditions.map((condition) => [
      condition.field,
      { name: condition.field, kind: condition.kind ?? 'string' } as const,
    ]),
  ).values(),
];

const emptyCondition = (facts: readonly VisualFactField[]): Condition => ({
  id: ++conditionIds,
  field: facts[0]?.name ?? '',
  key: '',
  op: 'eq',
  values: [''],
});

function scalarOf(kind: VisualFactKind | undefined, text: string): VisualScalar {
  if (kind === 'bool') {
    return text === 'true';
  }

  if (kind === 'number') {
    const number = Number(text);
    return text.trim() !== '' && Number.isFinite(number) ? number : text;
  }

  return text;
}

function selectorOf(condition: Condition, facts: readonly VisualFactField[]): VisualSelector {
  const kind = facts.find((fact) => fact.name === condition.field)?.kind ?? condition.kind;
  const key = kind === 'stringMap' ? { key: condition.key } : {};
  if (condition.op === 'present') {
    return { field: condition.field, ...key, op: 'present' };
  }

  return condition.op === 'in'
    ? {
        field: condition.field,
        ...key,
        op: 'in',
        values: condition.values.map((text) => scalarOf(kind, text)),
      }
    : {
        field: condition.field,
        ...key,
        op: 'eq',
        value: scalarOf(kind, condition.values[0] ?? ''),
      };
}

const kindOfTarget = (target: VisualTarget | undefined): TargetKind =>
  target === undefined || 'provider' in target
    ? 'type'
    : 'connection' in target
      ? 'connection'
      : 'folder';

const typeKey = (provider: string, type: string): string => `${provider}\u0000${type}`;

/** A resolved style as the kit's tile draws it. */
export const tileVisualOf = (style: VisualStyle | null | undefined): TileVisual | undefined =>
  style === null || style === undefined
    ? undefined
    : {
        icon: style.icon,
        src: style.src,
        mode: style.mode,
        tone: style.tone,
        identity: style.identity,
      };

async function base64Of(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }

  return btoa(binary);
}

function ConditionEditor({
  condition,
  facts,
  index,
  onChange,
  onRemove,
}: {
  readonly condition: Condition;
  readonly facts: readonly VisualFactField[];
  readonly index: number;
  readonly onChange: (condition: Condition) => void;
  readonly onRemove: () => void;
}) {
  const kind = facts.find((fact) => fact.name === condition.field)?.kind;
  const number = index + 1;
  return (
    <fieldset className={styles.group}>
      <legend>
        <Text variant="caption">{`Condition ${String(number)}`}</Text>
      </legend>
      <Stack gap={4}>
        <Field label="Fact">
          <Select
            options={facts.map((fact) => ({ value: fact.name, label: fact.name }))}
            value={condition.field}
            width="normal"
            placeholder="Choose a fact"
            onValueChange={(field) => {
              onChange({
                ...condition,
                field,
                key: '',
                values: [''],
                kind: facts.find((fact) => fact.name === field)?.kind,
              });
            }}
          />
        </Field>
        {kind === 'stringMap' ? (
          <Field label="Key">
            <TextInput
              value={condition.key}
              maxLength={256}
              mono
              onValueChange={(key) => {
                onChange({ ...condition, key });
              }}
            />
          </Field>
        ) : null}
        <Field label="Test">
          <Select
            options={OPERATORS}
            value={condition.op}
            width="normal"
            onValueChange={(next) => {
              const op = OPERATORS.find((option) => option.value === next)?.value;
              if (op !== undefined) {
                onChange({
                  ...condition,
                  op,
                  values: op === 'in' ? condition.values : [condition.values[0] ?? ''],
                });
              }
            }}
          />
        </Field>
        {condition.op === 'present'
          ? null
          : condition.values.map((value, at) => (
              <Field key={at} label={condition.op === 'eq' ? 'Value' : `Value ${String(at + 1)}`}>
                {kind === 'bool' ? (
                  <Select
                    options={BOOLEANS}
                    value={value}
                    width="normal"
                    placeholder="Choose"
                    onValueChange={(next) => {
                      onChange({ ...condition, values: condition.values.with(at, next) });
                    }}
                  />
                ) : (
                  <TextInput
                    value={value}
                    maxLength={256}
                    mono
                    onValueChange={(next) => {
                      onChange({ ...condition, values: condition.values.with(at, next) });
                    }}
                  />
                )}
              </Field>
            ))}
        <Stack direction="row" gap={4}>
          {condition.op === 'in' && condition.values.length < MAX_CONDITION_VALUES ? (
            <Button
              size="row"
              onClick={() => {
                onChange({ ...condition, values: [...condition.values, ''] });
              }}
            >
              Add value
            </Button>
          ) : null}
          {condition.op === 'in' && condition.values.length > 1 ? (
            <Button
              size="row"
              onClick={() => {
                onChange({ ...condition, values: condition.values.slice(0, -1) });
              }}
            >
              Remove last value
            </Button>
          ) : null}
          <IconButton
            icon="minus"
            label={`Remove condition ${String(number)}`}
            size="row"
            onClick={onRemove}
          />
        </Stack>
      </Stack>
    </fieldset>
  );
}

/** The engine's answer for the draft: how many things it matches, what it would restyle, and what is wrong with it. */
function PreviewResult({ preview }: { readonly preview: VisualPreview }) {
  return (
    <Stack gap={4}>
      <Text variant="caption" tone="muted">
        {preview.matches === 1 ? 'Matches 1 item.' : `Matches ${String(preview.matches)} items.`}
      </Text>
      {preview.issues.map((issue, at) => (
        <Notice key={at} tone="warning">
          {issue.message}
        </Notice>
      ))}
      {preview.winners.length === 0 ? null : (
        <ul aria-label="What the rule would change" className={styles.list}>
          {preview.winners.map((winner) => (
            <li key={winner.key} className={styles.match}>
              <KindTile icon="box" size={16} visual={tileVisualOf(winner.style)} />
              <Text>{winner.label}</Text>
            </li>
          ))}
        </ul>
      )}
      {preview.samples.length === 0 || preview.winners.length > 0 ? null : (
        <Text
          variant="caption"
          tone="muted"
        >{`Matches ${preview.samples.map((sample) => sample.label).join(', ')}, which other rules draw.`}</Text>
      )}
    </Stack>
  );
}

export type VisualRuleEditorProps = {
  readonly catalog: VisualCatalog;
  readonly engine: VisualEngineClient;
  /** The rule being changed; absent for a new one. */
  readonly initial?: VisualRule | undefined;
  /** What a new rule starts from (a pack's rule it overrides). */
  readonly seed?: Pick<VisualRule, 'target' | 'when' | 'part' | 'style'> | undefined;
  /** The id of a new rule. */
  readonly id: string;
  readonly onSave: (rule: VisualRule) => Promise<void>;
  readonly onClose: () => void;
};

export function VisualRuleEditor({
  catalog,
  engine,
  initial,
  seed,
  id,
  onSave,
  onClose,
}: VisualRuleEditorProps) {
  const from = initial ?? seed;
  const firstType = catalog.targets[0];
  const plugins = [
    ...new Set([...catalog.connections, ...catalog.folders].map((named) => named.plugin)),
  ].toSorted();
  const [label, setLabel] = useState(initial?.label ?? '');
  const [targetKind, setTargetKind] = useState<TargetKind>(kindOfTarget(from?.target));
  const [type, setType] = useState(() =>
    from !== undefined && 'provider' in from.target
      ? typeKey(from.target.provider, from.target.type)
      : firstType === undefined
        ? ''
        : typeKey(firstType.provider, firstType.type),
  );
  const [plugin, setPlugin] = useState(() =>
    from !== undefined && !('provider' in from.target)
      ? 'connection' in from.target
        ? from.target.connection.plugin
        : from.target.folder.plugin
      : (plugins[0] ?? ''),
  );
  const [part, setPart] = useState(from?.part ?? '');
  const [conditions, setConditions] = useState<readonly Condition[]>(
    () => from?.when?.map(conditionOf) ?? [],
  );
  const [icon, setIcon] = useState(from?.style.icon ?? '');
  const [tone, setTone] = useState<VisualRuleTone | ''>(from?.style.tone ?? '');
  const [identity, setIdentity] = useState(initial?.style.identity ?? '');
  const [asset, setAsset] = useState<VisualAsset | undefined>(() => {
    const held = initial?.style.asset;
    const src = held === undefined ? undefined : assetSource(held);
    return held === undefined || src === undefined ? undefined : { id: held, src };
  });
  const [propagate, setPropagate] = useState(initial?.propagate ?? false);
  const [busy, setBusy] = useState<'save' | 'upload'>();
  const [problem, setProblem] = useState<string>();
  const [preview, setPreview] = useState<{
    readonly draft: string;
    readonly result: VisualPreview | string;
  }>();

  const chosen = catalog.targets.find((target) => typeKey(target.provider, target.type) === type);
  const known = targetKind === 'type' ? (chosen?.facts ?? []) : NAMED_FACTS;
  const facts = known.length > 0 ? known : factsOf(conditions);
  const target: VisualTarget | undefined =
    targetKind === 'type'
      ? chosen === undefined
        ? from !== undefined && 'provider' in from.target
          ? from.target
          : undefined
        : { provider: chosen.provider, type: chosen.type }
      : plugin === ''
        ? undefined
        : targetKind === 'connection'
          ? { connection: { plugin } }
          : { folder: { plugin } };
  const cleaned = label.trim();
  const style = {
    ...(icon === '' ? {} : { icon }),
    ...(asset === undefined ? {} : { asset: asset.id }),
    ...(tone === '' ? {} : { tone }),
    ...(identity.trim() === '' ? {} : { identity: identity.trim() }),
  };
  const rule: VisualRule | undefined =
    target === undefined
      ? undefined
      : {
          id: initial?.id ?? id,
          ...(cleaned === '' ? {} : { label: cleaned }),
          ...(initial?.enabled === false ? { enabled: false } : {}),
          target,
          ...(conditions.length === 0
            ? {}
            : { when: conditions.map((condition) => selectorOf(condition, facts)) }),
          ...(targetKind === 'type' && part !== '' ? { part } : {}),
          style,
          ...(propagate && targetKind === 'type' && part === '' ? { propagate: true } : {}),
          ...(initial?.order === undefined ? {} : { order: initial.order }),
        };
  const draft = rule === undefined ? undefined : JSON.stringify(rule);
  // What the fields hold, against what they held when the editor opened.
  const fields = JSON.stringify([
    label,
    targetKind,
    type,
    plugin,
    part,
    conditions,
    icon,
    tone,
    identity,
    asset?.id,
    propagate,
  ]);
  const [opened] = useState(fields);
  useHeldDraft(fields === opened ? undefined : cleaned === '' ? 'Visual rule' : cleaned);

  // The engine's answer for the draft, a moment after it stops changing. An answer for an older draft is dropped.
  useEffect(() => {
    if (rule === undefined || draft === undefined) {
      return undefined;
    }

    let live = true;
    const timer = setTimeout(() => {
      engine.preview(rule).then(
        (result) => {
          if (live) {
            setPreview({ draft, result });
          }
        },
        (error: unknown) => {
          if (live) {
            setPreview({ draft, result: visualProblem(error, 'The preview is unavailable.') });
          }
        },
      );
    }, PREVIEW_WAIT);
    return () => {
      live = false;
      clearTimeout(timer);
    };
    // The draft's text stands for the rule: a new object for the same rule asks nothing again.
    // oxlint-disable-next-line react/exhaustive-deps
  }, [engine, draft]);

  const save = async (): Promise<void> => {
    if (rule === undefined) {
      setProblem(targetKind === 'type' ? 'Choose a resource type.' : 'Choose a plugin.');
      return;
    }

    if (cleaned === '') {
      setProblem('Enter a rule name.');
      return;
    }

    setBusy('save');
    setProblem(undefined);
    try {
      await onSave(rule);
      onClose();
    } catch (error) {
      setProblem(visualProblem(error, 'The rule could not be saved.'));
    } finally {
      setBusy(undefined);
    }
  };

  const upload = async (file: File | undefined): Promise<void> => {
    if (file === undefined) {
      return;
    }

    if (file.size > IMAGE_LIMIT) {
      setProblem('The image is larger than 256 KB.');
      return;
    }

    setBusy('upload');
    setProblem(undefined);
    try {
      setAsset(await engine.putAsset(file.name, await base64Of(file)));
    } catch (error) {
      setProblem(visualProblem(error, 'The image could not be added.'));
    } finally {
      setBusy(undefined);
    }
  };

  const retarget = (kind: TargetKind): void => {
    setTargetKind(kind);
    setPart('');
    setConditions([]);
  };

  const glyphs = [
    FROM_RULES,
    ...GLYPHS.map((value) => ({ value, label: value })),
    ...(icon !== '' && isIconName(icon) && !GLYPHS.includes(icon)
      ? [{ value: icon, label: icon }]
      : []),
  ];
  const fallback: IconName =
    targetKind === 'type' ? 'box' : targetKind === 'connection' ? 'server' : 'folder';
  const tileTone: KindTileTone | undefined = tone === '' ? undefined : tone;
  const answer = preview !== undefined && preview.draft === draft ? preview.result : undefined;
  return (
    <section
      aria-label={initial === undefined ? 'New visual rule' : 'Edit visual rule'}
      className={styles.group}
    >
      <Stack gap={8}>
        <Field label="Rule name" required>
          <TextInput autoFocus value={label} maxLength={128} onValueChange={setLabel} />
        </Field>
        <Field label="Applies to" required>
          <Select
            value={targetKind}
            options={TARGET_KINDS}
            width="normal"
            onValueChange={(next) => {
              retarget(next === 'connection' || next === 'folder' ? next : 'type');
            }}
          />
        </Field>
        {targetKind === 'type' ? (
          <>
            <Field label="Resource type" required>
              <Select
                value={type}
                width="normal"
                placeholder="Choose a resource type"
                options={catalog.targets.map((candidate) => ({
                  value: typeKey(candidate.provider, candidate.type),
                  label: `${candidate.label} (${candidate.provider})`,
                }))}
                onValueChange={(next) => {
                  setType(next);
                  setPart('');
                  setConditions([]);
                }}
              />
            </Field>
            {chosen?.parts === undefined || chosen.parts.length === 0 ? null : (
              <Field label="Styles">
                <Select
                  value={part}
                  width="normal"
                  options={[
                    WHOLE,
                    ...chosen.parts.map((value) => ({ value, label: `Each ${value}` })),
                  ]}
                  onValueChange={setPart}
                />
              </Field>
            )}
          </>
        ) : (
          <Field label="Plugin" required>
            <Select
              value={plugin}
              width="normal"
              placeholder="Choose a plugin"
              options={plugins.map((value) => ({ value, label: value }))}
              onValueChange={setPlugin}
            />
          </Field>
        )}
        {conditions.map((condition, index) => (
          <ConditionEditor
            key={condition.id}
            condition={condition}
            index={index}
            facts={facts}
            onChange={(next) => {
              setConditions((list) => list.with(index, next));
            }}
            onRemove={() => {
              setConditions((list) => list.filter((item) => item.id !== condition.id));
            }}
          />
        ))}
        {facts.length > 0 && conditions.length < MAX_CONDITIONS ? (
          <Stack align="start">
            <Button
              icon="plus"
              size="row"
              onClick={() => {
                setConditions((list) => [...list, emptyCondition(facts)]);
              }}
            >
              Add condition
            </Button>
          </Stack>
        ) : null}
        <div className={styles.appearance}>
          <Field label="Glyph" layout="stacked">
            <Select value={icon} options={glyphs} width="normal" onValueChange={setIcon} />
          </Field>
          <Field label="Color" layout="stacked">
            <Select
              value={tone}
              options={TONE_OPTIONS}
              width="normal"
              onValueChange={(next) => {
                setTone(VISUAL_TONES.find((value) => value === next) ?? '');
              }}
            />
          </Field>
          <div className={styles.appearanceTile}>
            <KindTile
              icon={fallback}
              tone={tileTone}
              visual={{
                icon: icon === '' ? undefined : icon,
                src: asset?.src,
                mode: 'image',
                tone: tileTone,
                identity: identity.trim() || undefined,
              }}
              visualLabel={identity.trim() || undefined}
              data-resource-visual-draft="tile"
            />
          </div>
        </div>
        <Field label="Spoken name" help="What a screen reader says for the glyph.">
          <TextInput value={identity} maxLength={128} onValueChange={setIdentity} />
        </Field>
        {targetKind === 'type' && part === '' ? (
          <Field label="Inherit to what the resource owns">
            <Toggle checked={propagate} onCheckedChange={setPropagate} />
          </Field>
        ) : null}
        <Stack direction="row" gap={4}>
          <FileButton
            accept={['image/png', '.png', 'image/svg+xml', '.svg']}
            busy={busy === 'upload'}
            disabledReason={busy === 'save' ? 'Saving' : undefined}
            onFiles={(files) => {
              void upload(files[0]);
            }}
          >
            Choose image…
          </FileButton>
          {asset === undefined ? null : (
            <Button
              disabledReason={busy === undefined ? undefined : 'Working'}
              onClick={() => {
                setAsset(undefined);
              }}
            >
              Remove image
            </Button>
          )}
        </Stack>
        {problem === undefined ? null : (
          <Notice tone="error" live="alert">
            {problem}
          </Notice>
        )}
        <Stack direction="row" gap={4}>
          <Button
            variant="primary"
            busy={busy === 'save'}
            disabledReason={busy === 'upload' ? 'Adding the image' : undefined}
            onClick={() => {
              void save();
            }}
          >
            Save rule
          </Button>
          <Button disabledReason={busy === 'save' ? 'Saving' : undefined} onClick={onClose}>
            Cancel
          </Button>
        </Stack>
        {answer === undefined ? null : typeof answer === 'string' ? (
          <Text variant="caption" tone="muted">
            {answer}
          </Text>
        ) : (
          <PreviewResult preview={answer} />
        )}
      </Stack>
    </section>
  );
}
