import {
  Avatar,
  Button,
  Chip,
  Field,
  FormActions,
  IconButton,
  Notice,
  Pending,
  RovingGroup,
  SectionCard,
  SegmentedControl,
  Select,
  Sheet,
  Stack,
  Status,
  Text,
  TextArea,
  TextInput,
  tip,
} from '@omniviewdev/kit';
import {
  useEffect,
  useId,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
} from 'react';
import { clip } from '../../../shell';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import {
  answered,
  doubtOf,
  earlierOf,
  linksIn,
  NO_DRAFT,
  problemOf,
  sayAgain,
  stepsOf,
  typedOfSystem,
  tagsIn,
  valueIn,
  withField,
  withLink,
  withoutLink,
  withoutTag,
  withTag,
  withWord,
  type CardDraft,
  type CardField,
  type CardPart,
  type StepOf,
} from './cardDraft';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type { CardTarget, SavedCard, UnsavedCard } from '../../../shell/organization/contracts';
import {
  conflictWords,
  earlierWords,
  FIELD_WORDS,
  LABEL_ONLY,
  mineWords,
  saidBy,
} from './cardWords';
import { CloseQuestion } from './CloseQuestion';
import { refusalOf } from './refusal';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import type {
  CardChange,
  CardConflict,
  CardResult,
  SaidCard,
  SaidRow,
} from '../../../shell/organization/types';

// The sheet that edits the card of one connection. The host holds the card and judges every change: this draws what it says, and sends what the person changed in ONE change. The card is followed while the sheet is open, so what another window saves shows through wherever nothing was changed here.
//
// A CONFLICT writes nothing. The sheet shows nothing else then, and says of each field what another window made of it, and the save goes on once the person has answered for all of them.
//
// A CHANGE WITH NO ANSWER may have been made. The sheet locks and sends the very same change again: the host answers one that it made with its first answer, so it is made once.
//
// ANOTHER SYSTEM behind the connection: what the person says is of the one that they saw when the sheet opened, so that revision is what a change says it has seen. The host writes nothing where the system may be another one since, and the sheet asks whether what is of a system is of this one too.

const TITLE = 48;
const NEW_WORD = '+';
/** Where Home cuts a word. */
const WORD_MAX = 24;
const TAG_MAX = 64;
const NOTE_BYTES = 4096;
const CHANGED_THERE = 'Another window changed it at the same time. Nothing was changed.';
const REPLACED_THERE = 'The connection was replaced. Nothing was changed.';
const WAY_CHANGED_THERE = 'The connection changed. Nothing was changed.';
const UNKNOWN_OUTCOME = 'It is not known whether this was saved.';

/** What another window made of a part of the card that is changed here too. */
type Clash = { readonly of: StepOf; readonly conflict: CardConflict };
/** What a save is made of: the state is of the render before it. */
type Saving = { readonly draft: CardDraft; readonly seen: number };

const NEVER = (): (() => void) => () => undefined;

export type CardSheetProps = {
  readonly target: CardTarget;
  readonly organization: Pick<OrganizationStore, 'followCard' | 'card' | 'change'>;
  readonly onSaved: (saved: SavedCard) => void;
  /** What was not saved, where the sheet is closed and cannot say it. */
  readonly onUnsaved: (unsaved: UnsavedCard) => void;
  readonly onClose: () => void;
  readonly now?: (() => Date) | undefined;
};

const today = (): Date => new Date();

