import {
  Avatar,
  Button,
  Field,
  FileButton,
  FormActions,
  GlyphPicker,
  Icon,
  Pending,
  SegmentedControl,
  SwatchPicker,
  TextInput,
  useTheme,
  type IconName,
  type IdentityRef,
} from '@omniviewdev/kit';
import { ConnectionSheet } from '../../../shell/organization/environment';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useMemo, useRef, useState } from 'react';
import { CENTRED, cropped, isBlank, type Crop } from './crop';
import type {
  ConnectionLook,
  ConnectionLooksApi,
  ConnectionLookState,
  IdentityChange,
  LookStyle,
  LookTone,
} from '../../../shell/connections/contracts';
import styles from './IdentityEditor.module.css';
import { PictureChoice, PictureCrop } from './PictureCrop';
import type { HostConnection } from '../../../shell/connections/types';
import { Late, within } from '../../../shell/within';
import { isLost, verbFailure } from '../../../shell/connections/words';

// The editor of how a connection looks: its name, its colour, and its letters, a glyph or a picture. What it draws on the left is the tile itself, at every size it is drawn at and in a row, on this theme and on the other. The default (the
// letters and the colour with nothing chosen) is the host's to say, for the name as it is typed; nothing here works one out. Nothing is stored before Save, which stores only what differs from the default.

type Shows = 'letters' | 'glyph' | 'picture';

/** An image the person chose: its address for the preview, and its bytes until the host has them. `id` is the host's, for one it has. */
type OwnGlyph = {
  readonly src: string;
  readonly id: string;
  readonly file?: { readonly name: string; readonly base64: string };
};
type ChosenPicture = {
  readonly image: HTMLImageElement;
  readonly name?: string | undefined;
  readonly id?: string | undefined;
};

type Draft = {
  readonly name: string;
  readonly shows: Shows;
  readonly letters: string;
  /** A glyph of the kit, or `OWN`. */
  readonly glyph: string | null;
  readonly own: OwnGlyph | undefined;
  readonly picture: ChosenPicture | undefined;
  readonly crop: Crop;
  readonly tone: LookTone | null;
};

const OWN = 'own-glyph';
const SIZES = [16, 20, 24, 28, 40] as const;
/** The side of the picture that is sent, and of the one the preview draws. */
const SENT = 256;
const PREVIEWED = 128;
const MAX_FILE = 32 << 20;
const MAX_GLYPH = 256 << 10;

const TONES: ReadonlyArray<{ readonly color: LookTone; readonly label: string }> = [
  { color: 'blue', label: 'Blue' },
  { color: 'purple', label: 'Purple' },
  { color: 'teal', label: 'Teal' },
  { color: 'pink', label: 'Pink' },
  { color: 'neutral', label: 'Gray' },
  { color: 'orange', label: 'Orange' },
  { color: 'green', label: 'Green' },
  { color: 'red', label: 'Red' },
];

const GLYPHS: readonly IconName[] = [
  'server',
  'cloud',
  'globe',
  'database',
  'house',
  'building-2',
  'flask-conical',
  'rocket',
  'shield',
  'lock',
  'zap',
  'star',
  'box',
  'boxes',
  'container',
  'cpu',
  'network',
  'layers',
  'compass',
  'map-pin',
  'gauge',
  'activity',
  'beaker',
  'bug',
  'wrench',
  'radar',
  'webhook',
  'waypoints',
  'workflow',
  'puzzle',
  'umbrella',
  'ship',
  'key-round',
  'users',
  'square-terminal',
  'hard-drive',
  'cable',
  'route',
  'cloud-lightning',
  'ruler',
  'target',
  'eye',
  'heart-pulse',
  'ethernet-port',
  'memory-stick',
  'brick-wall',
  'archive',
  'fingerprint',
];

const sourceNameOf = (connection: HostConnection): string =>
  connection.sourceName ?? connection.name;

/** What the editor opens with: what is stored. */
function draftOf(
  connection: HostConnection,
  { name, look, src }: ConnectionLookState,
  stored: HTMLImageElement | undefined,
): Draft {
  const own =
    look.mask === true && look.asset !== undefined && src !== undefined
      ? { src, id: look.asset }
      : undefined;
  const picture = stored === undefined ? undefined : { image: stored, id: look.asset };
  return {
    name: name === undefined || name === '' ? sourceNameOf(connection) : name,
    shows:
      picture !== undefined
        ? 'picture'
        : own !== undefined || look.icon !== undefined
          ? 'glyph'
          : 'letters',
    letters: look.letters ?? '',
    glyph: own === undefined ? (look.icon ?? null) : OWN,
    own,
    picture,
    crop: CENTRED,
    tone: look.tone ?? null,
  };
}

