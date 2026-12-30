import {
  Button,
  DATA_COLORS,
  Field,
  FormActions,
  GlyphPicker,
  Notice,
  Pending,
  Sheet,
  Stack,
  Status,
  SwatchPicker,
  Text,
  TextArea,
  TextInput,
  ValuePicker,
  type IconName,
} from '@omniviewdev/kit';
import { useEffect, useId, useRef, useState } from 'react';
import { clip } from '../../../shell';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import { FOLDER_TONES } from '../home/homeRows';
import type { HomeConnectionRow, HomeFolder } from '../home/Home';
import {
  answered as withAnswer,
  linkProblemOf,
  linkStepsOf,
  NO_DRAFT,
  type CardDraft,
  type StepOf,
} from './cardDraft';
import { alsoKept, takenWords } from './folderNames';
import type { FolderNamed, Folders } from '../../../shell/organization/contracts';
import { whyNot } from './folders';
import type { CardConflict, CardStep, SaidFolderCard } from '../../../shell/organization/types';
import { Links } from './Links';
import { useSaving } from './useSaving';

// The sheets of a folder: a new one with its first connections, connections that are added, its name, and everything that is said of it. The host judges what is saved. A folder that is edited is followed, so what another window saves shows through wherever nothing was changed here; where
// both changed something the person is asked, and nothing is written before.

const TITLE = 48;
/** Where the host's limit of 256 bytes can begin to bind. */
const NAME_MAX = 200;

/** What a folder can have before its name. Any other that the host knows of stays, and is not among the choices. */
const GLYPHS: readonly IconName[] = [
  'folder',
  'boxes',
  'server',
  'flask-conical',
  'shield',
  'globe',
  'wrench',
  'archive',
  'cloud',
  'database',
  'building-2',
  'users',
  'rocket',
  'star',
  'layers',
  'network',
];
const DEFAULT_GLYPH = 'folder';

const COLORS = DATA_COLORS.map((color) => ({
  color,
  label: `${color.slice(0, 1).toUpperCase()}${color.slice(1)}`,
}));

export type FolderSheetProps = {
  readonly of:
    | { readonly do: 'new' }
    | { readonly do: 'add' | 'rename' | 'edit'; readonly folder: HomeFolder };
  /** The connections that can be put into a folder. */
  readonly connections: readonly HomeConnectionRow[];
  readonly folders: readonly HomeFolder[];
  readonly actions: Pick<Folders, 'follow' | 'add' | 'create' | 'save' | 'unsaved'>;
  readonly onClose: () => void;
};

export function FolderSheet({ of, ...rest }: FolderSheetProps) {
  if (of.do === 'new') {
    return <Filling folder={undefined} {...rest} />;
  }

  // As it is now: another window may have renamed it. One that is gone is said as it was.
  const folder = rest.folders.find(({ key }) => key === of.folder.key) ?? of.folder;
  return of.do === 'add' ? (
    <Filling folder={folder} {...rest} />
  ) : (
    <Saying folder={folder} looks={of.do === 'edit'} {...rest} />
  );
}

type PartProps = Omit<FolderSheetProps, 'of'>;

const Failure = ({ children }: { readonly children: string | undefined }) => (
  <span role="alert">
    {children === undefined ? null : (
      <Status role="error" motion="still">
        {children}
      </Status>
    )}
  </span>
);

