import { Button, EmptyBody, ErrorBody, LoadingBody, Text } from '@omniviewdev/kit';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { dateLabel } from './core/catalog';
import styles from './Detail.module.css';

export type DevelopmentClient = {
  readonly state: (id: string) => Promise<{ readonly managed: boolean; readonly path: string; readonly build: string; readonly lastBuild: string }>;
  readonly output: (id: string) => Promise<readonly string[]>;
  readonly rebuild: (id: string) => Promise<void>;
};

const phaseWords: Readonly<Record<string, string>> = { pending: 'Pending', building: 'Building', ready: 'Ready', error: 'Failed', stopped: 'Stopped', 'n/a': 'Not applicable' };

export function Development({ client, id }: { readonly client: DevelopmentClient; readonly id: string }) {
  const [showOutput, setShowOutput] = useState(false);
  const queryClient = useQueryClient();
  const key = ['plugin-development', id] as const;
  const rebuild = useMutation({
    mutationFn: async () => client.rebuild(id),
    onSettled: async () => queryClient.invalidateQueries({ queryKey: key }),
  });
  const refreshWhileBuilding = rebuild.isPending ? 1_000 : false;
  const state = useQuery({ queryKey: [...key, 'state'], queryFn: async () => client.state(id), retry: false, refetchInterval: refreshWhileBuilding });
  const output = useQuery({ queryKey: [...key, 'output'], queryFn: async () => client.output(id), retry: false, enabled: showOutput, refetchInterval: refreshWhileBuilding });
  if (state.isPending) {
    return <LoadingBody label="development status" columns={1} />;
  }

  if (state.data === undefined) {
    return <ErrorBody title="Couldn’t load development status" onRetry={() => {
      void state.refetch();
    }} />;
  }

  return (
    <section className={styles.entry} aria-label="Development">
      <Text as="h3" variant="title">Development</Text>
      {state.data.path === '' ? null : <Text tone="muted" data-ov-selectable="">{state.data.path}</Text>}
      <Text>{`Build: ${phaseWords[state.data.build] ?? 'Not reported'}${state.data.lastBuild === '' ? '' : ` · ${dateLabel(state.data.lastBuild)}`}`}</Text>
      <div className={styles.developmentActions}>
        <Button busy={rebuild.isPending} disabledReason={state.data.managed ? undefined : 'Start this linked plugin to rebuild it.'} onClick={() => {
          rebuild.mutate();
        }}>Rebuild</Button>
        <Button onClick={() => {
          setShowOutput(!showOutput);
        }}>{showOutput ? 'Hide build output' : 'Show build output'}</Button>
      </div>
      {rebuild.isError ? <div role="status"><Text>The host couldn’t rebuild this plugin. Check the build output.</Text></div> : null}
      {showOutput ? output.isPending ? <LoadingBody label="build output" columns={1} />
        : output.isError && output.data === undefined ? <ErrorBody title="Couldn’t load build output" onRetry={() => {
          void output.refetch();
        }} />
          : output.data?.length ? <pre className={styles.buildOutput} aria-label="Build output" data-ov-selectable="">{output.data.join('\n')}</pre>
            : <EmptyBody title="No build output" /> : null}
    </section>
  );
}
