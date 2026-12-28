import {
  Button,
  Checkbox,
  GlyphPicker,
  Icon,
  IconButton,
  isIconName,
  KindTile,
  ResourceGlyph,
  Select,
  SwatchPicker,
  Text,
  TextInput,
  Toggle,
  type IconName,
  type KindTileTone,
  type TileVisual,
} from '@omniviewdev/kit';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import {
  changesOf,
  draftOf,
  factsOf,
  fieldsOf,
  labelOf,
  newCondition,
  resetField,
  type Changed,
  type Condition,
  type Draft,
} from './draft';
import { factName, isOverridden, partName, tileOf, typeWords, type Item } from './items';
import {
  assetSource,
  MAX_CONDITION_VALUES,
  MAX_CONDITIONS,
  NAMED_FACTS,
  VISUAL_TONES,
  visualProblem,
  type VisualCatalog,
  type VisualEngineClient,
  type VisualFactField,
  type VisualTarget,
} from './rules';
import styles from './ResourceVisualsPage.module.css';

// One entry: what it draws and when, whose word stands, and the same as a form while the person changes it.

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
const PACK = 'the pack’s';
const OWN = 'the person’s';
const CHOOSE = 'another image';

/** The largest image the host takes. */
const IMAGE_LIMIT = 256 * 1024;

const capital = (word: string): string => word.charAt(0).toUpperCase() + word.slice(1);
const TONES = VISUAL_TONES.map((color) => ({ color, label: capital(color) }));

async function base64Of(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }

  return btoa(binary);
}

/** A field: its name, a mark while it differs from the pack, its value or its control, and the way back. */
function Line({
  label,
  changed = false,
  onReset,
  children,
}: {
  readonly label: string;
  readonly changed?: boolean | undefined;
  readonly onReset?: (() => void) | undefined;
  readonly children: ReactNode;
}) {
  return (
    <div className={styles.line}>
      <span className={styles.label}>
        {label}
        {changed ? (
          <span className={styles.dot} role="img" aria-label="Changed" data-ov-tip="Changed" />
        ) : null}
      </span>
      <div className={styles.value}>{children}</div>
      {changed && onReset !== undefined ? (
        <IconButton
          icon="undo"
          label={`Reset ${label}`}
          variant="ghost"
          size="row"
          onClick={onReset}
        />
      ) : null}
    </div>
  );
}

const targetId = (target: VisualTarget): string =>
  'provider' in target
    ? `type\n${target.provider}\n${target.type}`
    : 'connection' in target
      ? `connection\n${target.connection.plugin}`
      : `folder\n${target.folder.plugin}`;

function targetOf(id: string): VisualTarget {
  const [kind, first = '', type = ''] = id.split('\n');
  return kind === 'type'
    ? { provider: first, type }
    : kind === 'connection'
      ? { connection: { plugin: first } }
      : { folder: { plugin: first } };
}

/** What a rule of the person's can apply to: every type of a provider, one type, and the connections and folders of a plugin. */
function targetsOf(catalog: VisualCatalog, now: VisualTarget | undefined) {
  const providers = [...new Set(catalog.targets.map((each) => each.provider))];
  const options = [
    ...providers.flatMap((provider) => [
      { value: targetId({ provider, type: '*' }), label: 'Every type', group: provider },
      ...catalog.targets
        .filter((each) => each.provider === provider)
        .map((each) => ({
          value: targetId({ provider, type: each.type }),
          label: each.label,
          group: provider,
        })),
    ]),
    ...[...new Set(catalog.connections.map((each) => each.plugin))].map((plugin) => ({
      value: targetId({ connection: { plugin } }),
      label: plugin,
      group: 'Connections',
    })),
    ...[...new Set(catalog.folders.map((each) => each.plugin))].map((plugin) => ({
      value: targetId({ folder: { plugin } }),
      label: plugin,
      group: 'Folders',
    })),
  ];
  const id = now === undefined ? undefined : targetId(now);
  return id === undefined || options.some((option) => option.value === id)
    ? options
    : [{ value: id, label: 'provider' in now! ? typeWords(now.type) : id }, ...options];
}

