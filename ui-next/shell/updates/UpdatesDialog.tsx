import {
  Button,
  FormActions,
  Notice,
  ProgressBar,
  Sheet,
  Text,
  TextInput,
  ValueChange,
} from '@omniviewdev/kit';
import {
  lazy,
  Suspense,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type ReactNode,
} from 'react';
import { BeforeUpdate, holdsBack } from '../whats-new/BeforeUpdate';
import { NewsBoundary } from '../whats-new/NewsBoundary';
import { copyToClipboard } from '../panel/logs/clipboard';
import { packageSize } from '../plugins-page/ReleasePanels';
import type PluginSectionView from './PluginSection';
import { BUSY_STATES, type Updates, type UpdatesSnapshot } from './store';
import { updatedTogether, type PluginUpdate, type UpdateStatus } from './types';
import styles from './UpdatesDialog.module.css';
import { useNotes } from './useNotes';
import {
  bytesOf,
  channelName,
  checkedLine,
  percentOf,
  publishedDay,
  restartLabel,
  stateSentence,
} from './words';

export const UPDATES_TITLE = 'Software update';
/** How many changes are listed before `Show all`. */
export const CHANGES_SHOWN = 12;
// Commit types a person running the app cannot notice.
const UNSEEN = /^(?:test|docs|build|ci|chore|refactor|style)(?:\([^)]*\))?!?:/u;

// A chunk that failed once stays failed in this window (an engine may keep the failed module), so what is offered is a new window.
const PluginSection = lazy(async () =>
  import('./PluginSection').catch(() => ({
    default: ({ reload }: ComponentProps<typeof PluginSectionView>) => (
      <>
        <Text tone="muted">
          The plugin updates could not be shown. Reload the window to try again.
        </Text>
        <Button size="row" icon="refresh" onClick={reload}>
          Reload window
        </Button>
      </>
    ),
  })),
);

type Actions = ComponentProps<typeof FormActions>;

/** One primary button for the state, and Later or Close beside it. Where the app has nothing to take and plugins have (`pluginsFirst`), the check steps back: their update is the main button. */
function footerOf(
  updates: Updates,
  { status, checking, restart, error }: UpdatesSnapshot,
  disabled: string | undefined,
  pluginsFirst: boolean,
): Actions {
  const close = { label: 'Close', onSelect: updates.close };
  const later = { label: 'Later', onSelect: updates.close };
  if (restart.phase === 'restarting') {
    return {
      primary: { label: 'Restarting…', disabledReason: disabled, onSelect: () => undefined },
    };
  }

  // Restart is not offered again: the host still holds the one it accepted.
  if (restart.phase === 'stuck') {
    return { cancel: close };
  }

  if (restart.phase === 'confirm') {
    return {
      primary: {
        label: 'Restart anyway',
        onSelect: () => {
          void updates.restartAnyway();
        },
      },
      cancel: { label: 'Later', onSelect: updates.cancelRestart },
      autoFocus: 'cancel',
    };
  }

  const checkOnly = (label: string, cancel: Actions['cancel']): Actions => {
    const action = {
      label,
      busy: checking,
      onSelect: () => {
        void updates.check();
      },
    };
    return pluginsFirst ? { secondary: [action], cancel } : { primary: action, cancel };
  };

  if (status === undefined) {
    return error === ''
      ? { cancel: close }
      : {
          primary: {
            label: 'Try again',
            onSelect: () => {
              void updates.refresh();
            },
          },
          cancel: close,
        };
  }

  switch (status.state) {
    case 'unconfigured':
      return { cancel: close };
    // One button that cannot be pressed stands where Restart to update will, so that a press never lands on something else.
    case 'downloading':
    case 'verifying':
    case 'installing':
      return {
        primary: {
          label: restartLabel(status),
          disabledReason: 'The update is not ready yet.',
          onSelect: () => undefined,
        },
        secondary:
          status.state === 'downloading'
            ? [
                {
                  label: 'Cancel download',
                  onSelect: () => {
                    void updates.cancel();
                  },
                },
              ]
            : undefined,
        cancel: close,
      };
    case 'ready':
      return {
        primary: {
          label: restartLabel(status),
          busy: restart.phase === 'reading',
          onSelect: () => {
            void updates.restart();
          },
        },
        cancel: later,
      };
    case 'available':
      if (status.installProblem === '') {
        return {
          primary: {
            label: 'Download',
            onSelect: () => {
              void updates.download();
            },
          },
          cancel: later,
        };
      }

      return status.installerUrl === ''
        ? checkOnly('Check for updates', later)
        : {
            primary: {
              label: 'Download installer',
              onSelect: () => {
                updates.openURL(status.installerUrl);
              },
            },
            cancel: later,
          };
    case 'error':
      if (status.availableVersion !== '' && status.installProblem === '') {
        return {
          primary: {
            label: 'Try again',
            onSelect: () => {
              void updates.download();
            },
          },
          cancel: close,
        };
      }

      return checkOnly('Try again', close);
    default:
      return checkOnly(status.error === '' ? 'Check for updates' : 'Try again', close);
  }
}