export function CardSheet({
  target,
  organization,
  onSaved,
  onUnsaved,
  onClose,
  now = today,
}: CardSheetProps) {
  const { plugin, key, app, follow } = target;
  const name = useSyncExternalStore(
    follow?.subscribe ?? NEVER,
    follow?.name ?? ((): string => target.name),
  );
  const [card, setCard] = useState<SaidCard | undefined>();
  const [isUnread, setUnread] = useState(false);
  const [draft, setDraft] = useState(NO_DRAFT);
  const [typed, setTyped] = useState('');
  /** The revision that the person had read when the sheet opened. */
  const [seen, setSeen] = useState<number | undefined>();
  const [replaced, setReplaced] = useState<
    { readonly doubt: SaidRow['doubt']; readonly seen: number } | undefined
  >();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | undefined>();
  const [clashes, setClashes] = useState<readonly Clash[]>([]);
  /** The change that got no answer. */
  const [unanswered, setUnanswered] = useState<
    { readonly change: CardChange; readonly of: ReadonlyArray<StepOf | undefined> } | undefined
  >();
  const [asking, setAsking] = useState(false);
  const newLinks = useRef(0);
  /** The sheet was closed while the host had not answered: what it answers then is told, and nothing more is done. */
  const isGone = useRef(false);
  useEffect(() => {
    isGone.current = false;
    return () => {
      isGone.current = true;
    };
  }, []);
  /** Tells why something was not saved, if the sheet is closed. An open one says it itself. */
  const isToldLate = (reason: string): boolean => {
    if (isGone.current) {
      onUnsaved({ name, reason });
    }

    return isGone.current;
  };

  const askId = useId();
  const headId = useId();

  const { followCard } = organization;
  useEffect(
    () =>
      followCard(plugin, key, (said) => {
        setUnread(said === undefined);
        if (said !== undefined) {
          setCard(said);
          setSeen((before) => before ?? said.revision);
        }
      }),
    [followCard, plugin, key],
  );

  const at = `${plugin}/${key}`;
  const full = card === undefined || typed.trim() === '' ? draft : withTag(card, draft, typed);
  const steps = card === undefined ? [] : stepsOf(card, full, at);
  const problem = card === undefined ? undefined : problemOf(card, draft);
  const dirty =
    steps.length > 0 ||
    draft.word !== undefined ||
    problem !== undefined ||
    unanswered !== undefined;
  useHeldDraft(dirty ? `Details of ${clip(name, TITLE)}` : undefined);

  // While a change is saved nothing is taken in: it would be lost with the sheet.
  const edit = (next: CardDraft): void => {
    if (busy) {
      return;
    }

    setFailure(undefined);
    setDraft(next);
  };

  /** Tells what was saved, and closes a sheet that is still open. */
  const finish = (result: CardResult | undefined): void => {
    if (result !== undefined) {
      onSaved({
        plugin,
        key,
        name,
        // What was so before has nothing to undo.
        revision: result.nothing === true ? undefined : result.revision,
        final: result.final,
      });
    }

    if (!isGone.current) {
      onClose();
    }
  };

  /** Sends a change. */
  const send = async (change: CardChange, of: ReadonlyArray<StepOf | undefined>): Promise<void> => {
    let result: CardResult;
    try {
      result = await organization.change(change);
    } catch (error) {
      const refused = refusalOf(error);
      if (isToldLate(refused ?? UNKNOWN_OUTCOME)) {
        return;
      }

      setUnanswered(refused === undefined ? { change, of } : undefined);
      setFailure(refused ?? UNKNOWN_OUTCOME);
      return;
    }

    setUnanswered(undefined);
    const conflicts = result.conflicts ?? [];
    const other = conflicts.find(({ doubt }) => doubt !== undefined);
    if (
      conflicts.length > 0 &&
      isToldLate(
        other === undefined
          ? CHANGED_THERE
          : other.doubt === 'replaced'
            ? REPLACED_THERE
            : WAY_CHANGED_THERE,
      )
    ) {
      return;
    }

    if (other !== undefined) {
      await organization.card(plugin, key).then(setCard, () => undefined);
      setReplaced({ doubt: other.doubt, seen: other.revision });
      return;
    }

    const found = conflicts.flatMap((conflict): Clash[] => {
      const field = of[conflict.step];
      return field === undefined ? [] : [{ of: field, conflict }];
    });
    if (found.length > 0) {
      setClashes(found);
      return;
    }

    finish(result);
  };

  const save = async (of: Saving): Promise<void> => {
    if (busy || card === undefined) {
      return;
    }

    setBusy(true);
    setFailure(undefined);
    const made = stepsOf(card, of.draft, at);
    if (unanswered !== undefined) {
      await send(unanswered.change, unanswered.of);
    } else if (made.length === 0) {
      finish(undefined);
    } else {
      await send(
        { operation: crypto.randomUUID(), seen: of.seen, steps: made.map(({ step }) => step) },
        made.map(({ of: field }) => field),
      );
    }

    setBusy(false);
  };

  const drafted = { draft: full, seen: seen ?? 0 };
  const press = (): void => {
    void save(drafted);
  };

  const answer = (clash: Clash, how: 'mine' | 'theirs'): void => {
    const next: Saving = {
      ...drafted,
      draft: answered(full, clash.of, how, clash.conflict.revision),
    };
    const left = clashes.filter((one) => one !== clash);
    setDraft(next.draft);
    setTyped('');
    setClashes(left);
    if (left.length === 0) {
      void save(next);
    }
  };

  /** What is of a system is said of the one that is there now, or is not said. */
  const answerReplaced = (of: NonNullable<typeof replaced>, keep: boolean): void => {
    if (card === undefined) {
      return;
    }

    // What was typed stays in either case. Without what stood there, the person sees the card before they save it.
    const next: Saving = { ...drafted, draft: sayAgain(card, full, keep), seen: of.seen };
    setDraft(next.draft);
    setTyped('');
    setSeen(of.seen);
    setReplaced(undefined);
    if (keep) {
      void save(next);
    }
  };

  // What a field says of who set it is a hint of a field that has the focus: the sheet opens on the connection that heads it, from which Tab goes to the first field and Enter does nothing.
  const isRead = card !== undefined;
  useEffect(() => {
    if (isRead) {
      document.getElementById(headId)?.focus();
    }
  }, [isRead, headId]);

  // The person pressed Save, and the answer to it is asked for where they look: the one that is safe has the focus. An Enter that is still held down says nothing of another system.
  const firstClash = clashes[0];
  const isAsked = firstClash !== undefined || replaced !== undefined;
  useEffect(() => {
    if (firstClash !== undefined) {
      document.getElementById(askId)?.querySelector('button')?.focus();
    } else if (replaced !== undefined) {
      document
        .getElementById(askId)
        ?.closest('dialog')
        ?.querySelector<HTMLElement>('[data-ov-part="cancel"]')
        ?.focus();
    }
  }, [firstClash, replaced, askId]);

  const ask = (): void => {
    if (dirty) {
      setAsking(true);
    } else {
      onClose();
    }
  };

  const isLocked = card?.locked !== undefined;
  const isFixed = isLocked || unanswered !== undefined;
  const offer = unanswered !== undefined ? 'Try again' : 'Save';
  const blocked =
    unanswered !== undefined ? undefined : (problem ?? (dirty ? undefined : 'No changes'));

  return (
    <>
      <Sheet
        title="Edit details"
        icon="pencil"
        meta={app}
        onClose={ask}
        footer={
          <FormActions
            cancel={{ label: isLocked ? 'Close' : 'Cancel', onSelect: ask }}
            lead={
              <span role="alert">
                {failure === undefined ? null : (
                  <Status role="error" motion="still">
                    {failure}
                  </Status>
                )}
              </span>
            }
            primary={
              isLocked || card === undefined || isAsked
                ? undefined
                : { label: offer, busy, disabledReason: blocked, onSelect: press }
            }
          />
        }
      >
        <Stack gap={12}>
          <div id={headId} tabIndex={-1}>
            <Stack direction="row" gap={8} align="center">
              <Avatar identity={connectionIdentity({ plugin, key, name })} size={20} />
              <Text variant="title">{clip(name, TITLE)}</Text>
            </Stack>
          </div>
          {isLocked ? <Notice tone="warning">{card.locked}</Notice> : null}
          {isUnread ? (
            <Notice tone="error" live="status">
              These details can&apos;t be read now.
            </Notice>
          ) : null}
          {clashes.map((clash, index) => (
            <div key={clash.of} id={index === 0 ? askId : undefined}>
              <Notice
                tone="warning"
                live="alert"
                title={clash.of.startsWith('link:') ? 'Link' : FIELD_WORDS[clash.of as CardField]}
                actions={
                  <>
                    <Button
                      size="compact"
                      onClick={() => {
                        answer(clash, 'theirs');
                      }}
                    >
                      Keep theirs
                    </Button>
                    <Button
                      size="compact"
                      onClick={() => {
                        answer(clash, 'mine');
                      }}
                    >
                      Use mine
                    </Button>
                  </>
                }
              >
                {card === undefined
                  ? ''
                  : `${conflictWords(card, clash.of, clash.conflict, now())} Yours: ${mineWords(card, draft, clash.of)}.`}
              </Notice>
            </div>
          ))}
          {replaced === undefined || card === undefined ? null : (
            <div id={askId}>
              <Earlier
                doubt={replaced.doubt}
                of={earlierOf(card, full)}
                typed={typedOfSystem(full)}
                onAnswer={(keep) => {
                  answerReplaced(replaced, keep);
                }}
              />
            </div>
          )}
          {card === undefined ? (
            isUnread ? null : (
              <Text as="p" tone="muted">
                <Pending>Reading the details…</Pending>
              </Text>
            )
          ) : isAsked ? null : (
            <Fields
              card={card}
              draft={draft}
              typed={typed}
              fixed={isFixed}
              held={isFixed || busy}
              now={now()}
              onDraft={edit}
              onTyped={(text) => {
                if (!busy) {
                  setFailure(undefined);
                  setTyped(text);
                }
              }}
              linkId={() => {
                newLinks.current += 1;
                return `new:${String(newLinks.current)}`;
              }}
            />
          )}
        </Stack>
      </Sheet>
      {asking ? (
        <CloseQuestion
          unanswered={
            busy || unanswered !== undefined ? 'The details may still be saved.' : undefined
          }
          onConfirm={onClose}
          onCancel={() => {
            setAsking(false);
          }}
        />
      ) : null}
    </>
  );
}

