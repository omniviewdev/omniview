# S5 proof: share, read history, preview, unshare

A script to run by hand on a real cluster. It shows that a datasource answers a Kubernetes recipe only while a person
shares the cluster connection with it.

**It has not been run.** It was written from the code. The console calls in particular have not been tried in a built
app; where one does not work, fix this page.

## Before

- A cluster whose Prometheus holds `container_cpu_usage_seconds_total`, reached directly or through a Grafana server, and
  its token if it needs one.
- A checkout of the Kubernetes plugin that serves signals (`feature/ui-next`).
- The app, with that plugin, in its own data directory:

  ```bash
  task dev:native-next PLUGIN_DIRS="<kubernetes plugin checkout>"
  ```

## 1. Set up

1. Connect the cluster.
2. Run the command "Data sources". Add a data source for Grafana (`grafana`, connection `default`) with the server's
   URL, bind its token as a credential, and test it. **Do not** bind it to the cluster yet.
3. Open the web inspector and define what the steps below use. WebKit's console takes `await` only as the whole of an
   input, so each block on this page is one input.

   Importing the runtime replaces the functions that the app is sent its events through; the first block puts them back.

   ```js
   (async () => {
     const own = { ...window._wails };
     const { Call } = await import('/wails/runtime.js');
     Object.assign(window._wails, own);
     const host = 'github.com/omniviewdev/omniview/backend/pkg/';
     window.resources = (method, ...args) => Call.ByName(host + 'plugin/resource.ServiceWrapper.' + method, ...args);
     window.signals = (method, request) =>
       Call.ByName(host + 'signals/desktop.Service.' + method, JSON.stringify(request));
     console.log(await window.resources('ListConnections', 'kubernetes')); // take the cluster's id from here
   })()
   ```

   With the cluster's id and a Pod filled in:

   ```js
   (async () => {
     window.route = { connection: '<cluster connection id>' };
     const found = await window.resources('ResolveReference', 'kubernetes', {
       route: window.route, type: 'k8s:/pods', scope: [{ dimension: 'namespace', value: '<namespace>' }], id: '<pod>',
     });
     window.subject = { pluginId: 'kubernetes', route: found.route, reference: found.reference };
     window.lastHour = () => ({ range: { from: (Date.now() - 3600e3) * 1000, to: Date.now() * 1000, step: 60e6 } });
     window.readHistory = () =>
       window.signals('Read', { subjects: [window.subject], signals: ['cpu.usage'], window: window.lastHour() });
   })()
   ```

4. The id of the data source, which the steps below name:

   ```js
   await signals('ListDatasources', { pluginId: 'grafana', connection: 'default' })
   ```

## 2. Not shared: nothing is told

```js
await signals('Catalog', { subject })
```

```js
await readHistory()
```

Expect `cpu.usage` of the catalog to offer no history from the data source, and the read to answer with no data:
`unsupported`, "the requested signal is not supported". The server's query log, where it keeps one, shows no query with
the Pod's name.

## 3. Share

In "Data sources", bind the cluster connection to the Grafana data source and answer the question. It names what the
data source's server will be told.

The recipe filters on a `cluster` label, and an empty value matches only series that have none. Where the server's series
carry one, the value has to be saved with the binding, which the page does not enter:

```js
await signals('AddBinding', {
  about: { pluginId: 'kubernetes', connection: route.connection },
  provider: { pluginId: 'grafana', connection: 'default' },
  datasource: '<data source id>',
  values: [{ name: 'cluster', value: '<value of the cluster label>' }],
});
```

(Use one of the two, not both: add it here instead of from the page.)

## 4. Read history

```js
await readHistory()
```

Expect one series of CPU for the Pod, with points over the hour and the data source named as its source. Compare a few
points with the server's own graph of the same query.

## 5. Preview

A preview asks first, then reads what an expression reads for one subject. It takes the expression from the caller; no
catalog answer holds a recipe.

The expression below is the plugin's own query of a Pod's CPU.

```js
await signals('PreviewRecipe', {
  pluginId: 'grafana', connection: 'default', datasource: '<data source id>',
  subject,
  window: lastHour(),
  recipe: {
    id: 'cpu.usage', evaluator: 'promql',
    expression: 'sum by (cluster,namespace,pod) (max by (cluster,namespace,pod,container) (rate(container_cpu_usage_seconds_total{cluster=~"{{cluster}}",namespace=~"{{namespace}}",pod=~"{{pod}}",container!="",container!="POD"}[5m]))) or on (cluster,namespace,pod) max by (cluster,namespace,pod) (rate(container_cpu_usage_seconds_total{cluster=~"{{cluster}}",namespace=~"{{namespace}}",pod=~"{{pod}}",pod!="",container=""}[5m]))',
    params: [
      { name: 'cluster', value: '' },
      { name: 'namespace', value: 'subject.scope.namespace' },
      { name: 'pod', value: 'subject.id' },
    ],
  },
});
```

Put the cluster label's value in `params` where the series carry one.

## 6. Unshare

In "Data sources", remove the binding and confirm. Then, without restarting anything:

```js
await readHistory()
```

Expect the answer of step 2 again, and no new query with the Pod's name at the server.

## Record

Note the app's and the plugin's commits, the server's kind, and for each of steps 2, 4, 5 and 6 whether it did what
this page expects.
