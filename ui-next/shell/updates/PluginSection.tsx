import { Button, Notice, Text } from '@omniviewdev/kit';
import { useEffect, useRef } from 'react';
import { RELEASE_REFUSALS } from '../plugins-page/releaseRefusals';
import type { Updates, UpdatesSnapshot } from './store';
import {
  finishedVersion,
  updatedTogether,
  type PluginUpdate,
  type PluginUpdateRefusal,
} from './types';
import styles from './UpdatesDialog.module.css';
import { waitedFor } from './waited';
import { channelName } from './words';

// The plugins' part of the Software update dialog. It is a chunk of its own: most windows never open the dialog with a plugin to say something of.

// The classes whose sentence the host writes itself. Another error's sentence can quote a registry's answer, a path or a plugin's text, so its title alone is said.
const HOST_SENTENCE: ReadonlySet<string> = new Set([
  'omniview:plugin/selection-changed',
  'omniview:plugin/verification-failed',
  'omniview:plugin/theme-consent-mismatch',
  'omniview:plugin/owner-update-needed',
  'omniview:plugin/needs-newer-omniview',
  'omniview:plugin/incompatible',
  'omniview:settings/invalid-config',
]);
// A release that is in, or may be, has the words of the Plugins page: the host's own name the recovery folder.
const APPLIED: ReadonlySet<string> = new Set([
  'omniview:plugin/committed-cleanup-pending',
  'omniview:plugin/commit-uncertain',
]);

function wordsOf({ problem }: PluginUpdateRefusal): {
  readonly title: string;
  readonly detail: string;
} {
  const applied = APPLIED.has(problem.type) ? RELEASE_REFUSALS[problem.type] : undefined;
  // 502 is the registry that did not give the package: the host words that itself too.
  return (
    applied ?? {
      title: problem.title,
      detail: HOST_SENTENCE.has(problem.type) || problem.status === 502 ? problem.detail : '',
    }
  );
}

export default function PluginSection({
  updates,
  snapshot,
  main,
  onReview,
  reload,
}: {
  readonly updates: Updates;
  readonly snapshot: UpdatesSnapshot;
  /** Whether the update of the plugins is the dialog's main button: the app has none. */ readonly main: boolean;
  readonly onReview: (update: PluginUpdate) => void;
  readonly reload: () => void;
}) {
  const { available, applied, blocked } = snapshot.plugins;
  const { updating, step, updated, refused, unstarted } = snapshot;
  // What a press met says more than what the automatic update had met before it.
  const failed = snapshot.plugins.failed.filter(({ pluginID }) =>
    refused.every((item) => item.pluginID !== pluginID),
  );
  const together = updatedTogether(available).length;
  const pressed = useRef(false);
  const end = useRef<HTMLParagraphElement>(null);
  // The press's button goes with the last update: the focus goes to what says how it ended.
  useEffect(() => {
    if (!updating && pressed.current && updated > 0) {
      pressed.current = false;
      end.current?.focus();
    }
  }, [updating, updated]);
  if (
    available.length +
      applied.length +
      failed.length +
      blocked.length +
      refused.length +
      updated ===
      0 &&
    !updating
  ) {
    return null;
  }

  let progress = updated === 0 ? '' : `${updated} ${updated === 1 ? 'plugin' : 'plugins'} updated`;
  if (updating) {
    progress = step === undefined ? '' : `Updating ${step.name}. ${step.left} left.`;
  }

  return (
    <section className={styles.section} aria-label="Plugins">
      <Text as="h3" variant="title">
        Plugins
      </Text>
      {available.length === 0 ? null : (
        <ul className={styles.rows}>
          {available.map((item) => (
            <li key={item.pluginID}>
              <div>
                <Text>{`${item.name}  ${item.installedVersion} → ${item.version}`}</Text>{' '}
                <Text tone="muted">
                  {[
                    item.registry,
                    channelName(item.channel),
                    waitedFor(item) === '' ? '' : `Waiting for ${waitedFor(item)}`,
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </Text>
                {item.staysOn === '' ? null : (
                  <Text as="p">{finishedVersion(item.version, item.staysOn)}</Text>
                )}
              </div>
              <Button
                size="row"
                description={item.name}
                disabledReason={updating ? 'The plugins are being updated.' : undefined}
                onClick={() => {
                  onReview(item);
                }}
              >
                Review update
              </Button>
            </li>
          ))}
        </ul>
      )}
      {together === 0 && !updating ? null : (
        <>
          <Text as="p" tone="muted">
            Omniview downloads and checks each package before it replaces the installed one. A
            plugin may run code: update only plugins you trust.
          </Text>
          <div className={styles.links}>
            <Button
              icon="download"
              variant={main ? 'primary' : 'secondary'}
              busy={updating}
              onClick={() => {
                pressed.current = true;
                void updates.updateAll();
              }}
            >
              {updating
                ? 'Updating plugins…'
                : `Update ${together} ${together === 1 ? 'plugin' : 'plugins'}`}
            </Button>
          </div>
        </>
      )}
      <p ref={end} className={styles.line} role="status" tabIndex={-1}>
        {progress}
      </p>
      {unstarted ? (
        <>
          <Notice tone="error" live="alert">
            The update could not start. Reload the window to try again.
          </Notice>
          <Button size="row" icon="refresh" onClick={reload}>
            Reload window
          </Button>
        </>
      ) : null}
      {applied.length === 0 ? null : (
        <>
          <Text tone="muted">Updated automatically</Text>
          <ul className={styles.rows}>
            {applied.map((item) => (
              <li key={item.pluginID}>
                <Text>{`${item.name}  ${item.fromVersion} → ${item.version}`}</Text>
              </li>
            ))}
          </ul>
        </>
      )}
      {refused.map((item) => {
        const { title, detail } = wordsOf(item);
        return (
          <Notice key={item.pluginID} tone="error" live="alert" title={`${item.name}: ${title}`}>
            {detail}
          </Notice>
        );
      })}
      {failed.map((item) => (
        <Notice key={item.pluginID} tone="error" title={`${item.name} was not updated.`}>
          {item.message}
        </Notice>
      ))}
      {blocked.length === 0 ? null : (
        <ul className={styles.rows}>
          {/* A plugin can have two: a release it cannot install, and a withdrawn installed version. */}
          {blocked.map((item) => (
            <li key={`${item.pluginID}:${item.message}`}>
              <Text tone="muted">{`${item.name}: ${item.message}`}</Text>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
