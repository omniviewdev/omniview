import { Button, EmptyBody, ErrorBody, LoadingBody, Text } from '@omniviewdev/kit';
import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import type { EventSource } from '../../plugins/loader/lifecycle';
import { dateLabel } from './core/catalog';
import styles from './Detail.module.css';

export type DevelopmentClient = {
  readonly state: (
    id: string,
  ) => Promise<{
    readonly managed: boolean;
    readonly rebuildable: boolean;
    readonly path: string;
    readonly build: string;
    readonly lastBuild: string;
  }>;
  readonly output: (id: string) => Promise<readonly string[]>;
  readonly rebuild: (id: string) => Promise<void>;
};

const phaseWords: Readonly<Record<string, string>> = {
  pending: 'Pending',
  building: 'Building',
  ready: 'Ready',
  error: 'Failed',
  stopped: 'Stopped',
  'n/a': 'Not applicable',
};

export function Development({
  client,
  id,
  events,
}: {
  readonly client: DevelopmentClient;
  readonly id: string;
  readonly events?: EventSource | undefined;
}) {
  const [showOutput, setShowOutput] = useState(false);
  const queryClient = useQueryClient();
  const key = ['plugin-development', id] as const;
  const rebuild = useMutation({
    mutationFn: async () => client.rebuild(id),
    onSettled: async () => queryClient.invalidateQueries({ queryKey: key }),
  });
  const state = useQuery({
    queryKey: [...key, 'state'],
    queryFn: async () => client.state(id),
    retry: false,
  });
  const output = useQuery({
    queryKey: [...key, 'output'],
    queryFn: async () => client.output(id),
    retry: false,
    enabled: showOutput,
  });
  useEffect(() => {
    if (events === undefined) {
      return;
    }

    const changed = new Set<'state' | 'output'>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;
    const refresh = async (name: 'state' | 'output') => {
      // Restart the read so a pending snapshot cannot swallow the last event.
      const queryKey = ['plugin-development', id, name];
      await queryClient.cancelQueries({ queryKey });
      if (!stopped) {
        await queryClient.invalidateQueries({ queryKey });
      }
    };

    const queue = (section: 'state' | 'output') => {
      changed.add(section);
      timer ??= setTimeout(() => {
        timer = undefined;
        for (const name of changed) {
          void refresh(name);
        }

        changed.clear();
      }, 80);
    };

    const forPlugin = (data: unknown) =>
      typeof data === 'object' && data !== null && 'pluginID' in data && data.pluginID === id;
    const status = events.On('plugin/devserver/status', ({ data }) => {
      if (forPlugin(data)) {
        queue('state');
      }
    });
    const log = showOutput
      ? events.On('plugin/devserver/log', ({ data }) => {
          if (Array.isArray(data) && data.some(forPlugin)) {
            queue('output');
          }
        })
      : undefined;
    return () => {
      stopped = true;
      clearTimeout(timer);
      status();
      log?.();
    };
  }, [events, id, showOutput, queryClient]);
  if (state.isPending) {
    return <LoadingBody label="development status" columns={1} />;
  }

  if (state.data === undefined) {
    return (
      <ErrorBody
        title="Couldn’t load development status"
        onRetry={() => {
          void state.refetch();
        }}
      />
    );
  }

  return (
    <section className={styles.entry} aria-label="Development">
      <Text as="h3" variant="title">
        Development
      </Text>
      {state.data.path === '' ? null : (
        <Text tone="muted" data-ov-selectable="">
          {state.data.path}
        </Text>
      )}
      <Text>{`Build: ${phaseWords[state.data.build] ?? 'Not reported'}${state.data.lastBuild === '' ? '' : ` · ${dateLabel(state.data.lastBuild)}`}`}</Text>
      <div className={styles.developmentActions}>
        <Button
          busy={rebuild.isPending}
          disabledReason={
            !state.data.managed
              ? 'Start this linked plugin to rebuild it.'
              : !state.data.rebuildable
                ? 'This plugin has no Go build to run.'
                : undefined
          }
          onClick={() => {
            rebuild.mutate();
          }}
        >
          Rebuild
        </Button>
        <Button
          onClick={() => {
            setShowOutput(!showOutput);
          }}
        >
          {showOutput ? 'Hide build output' : 'Show build output'}
        </Button>
      </div>
      {rebuild.isError && parseAppError(rebuild.error).code !== 'DECLINED' ? (
        <div role="status">
          <Text>The host couldn’t rebuild this plugin. Check the build output.</Text>
        </div>
      ) : null}
      {showOutput ? (
        output.isPending ? (
          <LoadingBody label="build output" columns={1} />
        ) : output.isError && output.data === undefined ? (
          <ErrorBody
            title="Couldn’t load build output"
            onRetry={() => {
              void output.refetch();
            }}
          />
        ) : output.data?.length ? (
          <pre className={styles.buildOutput} aria-label="Build output" data-ov-selectable="">
            {output.data.join('\n')}
          </pre>
        ) : (
          <EmptyBody title="No build output" />
        )
      ) : null}
    </section>
  );
}