const characters = new Intl.Segmenter();

/** What draws nothing by itself. */
const UNSEEN = /^[\s\p{C}\p{Default_Ignorable_Code_Point}]*$/u;

/** The first two characters as a person sees them, as the host counts them: a flag or a letter with its marks is one, and what is not seen is none. */
const twoOf = (text: string): string =>
  Array.from(characters.segment(text), ({ segment }) => segment)
    .filter((character) => !UNSEEN.test(character))
    .slice(0, 2)
    .join('');

/** In upper case first: one letter can be more there. */
const lettersOf = (draft: Draft): string => twoOf(draft.letters.toUpperCase());

/** How the tile is drawn for the draft, over how it is with nothing chosen. `shot` is the crop, drawn. */
function styleOf(draft: Draft, base: LookStyle, shot: string | undefined): LookStyle {
  const tone = draft.tone ?? base.tone;
  if (draft.shows === 'picture' && draft.picture !== undefined) {
    return { letters: base.letters, src: shot ?? draft.picture.image.src, tone };
  }

  if (draft.shows === 'glyph' && draft.glyph !== null) {
    return draft.glyph === OWN && draft.own !== undefined
      ? { letters: base.letters, src: draft.own.src, mode: 'mask', tone }
      : { letters: base.letters, icon: draft.glyph, tone };
  }

  const letters = draft.shows === 'letters' ? lettersOf(draft) : '';
  return letters === '' ? { ...base, tone } : { letters, tone };
}

/** Whether nothing of the draft differs from the default. */
const isPlain = (draft: Draft, source: string): boolean =>
  (draft.name.trim() === '' || draft.name.trim() === source) &&
  draft.tone === null &&
  (draft.shows === 'letters'
    ? lettersOf(draft) === ''
    : draft.shows === 'glyph'
      ? draft.glyph === null
      : draft.picture === undefined);

/** The name as Save would store it: empty for the connection's own. */
const nameOf = (draft: Draft, source: string): string => {
  const name = draft.name.trim();
  return name === source ? '' : name;
};

/** What tells the looks of two drafts apart: what each would store. */
const lookKeyOf = (draft: Draft): string =>
  JSON.stringify([
    draft.tone,
    draft.shows === 'letters'
      ? lettersOf(draft)
      : draft.shows === 'glyph'
        ? draft.glyph === null
          ? ''
          : ['glyph', draft.glyph, draft.own?.id]
        : draft.picture === undefined
          ? ''
          : ['picture', draft.picture.image.src, draft.crop],
  ]);

const isSameLook = (a: ConnectionLook, b: ConnectionLook): boolean =>
  a.letters === b.letters &&
  a.icon === b.icon &&
  a.asset === b.asset &&
  (a.mask ?? false) === (b.mask ?? false) &&
  a.tone === b.tone;

const NOT_SAVED = 'The identity was not saved.';
const UNKNOWN = 'The host did not answer. It is not known whether this was saved.';
const BLANK = 'The picture is blank.';

async function loaded(src: string): Promise<HTMLImageElement> {
  const image = new Image();
  image.src = src;
  await image.decode();
  if (image.naturalWidth === 0 || image.naturalHeight === 0) {
    throw new Error('The picture has no size.');
  }

  return image;
}

class Blank extends Error {}

/** The image at an address, once it is known to show something. */
async function drawable(src: string): Promise<HTMLImageElement> {
  const image = await loaded(src);
  if (isBlank(image)) {
    throw new Blank(BLANK);
  }

  return image;
}

async function base64Of(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let text = '';
  for (let at = 0; at < bytes.length; at += 0x8000) {
    text += String.fromCharCode(...bytes.subarray(at, at + 0x8000));
  }

  return btoa(text);
}