type Height = {
  readonly last: () => number | undefined;
  readonly keep: (height: number | undefined) => void;
};

function rememberHeight(): Height {
  let height: number | undefined;
  return {
    last: () => height,
    keep: (next) => {
      height = next;
    },
  };
}

function Found({
  updates,
  status,
  progress,
  disabled,
  height,
}: {
  readonly updates: Updates;
  readonly status: UpdateStatus;
  /** How far the work on it is. Its place is there from the start, above what can be long. */
  readonly progress: ReactNode;
  readonly disabled: string | undefined;
  /** How high what the update brings was, kept for the version that takes the place of this one while the dialog is open. */
  readonly height: Height;
}) {
  const [all, setAll] = useState(false);
  // The button that asked for all of them is gone: the focus goes to what it brought.
  const list = useRef<HTMLUListElement>(null);
  useEffect(() => {
    if (all) {
      list.current?.focus();
    }
  }, [all]);
  const seen = status.changes.filter((change) => !UNSEEN.test(change.subject));
  const shown = all
    ? status.changes
    : (seen.length === 0 ? status.changes : seen).slice(0, CHANGES_SHOWN);
  const published = publishedDay(status);
  const read = useNotes(updates, status);
  const [broken, setBroken] = useState(false);
  const notes = broken ? undefined : read;
  // The room of notes that were still on their way when this was drawn. It stays as it is when they come, and when there are none: nothing moves under the pointer.
  const [room] = useState(height.last);
  const [held] = useState(read === 'reading' || room !== undefined);
  const news = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (!all) {
      height.keep(news.current?.offsetHeight);
    }
  });
  // The button that shows what the list leaves out, or "" where it holds everything.
  const hidden =
    notes === undefined
      ? shown.length === status.changes.length
        ? ''
        : `Show all ${status.changes.length}`
      : notes !== 'reading' && holdsBack(notes, status.version, status.availableVersion)
        ? 'All changes'
        : '';
  const link = (label: string, url: string) =>
    url === '' ? null : (
      <Button
        size="row"
        variant="secondary"
        icon="external-link"
        disabledReason={disabled}
        onClick={() => {
          updates.openURL(url);
        }}
      >
        {label}
      </Button>
    );
  return (
    <>
      <Text as="p" variant="title">
        <ValueChange from={status.version} to={status.availableVersion} />
      </Text>
      <Text tone="muted">
        {[
          `${channelName(status.switchTarget || status.channel)} channel`,
          published === '' ? '' : `Published ${published}`,
          packageSize(status.size),
        ]
          .filter(Boolean)
          .join(' · ')}
      </Text>
      <div className={styles.progress}>{progress}</div>
      {notes === undefined && status.changes.length === 0 && !held ? null : notes !== undefined ? (
        <section
          ref={news}
          className={styles.news}
          data-held={held && !all ? '' : undefined}
          data-reading={read === 'reading' && !all ? '' : undefined}
          style={{ '--_room': room === undefined ? undefined : `${room}px` }}
          aria-label="What’s new"
        >
          <NewsBoundary
            onFail={() => {
              setBroken(true);
            }}
          >
            <BeforeUpdate
              releases={notes}
              from={status.version}
              to={status.availableVersion}
              all={all}
            />
          </NewsBoundary>
        </section>
      ) : (
        <section
          ref={news}
          className={styles.news}
          data-held={held && !all ? '' : undefined}
          data-reading={read === 'reading' && !all ? '' : undefined}
          style={{ '--_room': room === undefined ? undefined : `${room}px` }}
          aria-label="What’s new"
        >
          <Text as="h3" variant="title">
            What’s new
          </Text>
          {shown.length === 0 ? (
            <Text tone="muted">No release notes yet.</Text>
          ) : (
            <ul ref={list} className={styles.changes} tabIndex={-1}>
              {shown.map((change) => (
                <li key={change.sha}>{change.subject}</li>
              ))}
            </ul>
          )}
          {status.changesPartial ? (
            <Text tone="muted">Older changes are on the compare page.</Text>
          ) : null}
        </section>
      )}
      <div className={styles.links}>
        {link('Compare on GitHub', status.compareUrl)}
        {link('Release notes', status.releaseUrl)}
        {/* Last: it comes with the notes, and nothing beside it moves. */}
        {hidden === '' || all ? null : (
          <Button
            size="row"
            variant="secondary"
            disabledReason={disabled}
            onClick={() => {
              setAll(true);
            }}
          >
            {hidden}
          </Button>
        )}
      </div>
    </>
  );
}