/** Makes a folder, or puts connections into one that is there. It takes none out. */
function Filling({
  folder,
  connections,
  folders,
  actions,
  onClose,
}: PartProps & { readonly folder: HomeFolder | undefined }) {
  const [name, setName] = useState('');
  const [chosen, setChosen] = useState<readonly string[]>([]);
  const isNew = folder === undefined;
  const isDirty = name.trim() !== '' || chosen.length > 0;
  const { busy, answer, forget, save, close, question } = useSaving({
    name: folder?.name ?? name.trim(),
    isDirty,
    actions,
    onClose,
  });
  useHeldDraft(isDirty ? 'Folder' : undefined);

  const inside = new Set(folder?.rows.map(({ id }) => id));
  const picked = chosen.flatMap((id) => connections.find((one) => one.id === id) ?? []);
  const isUnknown = answer?.kind === 'unknown';
  const why = isNew
    ? name.trim() === ''
      ? 'No name'
      : undefined
    : picked.length === 0
      ? 'No connections chosen'
      : undefined;
  const press = (): void => {
    if (why === undefined || isUnknown) {
      void save(async () =>
        isNew ? actions.create(name.trim(), picked) : actions.add(folder, picked),
      );
    }
  };

  const taken: FolderNamed | undefined =
    answer?.kind === 'taken'
      ? {
          key: answer.folder,
          name: folders.find(({ key }) => key === answer.folder)?.name ?? name.trim(),
        }
      : undefined;
  const fixed = isUnknown ? 'Cannot be changed now' : undefined;
  return (
    <>
      <Sheet
        title={isNew ? 'New folder' : 'Add connections'}
        icon={folder?.icon ?? 'folder'}
        size="narrow"
        meta={folder?.name}
        onClose={close}
        data-ov-form=""
        footer={
          <FormActions
            cancel={{ label: 'Cancel', onSelect: close }}
            lead={
              <Failure>
                {answer === undefined || taken !== undefined ? undefined : whyNot(answer)}
              </Failure>
            }
            primary={{
              label: isUnknown
                ? 'Try again'
                : isNew
                  ? 'Create'
                  : picked.length === 0
                    ? 'Add'
                    : `Add ${String(picked.length)}`,
              busy,
              disabledReason: isUnknown ? undefined : why,
              onSelect: press,
            }}
          />
        }
      >
        <Stack gap={12}>
          {taken === undefined ? null : (
            <Notice
              tone="warning"
              live="alert"
              actions={
                picked.length === 0 ? undefined : (
                  <Button
                    size="compact"
                    onClick={() => {
                      void save(async () => actions.add(taken, picked));
                    }}
                  >
                    Add to it
                  </Button>
                )
              }
            >
              {takenWords(taken.name)}
            </Notice>
          )}
          {isNew ? (
            <Field
              label="Name"
              required
              help={name.trim() === '' ? undefined : alsoKept(folders, name)}
              readOnly={busy}
              disabledReason={fixed}
            >
              <TextInput
                autoFocus
                value={name}
                maxLength={NAME_MAX}
                onValueChange={(next) => {
                  forget();
                  setName(next);
                }}
                onCommit={press}
              />
            </Field>
          ) : null}
          <Field label="Connections" readOnly={busy} disabledReason={fixed}>
            <ValuePicker
              label="Connections"
              value={chosen}
              onValueChange={(next) => {
                forget();
                setChosen(next);
              }}
              options={connections.map((row) => ({
                value: row.id,
                label: row.name,
                description: row.app,
                mono: false,
                identity: row.identity,
                disabledReason:
                  folder !== undefined && inside.has(row.id)
                    ? `Already in ${folder.name}`
                    : undefined,
              }))}
            />
          </Field>
        </Stack>
      </Sheet>
      {question}
    </>
  );
}

/** What the host takes of a note, and where the sheet begins to say how much there is. */
const NOTE_BYTES = 4096;

const FIELDS = ['name', 'colour', 'icon', 'note', 'owner'] as const;
type FieldName = (typeof FIELDS)[number];
const LABELS: Readonly<Record<FieldName, string>> = {
  name: 'Name',
  colour: 'Color',
  icon: 'Icon',
  note: 'Note',
  owner: 'Owner',
};
/** What a step is of: a field, or a link by its id. */
type Part = FieldName | StepOf;
const isField = (part: Part): part is FieldName => part in LABELS;
const NO_LINKS: SaidFolderCard['links'] = [];

/** What was changed here, each with the revision of what the person saw. An empty value is none. */
type Draft = Partial<Record<FieldName, { readonly value: string; readonly was: number }>>;

/** A value of a field, or a link. */
function said(value: unknown): string {
  if (typeof value === 'object' && value !== null) {
    const { title, address } = value as { readonly title?: string; readonly address?: string };
    return said(title ? `${title} (${address ?? ''})` : address);
  }

  return typeof value === 'string' && value !== '' ? `"${clip(value, TITLE)}"` : 'none';
}