/** The tile at every size and in a row, on one theme. */
function Tiles({
  identity,
  name,
  look,
  connected,
  theme,
}: {
  readonly identity: IdentityRef;
  readonly name: string;
  readonly look: LookStyle;
  readonly connected: boolean;
  readonly theme: string | undefined;
}) {
  return (
    <div className={styles.half} data-ov-area="content" data-ov-theme={theme}>
      <div className={styles.sizes}>
        {SIZES.map((size) => (
          <span key={size}>
            <Avatar identity={identity} size={size} preview={look} />
            {size}
          </span>
        ))}
      </div>
      <div className={styles.row}>
        <Avatar identity={identity} size={16} connected={connected} preview={look} />
        <span className={styles.name}>{name}</span>
      </div>
    </div>
  );
}

export type IdentityEditorProps = {
  readonly connection: HostConnection;
  readonly looks: ConnectionLooksApi;
  /** The host has another name or look for the connection. */
  readonly onSaved: () => Promise<unknown>;
  readonly onClose: () => void;
};

/** Reads what is stored and opens the form with it. */
export function IdentityEditor({ connection, looks, onSaved, onClose }: IdentityEditorProps) {
  const [opened, setOpened] = useState<{
    readonly state: ConnectionLookState;
    readonly picture: HTMLImageElement | undefined;
  }>();
  const [failure, setFailure] = useState<string>();
  const { plugin, key } = connection;
  const [name] = useState(connection.name);
  useEffect(() => {
    let live = true;
    void (async () => {
      try {
        const state = await looks.read(plugin, key, name);
        const { look, src } = state;
        // A picture that is gone is none: the person chooses another.
        const picture =
          look.asset === undefined || look.mask === true || src === undefined
            ? undefined
            : await loaded(src).catch(() => undefined);
        if (live) {
          setOpened({ state, picture });
        }
      } catch (error) {
        if (live) {
          setFailure(verbFailure(error, 'The identity could not be read.'));
        }
      }
    })();
    return () => {
      live = false;
    };
  }, [looks, plugin, key, name]);
  if (opened !== undefined) {
    return (
      <Form
        connection={connection}
        looks={looks}
        onSaved={onSaved}
        onClose={onClose}
        state={opened.state}
        picture={opened.picture}
      />
    );
  }

  return (
    <ConnectionSheet
      of={connection}
      title="Edit identity"
      icon="pencil"
      meta={connection.name}
      onClose={onClose}
      footer={
        <FormActions
          cancel={{ label: failure === undefined ? 'Cancel' : 'Close', onSelect: onClose }}
        />
      }
    >
      <div className={failure === undefined ? styles.reading : undefined}>
        {failure === undefined ? (
          <Pending>Reading…</Pending>
        ) : (
          <p className={styles.failure} role="alert">
            <Icon name="status-error" />
            {failure}
          </p>
        )}
      </div>
    </ConnectionSheet>
  );
}