function ConditionLine({
  condition,
  changed,
  onReset,
  onChange,
  onRemove,
}: {
  readonly condition: Condition;
  readonly changed: boolean;
  readonly onReset: () => void;
  readonly onChange: (condition: Condition) => void;
  /** Absent over a pack's rule, which keeps its conditions: only their values change. */
  readonly onRemove: (() => void) | undefined;
}) {
  const label = labelOf(condition);
  const set = (values: readonly string[]): void => {
    onChange({ ...condition, values });
  };
  return (
    <Line label={label} changed={changed} onReset={onReset}>
      <div className={styles.values}>
        {condition.key === undefined ? null : (
          <TextInput
            label={`Key of ${label}`}
            placeholder="Key"
            value={condition.key}
            maxLength={256}
            mono
            onValueChange={(key) => {
              onChange({ ...condition, key });
            }}
          />
        )}
        {condition.values.map((value, at) => (
          <div key={at} className={styles.valueRow}>
            {condition.kind === 'bool' ? (
              <Select
                label={label}
                value={value}
                placeholder="Choose"
                options={[
                  { value: 'true', label: 'True' },
                  { value: 'false', label: 'False' },
                ]}
                onValueChange={(next) => {
                  set(condition.values.with(at, next));
                }}
              />
            ) : (
              <TextInput
                label={label}
                value={value}
                maxLength={256}
                mono
                onValueChange={(next) => {
                  set(condition.values.with(at, next));
                }}
              />
            )}
            <IconButton
              icon="close"
              label={`Remove ${value === '' ? 'value' : value}`}
              variant="ghost"
              size="row"
              onClick={() => {
                set(condition.values.toSpliced(at, 1));
              }}
            />
          </div>
        ))}
        <div className={styles.valueRow}>
          {condition.values.length === 0 ? <Text tone="muted">Any value</Text> : null}
          {condition.values.length < MAX_CONDITION_VALUES ? (
            <Button
              variant="ghost"
              size="row"
              icon="plus"
              onClick={() => {
                set([...condition.values, '']);
              }}
            >
              Add
            </Button>
          ) : null}
          <span className={styles.space} />
          {onRemove === undefined ? null : (
            <IconButton
              icon="trash"
              label={`Remove condition ${label}`}
              variant="ghost"
              size="row"
              onClick={onRemove}
            />
          )}
        </div>
      </div>
    </Line>
  );
}

function AddCondition({
  facts,
  taken,
  onAdd,
}: {
  readonly facts: readonly VisualFactField[];
  readonly taken: ReadonlySet<string>;
  readonly onAdd: (fact: VisualFactField) => void;
}) {
  // A map has a condition for each key.
  const free = facts.filter((fact) => fact.kind === 'stringMap' || !taken.has(fact.name));
  return free.length === 0 ? null : (
    <Line label="Condition">
      <Select
        label="Add condition"
        placeholder="Add"
        value=""
        options={free.map((fact) => ({ value: fact.name, label: factName([fact.name]) }))}
        onValueChange={(name) => {
          const fact = free.find((each) => each.name === name);
          if (fact !== undefined) {
            onAdd(fact);
          }
        }}
      />
    </Line>
  );
}