type FieldsProps = {
  readonly card: SaidCard;
  readonly draft: CardDraft;
  /** The tag that is typed and not added yet. */
  readonly typed: string;
  /** Nothing can be changed now: the sheet says why. */
  readonly fixed: boolean;
  /** The fields keep what they have: nothing can be changed, or a change is being saved. */
  readonly held: boolean;
  readonly now: Date;
  readonly onDraft: (draft: CardDraft) => void;
  readonly onTyped: (text: string) => void;
  readonly linkId: () => string;
};

function Fields({ card, draft, typed, fixed, held, now, onDraft, onTyped, linkId }: FieldsProps) {
  const value = (field: CardField): string => valueIn(card, draft, field);
  const change =
    (field: CardField) =>
    (text: string): void => {
      onDraft(withField(card, draft, field, text));
    };

  const said = (field: CardField) => tip(saidBy(card[field], now));
  const off = fixed ? { disabledReason: 'Cannot be changed now' } : {};
  // The size of a note is said once it comes near the most.
  const note = value('note');
  const earlier = earlierOf(card, draft);
  // One that a newer version said is there as it is stored.
  const importance = card.criticality.value;
  return (
    <>
      <SectionCard title="About" level={3} pad>
        <Stack gap={12}>
          {earlier.length === 0 ? null : (
            <Earlier
              doubt={doubtOf(card)}
              of={earlier}
              onAnswer={
                fixed
                  ? undefined
                  : (keep) => {
                      onDraft(sayAgain(card, draft, keep));
                    }
              }
            />
          )}
          <Environment card={card} draft={draft} held={held} onDraft={onDraft} now={now} />
          <Field label="Importance" readOnly={held} {...said('criticality')}>
            <SegmentedControl
              label="Importance"
              value={value('criticality')}
              onValueChange={change('criticality')}
              options={[
                { value: '', label: 'Not set', ...off },
                { value: 'critical', label: 'Critical', ...off },
                ...(importance === '' || importance === 'critical'
                  ? []
                  : [{ value: importance, label: importance, ...off }]),
              ]}
            />
          </Field>
          <Field label="Owner" readOnly={held} {...said('owner')}>
            <TextInput
              value={value('owner')}
              onValueChange={change('owner')}
              placeholder="A person or a team"
            />
          </Field>
          <Tags
            card={card}
            draft={draft}
            typed={typed}
            fixed={fixed}
            held={held}
            now={now}
            onDraft={onDraft}
            onTyped={onTyped}
          />
          <Field
            label="Note"
            help="Plugins can read this. No passwords or tokens."
            readOnly={held}
            {...said('note')}
          >
            <TextArea
              value={note}
              rows={3}
              maxBytes={note.length > NOTE_BYTES / 2 ? NOTE_BYTES : undefined}
              onValueChange={change('note')}
            />
          </Field>
        </Stack>
      </SectionCard>
      <Links
        card={card}
        draft={draft}
        fixed={fixed}
        held={held}
        now={now}
        onDraft={onDraft}
        linkId={linkId}
      />
    </>
  );
}