/** What is said of a folder that is there: its name, and with `looks` everything else. */
function Saying({
  folder,
  looks,
  folders,
  actions,
  onClose,
}: PartProps & { readonly folder: HomeFolder; readonly looks: boolean }) {
  const { key } = folder;
  const { follow } = actions;
  const [card, setCard] = useState<SaidFolderCard>();
  const [isUnread, setUnread] = useState(false);
  const [draft, setDraft] = useState<Draft>({});
  const [links, setLinks] = useState<CardDraft>(NO_DRAFT);
  const newLinks = useRef(0);
  /** What the steps that were sent are of, in their order, and those of them whose conflict the person has answered. */
  const [sent, setSent] = useState<readonly Part[]>([]);
  const [answered, setAnswered] = useState<readonly Part[]>([]);

  useEffect(
    () =>
      follow(key, (next) => {
        setUnread(next === undefined);
        if (next !== undefined) {
          setCard(next);
        }
      }),
    [follow, key],
  );

  const fieldOf = (field: FieldName) => card?.[field] ?? { set: false, value: '', revision: 0 };
  const valueOf = (field: FieldName): string => draft[field]?.value ?? fieldOf(field).value;
  const changedIn = (of: Draft): readonly FieldName[] =>
    FIELDS.filter((field) => {
      const next = of[field]?.value.trim();
      return next !== undefined && next !== fieldOf(field).value;
    });
  const linked = { links: card?.links ?? NO_LINKS };
  const stepsIn = (of: CardDraft) => linkStepsOf(linked, of, { group: key });
  const missing = linkProblemOf(linked, links);
  const isDirty = changedIn(draft).length > 0 || stepsIn(links).length > 0 || missing !== undefined;
  const isClosed = card === undefined || card.gone === true || card.locked !== undefined;
  const { busy, answer, forget, save, close, question } = useSaving({
    name: folder.name,
    isDirty: isDirty && !isClosed,
    actions,
    onClose,
  });
  useHeldDraft(isDirty ? `Folder ${clip(folder.name, TITLE)}` : undefined);

  const change = (field: FieldName, value: string): void => {
    forget();
    setDraft((now) => ({
      ...now,
      [field]: { value, was: now[field]?.was ?? fieldOf(field).revision },
    }));
  };

  const send = (of: Draft, ofLinks: CardDraft): void => {
    if (busy) {
      return; // The answer is still to come, and is about what was sent.
    }

    const fields = changedIn(of);
    const linkSteps = stepsIn(ofLinks);
    const steps = fields.map((field): CardStep => {
      const { value, was } = of[field]!;
      return value.trim() === ''
        ? { do: 'clear', group: key, field, was }
        : { do: 'set', group: key, field, value: value.trim(), was };
    });
    steps.push(...linkSteps.map(({ step }) => step));
    setSent([...fields, ...linkSteps.map(({ of: link }) => link)]);
    setAnswered([]);
    if (steps.length === 0) {
      onClose();
    } else {
      void save(async () => actions.save(folder, steps));
    }
  };

  const clashes: ReadonlyArray<{ readonly field: Part; readonly conflict: CardConflict }> =
    // While the answers are saved nothing is asked: the last conflicts were about another change.
    answer?.kind === 'conflicts' && !busy
      ? answer.conflicts
          .flatMap((conflict) => {
            const field = sent[conflict.step];
            return field === undefined ? [] : [{ field, conflict }];
          })
          .filter(({ field }) => !answered.includes(field))
      : [];
  const settle = (field: Part, conflict: CardConflict, how: 'mine' | 'theirs'): void => {
    let next = draft;
    let nextLinks = links;
    if (isField(field)) {
      const { [field]: mine, ...others } = draft;
      next =
        how === 'mine' && mine !== undefined
          ? { ...draft, [field]: { value: mine.value, was: conflict.revision } }
          : others;
    } else {
      nextLinks = withAnswer(links, field, how, conflict.revision);
    }

    setDraft(next);
    setLinks(nextLinks);
    if (clashes.length === 1) {
      send(next, nextLinks);
    } else {
      setAnswered([...answered, field]);
    }
  };

  const isUnknown = answer?.kind === 'unknown';
  const isAsked = clashes.length > 0;
  // The question takes the place of what had the focus: its safe answer has it, and then that of the next.
  const askId = useId();
  const asked = clashes[0]?.field;
  useEffect(() => {
    if (asked !== undefined) {
      document.getElementById(askId)?.querySelector('button')?.focus();
    }
  }, [asked, askId]);

  const mineOf = (part: Part): unknown =>
    isField(part) ? valueOf(part) : links.links.find(({ id }) => part === `link:${id}`);
  const why =
    valueOf('name').trim() === '' ? 'No name' : (missing ?? (isDirty ? undefined : 'No changes'));
  const press = (): void => {
    if (isUnknown || (why === undefined && !isAsked)) {
      send(draft, links);
    }
  };

  const colour = valueOf('colour');
  const tone = DATA_COLORS.find((one) => one === colour) ?? null;
  const fixed = isUnknown ? 'Cannot be changed now' : undefined;
  return (
    <>
      <Sheet
        title={looks ? 'Edit folder' : 'Rename folder'}
        icon={folder.icon}
        size={looks ? undefined : 'narrow'}
        meta={folder.name}
        onClose={close}
        data-ov-form=""
        footer={
          <FormActions
            cancel={{ label: isClosed ? 'Close' : 'Cancel', onSelect: close }}
            lead={
              <Failure>
                {answer === undefined || isAsked || (busy && !isUnknown)
                  ? undefined
                  : answer.kind === 'taken'
                    ? takenWords(
                        folders.find((one) => one.key === answer.folder)?.name ??
                          valueOf('name').trim(),
                      )
                    : whyNot(answer)}
              </Failure>
            }
            primary={
              isClosed || isAsked
                ? undefined
                : {
                    label: isUnknown ? 'Try again' : 'Save',
                    busy,
                    disabledReason: isUnknown ? undefined : why,
                    onSelect: press,
                  }
            }
          />
        }
      >
        <Stack gap={12}>
          {isUnread ? (
            <Notice tone="error" live="status">
              This folder can&apos;t be read now.
            </Notice>
          ) : null}
          {card?.gone === true ? (
            <Notice tone="warning" live="status">
              This folder was deleted.
            </Notice>
          ) : card?.locked === undefined ? null : (
            <Notice tone="warning">{card.locked}</Notice>
          )}
          {clashes.map(({ field, conflict }, index) => (
            <div key={field} id={index === 0 ? askId : undefined}>
              <Notice
                tone="warning"
                live="alert"
                title={isField(field) ? LABELS[field] : 'Link'}
                actions={
                  <>
                    <Button
                      size="compact"
                      onClick={() => {
                        settle(field, conflict, 'theirs');
                      }}
                    >
                      Keep theirs
                    </Button>
                    <Button
                      size="compact"
                      onClick={() => {
                        settle(field, conflict, 'mine');
                      }}
                    >
                      Use mine
                    </Button>
                  </>
                }
              >
                {`Another window changed it to ${said(conflict.set ? conflict.value : undefined)}. Yours: ${said(mineOf(field))}.`}
              </Notice>
            </div>
          ))}
          {card === undefined ? (
            isUnread ? null : (
              <Text as="p" tone="muted">
                <Pending>Reading the folder…</Pending>
              </Text>
            )
          ) : isClosed || isAsked ? null : (
            <>
              <Field
                label="Name"
                required
                readOnly={busy}
                disabledReason={fixed}
                help={draft.name === undefined ? undefined : alsoKept(folders, draft.name.value)}
              >
                <TextInput
                  autoFocus
                  value={valueOf('name')}
                  maxLength={NAME_MAX}
                  onValueChange={(next) => {
                    change('name', next);
                  }}
                  onCommit={press}
                />
              </Field>
              {looks ? (
                <>
                  <Field label="Color" readOnly={busy} disabledReason={fixed}>
                    <SwatchPicker
                      options={COLORS}
                      value={tone}
                      auto={{
                        color: 'gray',
                        label: 'None',
                        onSelect: () => {
                          change('colour', '');
                        },
                      }}
                      onValueChange={(next) => {
                        change('colour', next);
                      }}
                    />
                  </Field>
                  <Field label="Icon" readOnly={busy} disabledReason={fixed}>
                    <GlyphPicker
                      glyphs={GLYPHS}
                      value={valueOf('icon') || DEFAULT_GLYPH}
                      tone={tone === null ? undefined : FOLDER_TONES[tone]}
                      onValueChange={(next) => {
                        change('icon', next === DEFAULT_GLYPH ? '' : next);
                      }}
                    />
                  </Field>
                  <Field label="Owner" readOnly={busy} disabledReason={fixed}>
                    <TextInput
                      value={valueOf('owner')}
                      placeholder="A person or a team"
                      onValueChange={(next) => {
                        change('owner', next);
                      }}
                    />
                  </Field>
                  <Field
                    label="Note"
                    help="No passwords or tokens."
                    readOnly={busy}
                    disabledReason={fixed}
                  >
                    <TextArea
                      value={valueOf('note')}
                      rows={3}
                      maxBytes={valueOf('note').length > NOTE_BYTES / 2 ? NOTE_BYTES : undefined}
                      onValueChange={(next) => {
                        change('note', next);
                      }}
                    />
                  </Field>
                  <Links
                    card={linked}
                    draft={links}
                    fixed={isUnknown}
                    held={busy || isUnknown}
                    now={new Date()}
                    onDraft={(next) => {
                      if (!busy) {
                        forget();
                        setLinks(next);
                      }
                    }}
                    linkId={() => {
                      newLinks.current += 1;
                      return `new:${String(newLinks.current)}`;
                    }}
                  />
                </>
              ) : null}
            </>
          )}
        </Stack>
      </Sheet>
      {question}
    </>
  );
}