export function EditForm({
  item,
  draft,
  tile,
  catalog,
  engine,
  onDraft,
  onProblem,
}: {
  readonly item: Item;
  readonly draft: Draft;
  readonly tile: TileVisual;
  readonly catalog: VisualCatalog;
  readonly engine: VisualEngineClient;
  readonly onDraft: (draft: Draft) => void;
  readonly onProblem: (problem: string | undefined) => void;
}) {
  const [uploading, setUploading] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const changed = changesOf(item, draft);
  const base = item.kind === 'own' ? undefined : item.base;
  const { facts, parts } = factsOf(catalog, draft.target, NAMED_FACTS);
  const offered = item.kind === 'rule' ? item.rules.map((rule) => rule.part ?? '') : ['', ...parts];
  const resource = draft.target !== undefined && 'provider' in draft.target;
  const reset = (field: keyof Changed) => (): void => {
    onDraft(resetField(item, draft, field));
  };
  const style = (next: Partial<Draft['style']>): void => {
    onDraft({ ...draft, style: { ...draft.style, ...next } });
  };
  // The upload answers later than it was asked: it changes the draft as it is then.
  const latest = useRef(style);
  useLayoutEffect(() => {
    latest.current = style;
  });
  const upload = async (chosen: File | undefined): Promise<void> => {
    if (chosen === undefined) {
      return;
    }

    if (chosen.size > IMAGE_LIMIT) {
      onProblem('The image is larger than 256 KB.');
      return;
    }

    setUploading(true);
    onProblem(undefined);
    try {
      const { id } = await engine.putAsset(chosen.name, await base64Of(chosen));
      latest.current({ asset: id, icon: undefined });
    } catch (error) {
      onProblem(visualProblem(error, 'The image could not be added.'));
    } finally {
      setUploading(false);
    }
  };

  const picked =
    draft.style.asset !== undefined
      ? OWN
      : (draft.style.icon ?? (base === undefined ? null : PACK));
  const glyphs = [
    ...(draft.style.icon !== undefined &&
    isIconName(draft.style.icon) &&
    !GLYPHS.includes(draft.style.icon)
      ? [draft.style.icon]
      : []),
    ...GLYPHS.filter((name) => base?.src !== undefined || name !== base?.icon),
  ];
  const own = draft.style.asset === undefined ? undefined : assetSource(draft.style.asset);
  const conditions = (next: readonly Condition[]): void => {
    onDraft({ ...draft, conditions: next });
  };
  return (
    <>
      {item.kind === 'own' ? (
        <Line label="Rule name">
          <TextInput
            label="Rule name"
            value={draft.name}
            maxLength={128}
            onValueChange={(name) => {
              onDraft({ ...draft, name });
            }}
          />
        </Line>
      ) : null}
      <Line label="Visual" changed={changed.visual} onReset={reset('visual')}>
        <div className={styles.picker} aria-busy={uploading}>
          <GlyphPicker
            label="Visual"
            glyphs={glyphs}
            choices={
              base === undefined
                ? undefined
                : [{ id: PACK, label: 'Pack visual', visual: tileOf(base) ?? {} }]
            }
            trailing={[
              ...(own === undefined ? [] : [{ id: OWN, label: 'Own image', visual: { src: own } }]),
              { id: CHOOSE, label: 'Choose image…', visual: { icon: 'image' } },
            ]}
            tone={tile.tone}
            value={picked}
            onValueChange={(value) => {
              if (value === CHOOSE) {
                file.current?.click();
              } else if (value === PACK) {
                style({ icon: undefined, asset: undefined });
              } else if (value !== OWN) {
                style({ icon: value, asset: undefined });
              }
            }}
          />
          <input
            ref={file}
            type="file"
            hidden
            aria-label="Image"
            accept="image/png,.png,image/svg+xml,.svg"
            onChange={(event) => {
              void upload(event.currentTarget.files?.[0]);
              // The same file can be chosen again.
              event.currentTarget.value = '';
            }}
          />
        </div>
      </Line>
      <Line label="Color" changed={changed.tone} onReset={reset('tone')}>
        <SwatchPicker
          label="Color"
          palette="tone"
          options={TONES}
          value={tile.tone ?? null}
          onValueChange={(tone: KindTileTone) => {
            style({ tone: tone === base?.tone ? undefined : tone });
          }}
        />
      </Line>
      <Line label="Spoken as" changed={changed.identity} onReset={reset('identity')}>
        <TextInput
          label="Spoken as"
          value={draft.style.identity ?? base?.identity ?? ''}
          maxLength={128}
          onValueChange={(identity) => {
            style({ identity });
          }}
        />
      </Line>
      {item.kind === 'own' ? (
        <Line label="Applies to">
          <Select
            label="Applies to"
            placeholder="Choose"
            value={draft.target === undefined ? '' : targetId(draft.target)}
            options={targetsOf(catalog, draft.target)}
            onValueChange={(id) => {
              onDraft({ ...draft, target: targetOf(id), conditions: [], parts: [''] });
            }}
          />
        </Line>
      ) : null}
      {item.kind === 'type' ? null : (
        <>
          {draft.conditions.map((condition, at) => (
            <ConditionLine
              key={condition.id}
              condition={condition}
              changed={at === 0 && changed.conditions}
              onReset={reset('conditions')}
              onChange={(next) => {
                conditions(draft.conditions.with(at, next));
              }}
              onRemove={
                item.kind === 'own'
                  ? () => {
                      conditions(draft.conditions.toSpliced(at, 1));
                    }
                  : undefined
              }
            />
          ))}
          {item.kind === 'own' && draft.conditions.length < MAX_CONDITIONS ? (
            <AddCondition
              facts={facts}
              taken={new Set(draft.conditions.flatMap(({ fields }) => Object.values(fields)))}
              onAdd={(fact) => {
                conditions([
                  ...draft.conditions,
                  newCondition(fieldsOf(catalog, fact.name, offered), fact.kind),
                ]);
              }}
            />
          ) : null}
          {resource && offered.length > 1 ? (
            <Line label="On" changed={changed.parts} onReset={reset('parts')}>
              {offered.map((part) => (
                <Checkbox
                  key={part}
                  label={partName(part)}
                  checked={draft.parts.includes(part)}
                  onCheckedChange={(on) => {
                    onDraft({
                      ...draft,
                      parts: offered.filter((each) =>
                        each === part ? on : draft.parts.includes(each),
                      ),
                    });
                  }}
                />
              ))}
            </Line>
          ) : null}
          {resource && draft.parts.includes('') ? (
            <Line label="Owned objects" changed={changed.propagate} onReset={reset('propagate')}>
              <Toggle
                label="Owned objects"
                checked={draft.propagate}
                onCheckedChange={(propagate) => {
                  onDraft({ ...draft, propagate });
                }}
              />
            </Line>
          ) : null}
        </>
      )}
    </>
  );
}