type PartProps = Pick<FieldsProps, 'card' | 'draft' | 'fixed' | 'held' | 'onDraft'>;

/** What was said of the system that was there before: it is said again of this one, or taken off. */
function Earlier({
  doubt,
  of,
  typed,
  onAnswer,
}: {
  readonly doubt: SaidRow['doubt'];
  readonly of: readonly CardPart[];
  readonly typed?: readonly CardPart[] | undefined;
  readonly onAnswer: ((keep: boolean) => void) | undefined;
}) {
  return (
    <Notice
      actions={
        onAnswer === undefined ? undefined : (
          <>
            <Button
              size="compact"
              onClick={() => {
                onAnswer(true);
              }}
            >
              Keep
            </Button>
            <Button
              size="compact"
              onClick={() => {
                onAnswer(false);
              }}
            >
              {/* Nothing stands there of the earlier one: there is nothing to clear. */}
              {of.length === 0 ? 'Back' : 'Clear'}
            </Button>
          </>
        )
      }
    >
      {earlierWords(doubt, of, typed)}
    </Notice>
  );
}

function Environment({
  card,
  draft,
  held,
  onDraft,
  now,
}: Omit<PartProps, 'fixed'> & Pick<FieldsProps, 'now'>) {
  const { word } = draft;
  const chosen = word === undefined ? valueIn(card, draft, 'environment') : NEW_WORD;
  const isMissing =
    chosen !== '' && word === undefined && !card.words.some(({ id }) => id === chosen);
  return (
    <>
      <Field
        label="Environment"
        help={LABEL_ONLY}
        readOnly={held}
        {...tip(saidBy(card.environment, now))}
      >
        <Select
          value={chosen}
          onValueChange={(next) => {
            onDraft(
              next === NEW_WORD
                ? withWord(card, draft, { id: `w_${crypto.randomUUID()}`, label: '' })
                : withField(card, draft, 'environment', next),
            );
          }}
          options={[
            { value: '', label: 'Not set' },
            ...card.words.map(({ id, label, production }) => ({
              value: id,
              label: production && id !== 'production' ? `${label} (counts as production)` : label,
            })),
            ...(isMissing ? [{ value: chosen, label: 'Not known here', disabled: true }] : []),
            { value: NEW_WORD, label: 'New environment…' },
          ]}
        />
      </Field>
      {word === undefined ? null : (
        <>
          <Field label="New environment" required readOnly={held}>
            <TextInput
              autoFocus
              value={word.label}
              maxLength={WORD_MAX}
              onValueChange={(label) => {
                onDraft(withWord(card, draft, { ...word, label }));
              }}
            />
          </Field>
          <Field label="Counts as production" required readOnly={held}>
            <Select
              value={word.production === undefined ? '' : word.production ? 'yes' : 'no'}
              placeholder="Yes or no"
              options={[
                { value: 'yes', label: 'Yes' },
                { value: 'no', label: 'No' },
              ]}
              onValueChange={(next) => {
                onDraft(withWord(card, draft, { ...word, production: next === 'yes' }));
              }}
            />
          </Field>
        </>
      )}
    </>
  );
}