/** The one line that says where things stand, always mounted so that a change of it is announced. No percentages: they would be read out all along. */
function sentenceOf({ status, checking, restart }: UpdatesSnapshot): string {
  if (restart.phase === 'restarting') {
    return 'Restarting…';
  }

  if (restart.phase === 'stuck') {
    return 'Omniview did not close.';
  }

  if (status === undefined || restart.phase === 'confirm') {
    return '';
  }

  if (checking && !BUSY_STATES.has(status.state)) {
    return 'Checking for updates…';
  }

  // The heading under this line names the version of an update that was found.
  if (status.availableVersion !== '') {
    if (status.canceled && status.state !== 'ready' && !BUSY_STATES.has(status.state)) {
      return 'The download was canceled.';
    }

    switch (status.state) {
      case 'available':
        return 'An update is available.';
      case 'downloading':
        return 'Downloading the update.';
      case 'verifying':
      case 'installing':
        return 'Preparing the update.';
      case 'ready':
        return status.switchTarget === ''
          ? 'The update is ready. Restart to update.'
          : stateSentence(status);
      default:
    }
  }

  return stateSentence(status);
}

function AppUpdate({
  updates,
  snapshot,
  disabled,
}: {
  readonly updates: Updates;
  readonly snapshot: UpdatesSnapshot;
  readonly disabled: string | undefined;
}) {
  const { status, checking, progress, error } = snapshot;
  const [copied, setCopied] = useState('');
  const [height] = useState(rememberHeight);
  if (status === undefined) {
    return error === '' ? (
      <ProgressBar label="Reading the update status" value="indeterminate" />
    ) : (
      <Notice tone="error" live="alert">
        {error}
      </Notice>
    );
  }

  const { state } = status;
  const failure = error === '' ? status.error : error;
  const found =
    status.availableVersion !== '' &&
    ['checking', 'available', 'downloading', 'verifying', 'installing', 'ready', 'error'].includes(
      state,
    );
  const percent = percentOf(progress);
  const downloaded = [bytesOf(progress), percent === 'indeterminate' ? undefined : `${percent}%`]
    .filter(Boolean)
    .join(' · ');
  const working =
    state === 'checking' || (checking && !BUSY_STATES.has(state)) ? (
      <ProgressBar label="Checking for updates" value="indeterminate" />
    ) : state === 'downloading' ? (
      <>
        <ProgressBar label="Downloading the update" value={percent} valueText={bytesOf(progress)} />
        {downloaded === '' ? null : <Text tone="muted">{downloaded}</Text>}
      </>
    ) : state === 'verifying' ? (
      <ProgressBar label="Verifying the download" value="indeterminate" />
    ) : state === 'installing' ? (
      <ProgressBar label="Preparing the update" value="indeterminate" />
    ) : null;
  const brew =
    status.installation.manager === 'homebrew' && status.installation.package !== ''
      ? `brew upgrade --cask omniviewdev/tap/${status.installation.package}`
      : undefined;
  return (
    <div className={styles.app}>
      {found ? (
        <Found
          key={status.availableVersion}
          updates={updates}
          status={status}
          progress={working}
          disabled={disabled}
          height={height}
        />
      ) : (
        <>
          <Text
            as="p"
            variant="title"
          >{`Omniview ${status.version} · ${channelName(status.channel)}`}</Text>
          {working}
        </>
      )}
      {failure === '' ? null : (
        <Notice tone={state === 'ready' ? 'warning' : 'error'} live="alert">
          {failure}
        </Notice>
      )}
      {status.installProblem === '' ? null : (
        <Notice tone="warning">{status.installProblem}</Notice>
      )}
      {status.installProblem !== '' && brew !== undefined ? (
        <div className={styles.command}>
          <Text as="p" tone="muted">
            Update it with Homebrew:
          </Text>
          <TextInput
            value={brew}
            onValueChange={() => undefined}
            label="Homebrew command"
            width="fill"
            mono
            readOnly
          />
          <Button
            size="row"
            icon="clipboard-check"
            disabledReason={disabled}
            description={brew}
            onClick={() => {
              void copyToClipboard(brew).then((done) => {
                setCopied(done ? 'Copied' : 'Couldn’t copy. Select the command and copy it.');
              });
            }}
          >
            Copy
          </Button>
          <p className={styles.line} role="status">
            {copied}
          </p>
        </div>
      ) : null}
      {status.installProblem === '' &&
      status.installation.manager === 'homebrew' &&
      state !== 'unconfigured' ? (
        <Text tone="muted">Homebrew installed this copy. Updating here is fine.</Text>
      ) : null}
      {state === 'unconfigured' || checkedLine(status) === '' ? null : (
        <Text tone="muted">{checkedLine(status)}</Text>
      )}
    </div>
  );
}