/** What an image or a glyph is called. */
const visualWords = (tile: TileVisual | undefined): string =>
  tile?.src !== undefined
    ? 'Image'
    : tile?.icon === undefined
      ? ''
      : capital(tile.icon.replaceAll('-', ' '));

export function Facts({
  item,
  tile,
  onReset,
}: {
  readonly item: Item;
  readonly tile: TileVisual | undefined;
  /** Starts a draft with the field as the pack has it. */
  readonly onReset: (field: keyof Changed) => void;
}) {
  const held = draftOf(item);
  const changed = changesOf(item, held);
  const none = <Text tone="muted">None</Text>;
  const reset = (field: keyof Changed) => (): void => {
    onReset(field);
  };
  const words = visualWords(tile);
  return (
    <>
      <Line label="Visual" changed={changed.visual} onReset={reset('visual')}>
        {words === '' ? (
          none
        ) : (
          <span className={styles.fact}>
            <KindTile icon="box" size={20} visual={tile} />
            {words}
          </span>
        )}
      </Line>
      <Line label="Color" changed={changed.tone} onReset={reset('tone')}>
        {tile?.tone === undefined ? (
          none
        ) : (
          <span className={styles.fact}>
            <span className={styles.swatch} data-tone={tile.tone} />
            {capital(tile.tone)}
          </span>
        )}
      </Line>
      <Line label="Spoken as" changed={changed.identity} onReset={reset('identity')}>
        {tile?.identity ?? none}
      </Line>
      {held.target === undefined ||
      (item.kind === 'rule' && 'provider' in held.target && held.target.type === '*') ? null : (
        <Line label="Applies to">
          {'provider' in held.target ? (
            <span className={styles.code}>{typeWords(held.target.type)}</span>
          ) : 'connection' in held.target ? (
            `Connections of ${held.target.connection.plugin}`
          ) : (
            `Folders of ${held.target.folder.plugin}`
          )}
        </Line>
      )}
      {held.conditions.map((condition, at) => (
        <Line
          key={condition.id}
          label={labelOf(condition)}
          changed={at === 0 && changed.conditions}
          onReset={reset('conditions')}
        >
          <div className={styles.values}>
            {condition.values.length === 0 ? (
              <Text tone="muted">Any value</Text>
            ) : (
              condition.values.map((value) => (
                <span key={value} className={styles.code}>
                  {value}
                </span>
              ))
            )}
          </div>
        </Line>
      ))}
      {held.parts.length > 1 || (held.parts[0] ?? '') !== '' ? (
        <Line label="On" changed={changed.parts} onReset={reset('parts')}>
          {held.parts.map(partName).join(', ')}
        </Line>
      ) : null}
      {item.kind !== 'type' &&
      held.target !== undefined &&
      'provider' in held.target &&
      held.parts.includes('') ? (
        <Line label="Owned objects" changed={changed.propagate} onReset={reset('propagate')}>
          {held.propagate ? 'Same visual' : 'Own visual'}
        </Line>
      ) : null}
    </>
  );
}