function Tags({
  card,
  draft,
  typed,
  fixed,
  held,
  now,
  onDraft,
  onTyped,
}: PartProps & Pick<FieldsProps, 'typed' | 'now' | 'onTyped'>) {
  const tags = tagsIn(card, draft);
  // Backspace in the empty field takes the last tag off. A key that is held down takes one.
  const onKeyDown = (event: KeyboardEvent): void => {
    const last = tags.at(-1);
    if (
      event.key === 'Backspace' &&
      !event.repeat &&
      typed === '' &&
      last !== undefined &&
      !fixed &&
      event.target instanceof HTMLInputElement &&
      !event.nativeEvent.isComposing
    ) {
      onDraft(withoutTag(card, draft, last.text));
    }
  };

  return (
    <Field label="Tags" readOnly={held}>
      {/* The keys of the field reach this element as they bubble. */}
      <div role="presentation" onKeyDown={onKeyDown}>
        <TextInput
          value={typed}
          placeholder="Add a tag"
          maxLength={TAG_MAX}
          onValueChange={onTyped}
          onCommit={() => {
            onDraft(withTag(card, draft, typed));
            onTyped('');
          }}
        />
      </div>
      {/* A row below the control: the kit holds it in the control's track, and the label stays beside the input. */}
      {tags.length === 0 ? null : (
        <RovingGroup label="Tags on this card" gap={4} wrap>
          {tags.map(({ text, by, at }) => {
            const who =
              at === undefined ? {} : tip(saidBy({ set: true, revision: 1, by, at }, now));
            return !fixed ? (
              <Chip
                key={text}
                {...who}
                onRemove={() => {
                  onDraft(withoutTag(card, draft, text));
                }}
              >
                {text}
              </Chip>
            ) : (
              <Chip key={text} {...who}>
                {text}
              </Chip>
            );
          })}
        </RovingGroup>
      )}
    </Field>
  );
}

