import { Button, Checkbox, Field, Notice, Select, Text } from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore } from 'react';
import type { FormStore } from '../core/fields';
import { BUSY_STATES } from './store';
import {
  parseChannels,
  type ChannelList,
  type ChannelOption,
  type UpdateClient,
  type UpdateStatus,
} from './types';
import styles from './UpdatesDialog.module.css';
import { channelName } from './words';

/** The setting that offers the channels built from feature branches. */
export const FEATURE_CHANNELS_FIELD = 'developer.show_feature_channels';

const isFeature = (channel: string): boolean => channel.startsWith('feature-');
const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

/** The channel of the Homebrew cask that installed this app, or "". It stays that one through a switch. */
const caskChannel = ({ manager, package: cask }: UpdateStatus['installation']): string =>
  manager !== 'homebrew' || cask === ''
    ? ''
    : cask === 'omniview'
      ? 'stable'
      : cask.replace(/^omniview-/u, '');

/** Why nothing can be switched now. */
function blockOf(status: UpdateStatus): string | undefined {
  if (status.installProblem !== '') {
    return status.installProblem;
  }

  if (status.state === 'ready') {
    return 'Restart to apply the downloaded update first.';
  }

  return BUSY_STATES.has(status.state) ? 'An update is in progress.' : undefined;
}

/** What the switch does to this app and to the data of the two channels. */
function Consequences({
  status,
  target,
  copy,
  onCopy,
  locked,
}: {
  readonly status: UpdateStatus;
  readonly target: ChannelOption;
  readonly copy: boolean;
  readonly onCopy: (copy: boolean) => void;
  readonly locked: string | undefined;
}) {
  const name = channelName(target.channel);
  const cask = caskChannel(status.installation);
  return (
    <>
      <Text>{`This app becomes ${name}. The ${channelName(status.channel)} data stays on this computer.`}</Text>
      {target.stateError !== '' ? (
        <Notice
          tone="error"
          live="alert"
        >{`The ${name} data could not be read. ${target.stateError}`}</Notice>
      ) : target.stateExists ? (
        <Text>{`${name} already has data and opens with it. If ${name} is open as a separate app, quit it first.`}</Text>
      ) : (
        <>
          <Checkbox
            checked={copy}
            onCheckedChange={onCopy}
            disabledReason={locked}
            label="Copy my settings, plugins and connections"
          />
          <Text tone="muted">
            {copy
              ? 'Some passwords and tokens are copied; others must be entered again.'
              : `${name} starts with no data.`}
          </Text>
        </>
      )}
      <Text>
        {target.desktopVersion === ''
          ? `The ${name} build can be older than yours.`
          : `The ${name} build is ${target.desktopVersion} and can be older than yours.`}
      </Text>
      {cask === '' || cask === target.channel ? null : (
        <Text tone="muted">{`Homebrew still lists this app as ${status.installation.package}. Its next upgrade brings ${channelName(cask)} back.`}</Text>
      )}
    </>
  );
}

/** The release channel of this app, and the way to another one. `onShow` opens the update dialog, which has the progress and the restart. */
export function ChannelSwitch({
  client,
  status,
  form,
  onShow,
}: {
  readonly client: UpdateClient;
  readonly status: UpdateStatus;
  readonly form: FormStore;
  readonly onShow: () => void;
}) {
  const showFeatures = useSyncExternalStore(
    form.subscribe,
    () => form.field(FEATURE_CHANNELS_FIELD)?.value === true,
  );
  const [channels, setChannels] = useState<ChannelList>();
  const [unread, setUnread] = useState('');
  const [attempt, setAttempt] = useState(0);
  const [chosen, setChosen] = useState('');
  const [copy, setCopy] = useState(true);
  const [asked, setAsked] = useState(false);
  const [failure, setFailure] = useState('');

  useEffect(() => {
    let live = true;
    client.listChannels().then(
      (value) => {
        if (live) {
          const read = parseChannels(value);
          setChannels(read);
          setUnread(read.error);
        }
      },
      (error: unknown) => {
        if (live) {
          setUnread(messageOf(error));
        }
      },
    );
    return () => {
      live = false;
    };
  }, [client, attempt]);

  const { channel: current } = status;
  const options = (channels?.options ?? []).filter(
    ({ channel, status: life }) =>
      channel === current || (life !== 'archived' && (showFeatures || !isFeature(channel))),
  );
  const unbuilt = ({ channel, desktopVersion }: ChannelOption): boolean =>
    channel !== current && isFeature(channel) && desktopVersion === '';
  const target = options.find(
    (option) => option.channel === chosen && option.channel !== current && !unbuilt(option),
  );
  const retired =
    unread === '' &&
    options.some((option) => option.channel === current && option.status === 'archived');
  const pending = status.switchTarget !== '';
  const blocked = asked ? 'An update is in progress.' : blockOf(status);

  const start = async (to: ChannelOption): Promise<void> => {
    setAsked(true);
    setFailure('');
    try {
      await client.switchChannel(to.channel, copy && !to.stateExists);
    } catch (error) {
      const message = messageOf(error);
      // The person canceled the download, which the status says.
      if (!message.includes('context canceled')) {
        setFailure(message);
      }
    }

    setAsked(false);
    // Whether the other channel has data may have changed.
    setAttempt((count) => count + 1);
  };

  const action = pending
    ? {
        label: status.state === 'ready' ? 'Open Software update' : 'Show progress',
        blocked: undefined,
        run: onShow,
      }
    : target === undefined
      ? undefined
      : {
          label: `Download and switch to ${channelName(target.channel)}`,
          blocked:
            blocked ??
            (target.stateError === '' ? undefined : 'The data of that channel could not be read.'),
          run: () => {
            void start(target);
          },
        };

  return (
    <div className={styles.channel} data-updates-part="channel">
      {pending ? null : (
        <>
          <Field
            label="Release channel"
            layout="stacked"
            info="To keep two channels, install the other one as a separate app."
            disabledReason={blocked}
          >
            <Select
              width="normal"
              value={target?.channel ?? current}
              options={
                options.length === 0
                  ? [{ value: current, label: channelName(current) }]
                  : options.map((option) => ({
                      value: option.channel,
                      label: unbuilt(option)
                        ? `${channelName(option.channel)} (no build yet)`
                        : channelName(option.channel),
                      disabled: unbuilt(option),
                    }))
              }
              onValueChange={(value) => {
                setChosen(value);
                setCopy(true);
                setFailure('');
              }}
            />
          </Field>
          {retired ? (
            <Notice tone="warning">
              This channel was retired. Switch to Stable to get updates.
            </Notice>
          ) : null}
          {unread === '' ? null : (
            <Notice
              tone="error"
              live="alert"
              actions={
                <Button
                  size="row"
                  onClick={() => {
                    setAttempt((count) => count + 1);
                  }}
                >
                  Retry
                </Button>
              }
            >{`The release channels could not be read. ${unread}`}</Notice>
          )}
          {target === undefined ? null : (
            <Consequences
              status={status}
              target={target}
              copy={copy}
              onCopy={setCopy}
              locked={blocked}
            />
          )}
        </>
      )}
      {failure === '' ? null : (
        <Notice tone="error" live="alert">
          {failure}
        </Notice>
      )}
      {action === undefined ? null : (
        <Button size="row" disabledReason={action.blocked} onClick={action.run}>
          {action.label}
        </Button>
      )}
    </div>
  );
}