/** Whose word stands: the person's, the pack's, then what the types of the matches draw by themselves. */
export function Precedence({
  item,
  tile,
  drafted,
  types,
  typesName,
}: {
  readonly item: Item;
  readonly tile: TileVisual | undefined;
  readonly drafted: boolean;
  /** The types of what the entry matches, at most three. */
  readonly types: ReadonlyArray<{ readonly provider: string; readonly type: string }>;
  /** The pack that styles them. */
  readonly typesName: string;
}) {
  const yours = drafted || (item.kind === 'own' ? item.enabled : isOverridden(item));
  const pack = item.kind === 'own' ? undefined : item.pack;
  const line = (wins: boolean, glyph: ReactNode, name: string, what: ReactNode, end = '') => (
    <li className={styles.standing} aria-current={wins ? 'true' : undefined}>
      <span className={styles.standingGlyph}>{glyph}</span>
      <span data-ov-clip="">{name}</span>
      <span className={styles.standingWhat}>{what}</span>
      <span>{end}</span>
    </li>
  );
  return (
    <section className={styles.precedence} aria-label="Precedence">
      <Text as="h3" variant="title">
        Precedence
      </Text>
      <ol className={styles.standings}>
        {line(
          yours,
          yours ? (
            <KindTile icon="box" size={20} visual={tile} />
          ) : (
            <Icon name="circle-minus" size={16} />
          ),
          'Yours',
          item.kind === 'own' || yours ? '' : 'None',
          drafted ? 'Not saved' : item.kind === 'own' && !item.enabled ? 'Off' : '',
        )}
        {pack === undefined || item.kind === 'own'
          ? null
          : line(
              !yours && pack.enabled,
              <KindTile icon="box" size={20} visual={tileOf(item.base)} />,
              pack.name,
              <span className={styles.code}>
                {item.kind === 'rule' ? item.id : typeWords(item.type.target.type)}
              </span>,
              pack.enabled ? '' : 'Off',
            )}
        {item.kind === 'type' || types.length === 0
          ? null
          : line(
              !yours && pack?.enabled !== true,
              <Icon name="package" size={16} />,
              typesName,
              <span className={styles.fact}>
                {types.map(({ provider, type }) => (
                  <ResourceGlyph
                    key={type}
                    type={typeVisualKey(provider, type)}
                    fallback="box"
                    size={20}
                    decorative
                  />
                ))}
              </span>,
            )}
      </ol>
    </section>
  );
}