function Links({
  card,
  draft,
  fixed,
  held,
  now,
  onDraft,
  linkId,
}: PartProps & Pick<FieldsProps, 'now' | 'linkId'>) {
  const links = linksIn(card, draft);
  const add = useRef<HTMLDivElement>(null);
  return (
    <SectionCard title="Links" level={3} pad>
      <Stack gap={8}>
        {links.map((link, index) => {
          const stored = card.links.find(({ id }) => id === link.id);
          return (
            <div
              key={link.id}
              role="group"
              aria-label={`Link ${String(index + 1)}`}
              {...(stored === undefined ? {} : tip(saidBy({ ...stored, set: true }, now)))}
            >
              <Stack direction="row" gap={8} align="center">
                <TextInput
                  label="Title"
                  placeholder="Title"
                  width="normal"
                  value={link.title}
                  readOnly={held}
                  autoFocus={stored === undefined}
                  onValueChange={(title) => {
                    onDraft(withLink(card, draft, { ...link, title }));
                  }}
                />
                <TextInput
                  label="Address"
                  placeholder="https://"
                  width="fill"
                  value={link.address}
                  readOnly={held}
                  onValueChange={(address) => {
                    onDraft(withLink(card, draft, { ...link, address }));
                  }}
                />
                {fixed ? null : (
                  <IconButton
                    icon="close"
                    label={`Remove link ${String(index + 1)}`}
                    onClick={() => {
                      onDraft(withoutLink(card, draft, link.id));
                      add.current?.querySelector('button')?.focus();
                    }}
                  />
                )}
              </Stack>
            </div>
          );
        })}
        {fixed ? (
          links.length === 0 ? (
            <Text tone="muted">None</Text>
          ) : null
        ) : (
          <div ref={add}>
            <Button
              size="compact"
              icon="plus"
              onClick={() => {
                onDraft(withLink(card, draft, { id: linkId(), title: '', address: '' }));
              }}
            >
              Add link
            </Button>
          </div>
        )}
      </Stack>
    </SectionCard>
  );
}
