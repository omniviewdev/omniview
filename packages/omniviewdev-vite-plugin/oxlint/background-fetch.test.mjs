import { describe, it } from 'node:test';
import { RuleTester } from 'oxlint/plugins-dev';
import { noBackgroundFetchContentReset } from './background-fetch.mjs';

RuleTester.describe = describe;
RuleTester.it = it;

const tanstack = 'import { useQuery } from "@tanstack/react-query";';
const runtime = 'import { useResources } from "@omniviewdev/runtime";';
const view = (body, imports = tanstack) => `${imports}\nfunction View() { ${body} }`;
const regression = (code) => ({ code, errors: [{ messageId: 'contentReset' }] });

const aliases = (base, repeat) =>
  `const chain0 = ${base}; ` +
  Array.from({ length: 30 }, (_, i) => `const chain${i + 1} = ${repeat(`chain${i}`)};`).join(' ');

new RuleTester({
  eslintCompat: true,
  languageOptions: { sourceType: 'module', parserOptions: { lang: 'tsx' } },
}).run('no-background-fetch-content-reset', noBackgroundFetchContentReset, {
  valid: [
    // `import X = require()` is an import binding whose parent is no import declaration.
    view(
      'const q = useQuery(opts); return q.isFetching ? null : <Rows />;',
      'import useQuery = require("x");',
    ),
    view(
      'const q = useQuery(opts); if (q.isFetching && !q.data) return <Skeleton />; return <Rows data={q.data} />;',
    ),
    view(
      'const { data: rows, isFetching: busy } = useQuery(opts); const firstRead = rows == null && busy; return firstRead ? <LoadingBody /> : <Rows data={rows} />;',
    ),
    view(
      'const q = useQuery(opts); if (!q.data) { if (q.isFetching) return <Skeleton />; return <Empty />; } return <Rows data={q.data} />;',
    ),
    view(
      'const q = useQuery(opts); return q.isPending && q.isFetching ? <LoadingBody /> : <Rows data={q.data} />;',
    ),
    view(
      "const q = useQuery(opts); return q.status === 'pending' ? <LoadingBody /> : <Rows data={q.data} />;",
    ),
    view(
      'const q = useQuery(opts); return <><Rows data={q.data} />{q.isFetching && <Spinner />}{q.isRefetching ? <RefreshIndicator /> : null}<button disabled={q.isFetching} /></>;',
    ),
    view(
      'const q = useQuery(opts); return <><Rows data={q.data} />{q.isFetching ? <Spinner /> : <ReadyIcon />}</>;',
    ),
    view(
      "const q = useQuery(opts); return <><Rows data={q.data} />{q.isFetching ? <div role='status'>Refreshing</div> : null}</>;",
    ),
    view(
      "const q = useQuery(opts); return <><Rows data={q.data} />{q.isFetching ? null : <span role='status'>Ready</span>}</>;",
    ),
    view(
      'const { isFetching } = useQuery(opts); if (unrelated.isFetching) return null; return <button disabled={isFetching} />;',
    ),
    view(
      'const q = useQuery(opts); return localLoading ? <LoadingBody /> : <Rows data={q.data} />;',
    ),
    view(
      'const local = () => ({ isFetching: true }); const q = local(); if (q.isFetching) return null; return <Rows />;',
    ),
    view(
      'function useQuery() { return <Spinner />; } return useQuery().isFetching ? null : <Rows />;',
      '',
    ),
    view(
      'const useQuery = makeQuery(); const q = useQuery(); if (q.isFetching) return null; return <Rows />;',
    ),
    view(
      'const q = useQuery(opts); return render(({ isFetching }) => isFetching ? null : <Rows data={q.data} />);',
    ),
    view('const q = useQuery(opts); if (q.isFetching) return null; return q.data;'),
    view(
      'const q = useQuery(opts); if (check) { if (q.isFetching) return null; } else return <Rows />; return null;',
    ),
    view(
      'const q = useQuery(opts); if (!authority.current || q.isPlaceholderData) return null; return <Rows data={q.data} />;',
    ),
    view(
      'const q = useQuery(opts); if (q.isFetching && q.isPlaceholderData) return null; return <Rows data={q.data} />;',
    ),
    view(
      'const target = useResolvedResourceTarget(opts); if (target.isFetching) return null; return <Rows route={target.data} />;',
      'import { useResolvedResourceTarget } from "@omniviewdev/runtime/ui/v2";',
    ),
    view(
      'const { resources } = useResources(opts); return <Rows data={resources.data} refreshing={resources.isFetching} />;',
      runtime,
    ),
    view(
      'const { resources } = useResources(opts); return !resources.data && resources.isFetching ? <Skeleton /> : <Rows data={resources.data} />;',
      runtime,
    ),
    view(
      `const q = useQuery(opts); ${aliases('q.isPending', (last) => `${last} || ${last}`)} return q.isFetching && chain30 ? <Skeleton /> : <Rows />;`,
    ),
    view(
      `const q = useQuery(opts); ${aliases('q.isPending', (last) => `${last} || ${last}`)} return chain30 ? <Skeleton /> : <Rows />;`,
    ),
    view(
      `const q = useQuery(opts); ${aliases('payload', (last) => `choice ? ${last} : ${last}`)} return q.isFetching ? null : chain30;`,
    ),
  ],
  invalid: [
    regression(
      view(
        'const q = useQuery(opts); if (q.isFetching) return null; return <Rows data={q.data} />;',
      ),
    ),
    regression(
      `${view('const q = useQuery(opts); return q.isFetching ? null : <Rows />;', '')}\n${tanstack}`,
    ),
    regression(
      view(
        'const q = useQuery(opts); if (q.isFetching) { audit(); return <LoadingBody />; } return <Rows data={q.data} />;',
      ),
    ),
    regression(
      view(
        'const q = useQuery(opts); if (!q.isFetching) return <Rows data={q.data} />; else return null;',
      ),
    ),
    regression(
      view(
        'const q = useQuery(opts); if (!q.isFetching) return <Rows data={q.data} />; return null;',
      ),
    ),
    regression(
      view(
        'const q = useQuery(opts); return q.isRefetching ? <Skeleton /> : <Rows data={q.data} />;',
      ),
    ),
    regression(
      view('const q = useQuery(opts); return q.isFetching ? <Spinner /> : <Rows data={q.data} />;'),
    ),
    regression(
      view(
        'const q = useQuery(opts); return <Pane>{q.isFetching ? null : <Rows data={q.data} />}</Pane>;',
      ),
    ),
    regression(
      view(
        'const q = useQuery(opts); return <Pane>{!q.isFetching && <Rows data={q.data} />}</Pane>;',
      ),
    ),
    regression(view('const q = useQuery(opts); return q.isFetching || <Rows data={q.data} />;')),
    regression(
      view(
        'const q = useQuery(opts); const busy = q.isFetching; const hide = busy || !q.data; return hide ? null : <Rows data={q.data} />;',
      ),
    ),
    regression(
      view(
        'const q = useQuery(opts); const other = useQuery(otherOpts); return q.isFetching && !other.data ? <LoadingBody /> : <Rows data={q.data} />;',
      ),
    ),
    regression(
      view(
        'const q = useQuery(opts); return q.isFetching && q.data === false ? <LoadingBody /> : <Rows data={q.data} />;',
      ),
    ),
    regression(
      view(
        'const { data: rows, isRefetching: busy } = runQuery(opts); const refreshing = busy as boolean; return refreshing ? null : <Rows data={rows} />;',
        'import { useQuery as runQuery } from "@tanstack/react-query";',
      ),
    ),
    regression(
      view(
        "const q = Query.useInfiniteQuery(opts); return q['isFetching'] === true ? <Skeleton /> : <Rows data={q.data} />;",
        'import * as Query from "@tanstack/react-query";',
      ),
    ),
    regression(
      view(
        'const { resources: { isFetching: pending, data: rows } } = useResources(opts); return pending ? <LoadingBody /> : <Rows data={rows} />;',
        runtime,
      ),
    ),
    regression(
      view(
        'const read = Runtime.useResources(opts); const r = read.resources; if (r.isRefetching) return null; return <Rows data={r.data} />;',
        'import * as Runtime from "@omniviewdev/runtime";',
      ),
    ),
    regression(
      view(
        'const read = Runtime.useConnections(opts); const c = read.connections; if (c.isRefetching) return null; return <Rows data={c.data} />;',
        'import * as Runtime from "@omniviewdev/runtime/ui/v2";',
      ),
    ),
    regression(
      view(
        'const { resourceTypes: catalog } = useResourceTypes(opts); return catalog.isFetching ? <Skeleton /> : <Rows data={catalog.data} />;',
        'import { useResourceTypes } from "@omniviewdev/runtime/ui/v2";',
      ),
    ),
    regression(
      view(
        'const { resource } = useResource(opts); return resource.isFetching ? null : <Details data={resource.data} />;',
        'import { useResource } from "@omniviewdev/runtime";',
      ),
    ),
  ],
});