function Form({
  connection,
  looks,
  onSaved,
  onClose,
  state,
  picture,
}: IdentityEditorProps & {
  readonly state: ConnectionLookState;
  readonly picture: HTMLImageElement | undefined;
}) {
  const { plugin, key } = connection;
  // What the editor was opened for: a change that comes in meanwhile does not take what is typed away.
  const [subject] = useState(connection);
  const source = sourceNameOf(subject);
  const [opened] = useState(() => draftOf(subject, state, picture));
  const [draft, setDraft] = useState(opened);
  const [base, setBase] = useState(state.default);
  const [shot, setShot] = useState<{ readonly of: HTMLImageElement; readonly src: string }>();
  // The name and the look that the draft stands over: those it was opened on, or those a person was told of since.
  const [over, setOver] = useState({ name: state.name ?? '', revision: state.revision });
  // What was sent and never answered: the host may have it.
  const unheard = useRef<readonly IdentityChange[]>([]);
  // Another after every change and every save, and once the editor is gone: a late answer is for the one it was asked in.
  const turn = useRef(0);
  useEffect(
    () => () => {
      turn.current += 1;
    },
    [],
  );
  const [saving, setSaving] = useState(false);
  // What is on its way is not changed under it. Set in the handler itself: a drag that goes on, or a file dialog that was open, knows nothing of a control that is shut.
  const isSaving = useRef(false);
  // An SVG or a picture that was chosen is still read or stored: Save waits for it, or it would save without it. A newer choice of what is shown takes its place, and what comes of it then is nobody's.
  const [adding, setAdding] = useState<'SVG' | 'picture'>();
  const chosenLast = useRef(0);
  // The picture was chosen or taken away here: the control that did it is gone, and what takes its place takes the focus.
  const [turned, setTurned] = useState(false);
  const [problem, setProblem] = useState<string>();
  const identity = useMemo(() => connectionIdentity(subject), [subject]);
  const { scheme } = useTheme().activeTheme;
  const change = (patch: Partial<Draft>) => {
    if (isSaving.current) {
      return;
    }

    turn.current += 1;
    if ('shows' in patch || 'glyph' in patch || 'picture' in patch) {
      chosenLast.current += 1;
      setAdding(undefined);
    }

    setProblem(undefined);
    setDraft((now) => ({ ...now, ...patch }));
  };

  // The default follows the name as it is typed. Of two answers the one to the last question is drawn.
  const asked = draft.name.trim();
  useEffect(() => {
    let live = true;
    looks.read(plugin, key, asked).then(
      (answer) => {
        if (live) {
          setBase(answer.default);
        }
      },
      () => undefined, // The preview keeps the default it has; Save says what is wrong.
    );
    return () => {
      live = false;
    };
  }, [looks, plugin, key, asked]);

  // The crop is drawn once a frame at most, however fast it is dragged.
  const { picture: chosen, crop } = draft;
  useEffect(() => {
    if (chosen === undefined) {
      return undefined;
    }

    const frame = requestAnimationFrame(() => {
      setShot({ of: chosen.image, src: cropped(chosen.image, crop, PREVIEWED) });
    });
    return () => {
      cancelAnimationFrame(frame);
    };
  }, [chosen, crop]);

  // The addresses of the files that were chosen are let go with the editor.
  const urls = useRef<string[]>([]);
  useEffect(() => {
    const { current } = urls;
    return () => {
      for (const url of current) {
        URL.revokeObjectURL(url);
      }
    };
  }, []);

  /** Adds what `read` makes of a chosen file, unless something else was chosen meanwhile, a file that is `refused` too. */
  const add = async (
    what: 'SVG' | 'picture',
    refused: string | undefined,
    read: () => Promise<Partial<Draft>>,
    failure: (error: unknown) => string,
  ): Promise<void> => {
    if (isSaving.current) {
      return;
    }

    chosenLast.current += 1;
    const mine = chosenLast.current;
    setProblem(refused);
    setAdding(refused === undefined ? what : undefined);
    if (refused !== undefined) {
      return;
    }

    try {
      const patch = await within(read());
      if (chosenLast.current === mine) {
        setTurned(what === 'picture');
        change(patch);
      }
    } catch (error) {
      if (chosenLast.current === mine) {
        setAdding(undefined);
        setProblem(error instanceof Blank ? BLANK : failure(error));
      }
    }
  };

  const choosePicture = async (file: File): Promise<void> => {
    await add(
      'picture',
      file.size > MAX_FILE ? 'The picture is larger than 32 MB.' : undefined,
      async () => {
        const url = URL.createObjectURL(file);
        urls.current.push(url);
        return { picture: { image: await drawable(url), name: file.name }, crop: CENTRED };
      },
      () => 'The picture cannot be read.',
    );
  };

  const addGlyph = async (file: File): Promise<void> => {
    await add(
      'SVG',
      file.size > MAX_GLYPH ? 'The SVG is larger than 256 KB.' : undefined,
      async () => {
        const base64 = await base64Of(file);
        const { id, src } = await looks.put(file.name, base64);
        await drawable(src);
        return { own: { id, src, file: { name: file.name, base64 } }, glyph: OWN };
      },
      (error) => verbFailure(error, 'The SVG could not be added.'),
    );
  };

  /** What the draft stores. An image is stored first, again where the host had it: one that nothing refers to is let go after a while. */
  const lookOf = async (): Promise<ConnectionLook> => {
    const tone = draft.tone === null ? {} : { tone: draft.tone };
    const letters = lettersOf(draft);
    if (draft.shows === 'letters') {
      return letters === '' ? tone : { ...tone, letters };
    }

    if (draft.shows === 'glyph') {
      if (draft.glyph !== OWN || draft.own === undefined) {
        return draft.glyph === null ? tone : { ...tone, icon: draft.glyph };
      }

      const { file, id } = draft.own;
      return {
        ...tone,
        asset: file === undefined ? id : (await looks.put(file.name, file.base64)).id,
        mask: true,
      };
    }

    if (draft.picture === undefined) {
      return tone;
    }

    if (draft.picture.id !== undefined && draft.crop === CENTRED) {
      return { ...tone, asset: draft.picture.id };
    }

    const png = cropped(draft.picture.image, draft.crop, SENT);
    return { ...tone, asset: (await looks.put('picture.png', png.slice(png.indexOf(',') + 1))).id };
  };

  const isRenamed = nameOf(draft, source) !== nameOf(opened, source);
  const isRestyled = lookKeyOf(draft) !== lookKeyOf(opened);

  /** Sends a change. Answers `null` once the host has it, and what another window made of the connection meanwhile. A change of this window's own that was never answered is not another window's. */
  const send = async (asked: IdentityChange): Promise<ConnectionLookState | null> => {
    const now = await looks.save(plugin, key, asked);
    if (now === null) {
      return null;
    }

    const { name = '', look, revision } = now;
    const sent = [asked, ...unheard.current];
    const isOurs =
      (asked.name === undefined || name === asked.was || sent.some((one) => one.name === name)) &&
      (asked.look === undefined ||
        revision === asked.revision ||
        sent.some((one) => one.look !== undefined && isSameLook(one.look, look)));
    if (!isOurs) {
      return now;
    }

    const isThere =
      (asked.name === undefined || asked.name === name) &&
      (asked.look === undefined || isSameLook(asked.look, look));
    return isThere
      ? null
      : looks.save(plugin, key, {
          ...asked,
          ...(asked.name === undefined ? {} : { was: name }),
          revision,
        });
  };

  // Only what was changed is sent: another window may have changed the rest since this one was opened.
  const save = async (): Promise<void> => {
    turn.current += 1;
    const mine = turn.current;
    isSaving.current = true;
    setSaving(true);
    setProblem(undefined);
    // However the save ends, and whatever became of the draft: the sheet is the person's again.
    const end = () => {
      isSaving.current = false;
      setSaving(false);
    };

    let asked: IdentityChange;
    try {
      asked = {
        ...(isRenamed ? { name: nameOf(draft, source), was: over.name } : {}),
        ...(isRestyled ? { look: await within(lookOf()) } : {}),
        revision: over.revision,
      };
    } catch (error) {
      setProblem(verbFailure(error, NOT_SAVED));
      end();
      return;
    }

    const heard = async (now: ConnectionLookState | null): Promise<void> => {
      if (now === null) {
        // The list is read again by itself where this read fails.
        await within(onSaved()).catch(() => undefined);
        if (turn.current === mine) {
          onClose();
        }
      } else if (turn.current === mine) {
        setOver({ name: now.name ?? '', revision: now.revision });
        setProblem('The identity was changed in another window. Save to replace it.');
      }
    };

    const answer = send(asked);
    try {
      await heard(await within(answer));
    } catch (error) {
      const isLate = error instanceof Late;
      if (!isLate && !isLost(error)) {
        setProblem(verbFailure(error, NOT_SAVED));
        return;
      }

      unheard.current = [asked, ...unheard.current];
      setProblem(UNKNOWN);
      if (isLate) {
        answer.then(heard).catch((later: unknown) => {
          if (turn.current === mine && !isLost(later)) {
            setProblem(verbFailure(later, NOT_SAVED));
          }
        });
      }
    } finally {
      end();
    }
  };

  const plain = isPlain(draft, source);
  const dirty = isRenamed || isRestyled;
  const held = saving ? 'Saving' : undefined;
  const style = styleOf(
    draft,
    base,
    shot !== undefined && shot.of === chosen?.image ? shot.src : undefined,
  );
  const shownName = asked === '' ? source : asked;
  return (
    <ConnectionSheet
      of={subject}
      title="Edit identity"
      data-ov-form="identity"
      icon="pencil"
      meta={subject.name}
      onClose={onClose}
      closeDisabledReason={held}
      footer={
        <FormActions
          lead={
            <span className={styles.lead}>
              <Button
                variant="ghost"
                icon="rotate-ccw"
                disabledReason={held ?? (plain ? 'Nothing differs from the default' : undefined)}
                onClick={() => {
                  change({
                    name: source,
                    shows: 'letters',
                    letters: '',
                    glyph: null,
                    picture: undefined,
                    crop: CENTRED,
                    tone: null,
                  });
                }}
              >
                Reset to default
              </Button>
              {adding === undefined ? null : (
                <span className={styles.adding} role="status">
                  {`Adding the ${adding}…`}
                </span>
              )}
              {problem === undefined ? null : (
                <span className={styles.failure} role="alert">
                  <Icon name="status-error" />
                  {problem}
                </span>
              )}
            </span>
          }
          cancel={{ label: 'Cancel', onSelect: onClose, disabledReason: held }}
          primary={{
            label: 'Save',
            busy: saving,
            disabledReason:
              held ??
              (adding === undefined ? undefined : `The ${adding} is being added`) ??
              (dirty ? undefined : 'Nothing changed'),
            onSelect: () => {
              void save();
            },
          }}
        />
      }
    >
      <div className={styles.editor}>
        <div className={styles.preview} role="group" aria-label="Preview">
          <Tiles
            identity={identity}
            name={shownName}
            look={style}
            connected={subject.state === 'connected'}
            theme={undefined}
          />
          <Tiles
            identity={identity}
            name={shownName}
            look={style}
            connected={subject.state === 'connected'}
            theme={scheme === 'light' ? 'void' : 'light'}
          />
        </div>
        {/* What is on its way is not changed under it. */}
        <div className={styles.fields} inert={saving}>
          <Field label="Name" layout="stacked">
            <TextInput
              disabledReason={held}
              width="fill"
              value={draft.name}
              placeholder={source}
              onValueChange={(name) => {
                change({ name });
              }}
            />
          </Field>
          <Field label="Color" layout="stacked">
            <SwatchPicker<LookTone>
              disabledReason={held}
              palette="identity"
              options={TONES}
              value={draft.tone}
              auto={{
                color: base.tone ?? 'neutral',
                label: 'Auto',
                onSelect: () => {
                  change({ tone: null });
                },
              }}
              onValueChange={(tone) => {
                change({ tone });
              }}
            />
          </Field>
          <Field label="Shows" layout="stacked">
            <SegmentedControl
              disabledReason={held}
              label="Shows"
              value={draft.shows}
              options={[
                { value: 'letters', label: 'Letters' },
                { value: 'glyph', label: 'Glyph' },
                { value: 'picture', label: 'Picture' },
              ]}
              onValueChange={(shows) => {
                setTurned(false);
                change({ shows });
              }}
            />
          </Field>
          <div className={styles.stage}>
            {draft.shows === 'letters' ? (
              <div className={styles.letters}>
                <TextInput
                  disabledReason={held}
                  label="Letters"
                  width="fill"
                  maxLength={24}
                  value={draft.letters}
                  placeholder={base.letters}
                  onValueChange={(letters) => {
                    change({ letters: twoOf(letters) });
                  }}
                />
              </div>
            ) : draft.shows === 'glyph' ? (
              <GlyphPicker
                disabledReason={held}
                label="Glyph"
                search="Search glyphs"
                glyphs={GLYPHS}
                trailing={
                  draft.own === undefined
                    ? undefined
                    : [{ id: OWN, label: 'Your SVG', visual: { src: draft.own.src, mode: 'mask' } }]
                }
                value={draft.glyph}
                onValueChange={(glyph) => {
                  change({ glyph });
                }}
                actions={
                  <FileButton
                    disabledReason={held}
                    icon="plus"
                    accept={['.svg']}
                    onFiles={([file]) => {
                      if (file !== undefined) {
                        void addGlyph(file);
                      }
                    }}
                  >
                    Add SVG…
                  </FileButton>
                }
              />
            ) : chosen === undefined ? (
              <PictureChoice
                locked={held}
                takesFocus={turned}
                onFile={(file) => {
                  void choosePicture(file);
                }}
              />
            ) : (
              <PictureCrop
                locked={held}
                takesFocus={turned}
                picture={chosen.image}
                name={chosen.name}
                crop={crop}
                onCrop={(next) => {
                  change({ crop: next });
                }}
                onFile={(file) => {
                  void choosePicture(file);
                }}
                onRemove={() => {
                  setTurned(true);
                  change({ picture: undefined });
                }}
              />
            )}
          </div>
        </div>
      </div>
    </ConnectionSheet>
  );
}