export function UpdatesDialog({
  updates,
  onReview,
  reload = () => {
    window.location.reload();
  },
}: {
  readonly updates: Updates;
  readonly onReview: (update: PluginUpdate) => void;
  readonly reload?: () => void;
}) {
  const snapshot = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  const { restart } = snapshot;
  const restarting = restart.phase === 'restarting';
  const disabled = restarting ? 'Omniview is restarting.' : undefined;
  const footer = footerOf(
    updates,
    snapshot,
    disabled,
    updatedTogether(snapshot.plugins.available).length > 0 || snapshot.updating,
  );
  const body = useRef<HTMLDivElement>(null);
  // A button that goes with a change of state, or with the last plugin update, takes the focus with it: it goes to Close or Later, which stays.
  useLayoutEffect(() => {
    const dialog = body.current?.closest('dialog');
    if (dialog && !dialog.contains(document.activeElement)) {
      dialog.querySelector<HTMLElement>('[data-ov-part="cancel"]')?.focus();
    }
  }, [
    snapshot.status?.state,
    snapshot.status?.availableVersion,
    restart.phase,
    snapshot.plugins.available.length,
    snapshot.updating,
  ]);
  return (
    <Sheet
      title={UPDATES_TITLE}
      icon="download"
      onClose={updates.close}
      closeDisabledReason={disabled}
      holdTop
      data-updates-part="dialog"
      footer={<FormActions {...footer} />}
    >
      <div ref={body} className={styles.body}>
        {restart.phase === 'confirm' ? (
          <section className={styles.section} aria-label="Active work">
            <Text>Restarting ends this work:</Text>
            <ul className={styles.changes}>
              {/* The host gives work no id: two entries may read the same. */}
              {restart.work.map((work, index) => (
                <li key={`${index}:${work.kind}`}>{work.description}</li>
              ))}
            </ul>
          </section>
        ) : null}
        <p className={styles.line} role="status">
          {sentenceOf(snapshot)}
        </p>
        {/* A question about the restart, and the restart itself, stand alone. */}
        {restart.phase === 'confirm' || restarting ? null : (
          <>
            <AppUpdate updates={updates} snapshot={snapshot} disabled={disabled} />
            <Suspense fallback={null}>
              <PluginSection
                updates={updates}
                snapshot={snapshot}
                main={footer.primary === undefined}
                onReview={onReview}
                reload={reload}
              />
            </Suspense>
          </>
        )}
      </div>
    </Sheet>
  );
}
