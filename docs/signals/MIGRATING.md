# Migrating to signals

## Kubernetes and AWS

Both plugins serve signals **beside** what they served before: the finite metrics API and resource events answer as they
did. Logs are read as signals alone ([migration](../contract/MIGRATING.md#entries)). Kubernetes serves `cpu.usage`,
`memory.working_set`, `logs`, `events` and the recipes of a Pod's queries; a recipe is answered only by a data source a
person has bound to the cluster connection. [The proof script](s5-proof.md) walks through it.

## Grafana metrics

The Grafana builtin now serves signals only. It no longer answers the finite metrics API, so the old UI shows no Grafana metrics.

- Save each server again as a datasource of the `grafana/default` connection, and bind its token to the datasource. The `connections.json` of earlier builds is not read and holds tokens in plain text; delete it from the profile's `builtin/grafana` directory.
- The metric controller's saved bindings in `metrics/configuration.json` still name the old provider. A saved Grafana default makes the finite path answer "unavailable", also in the `ui-next` graph, with no fallback. Remove that file, or the default in it.
- Share a datasource with a resource connection (signals bindings) to have its recipes answered from it.

## Signals for another plugin's types

A plugin that is lent a type of another plugin's connection can define signals for it: recipes in its own signals catalog. The host evaluates them by what evaluates the owner's recipes. The plugin is asked for the catalog with the connection `*` and gets no data.

- The id of each signal is the plugin's id with `-` written `_`, a dot, and **one word without a dot** (`acme_widgets.cpu_usage`). A plugin whose id has a part that begins with a digit cannot lend: no signal id can begin so.
- Every param of the recipe has a value. A recipe with an input, a datasource, a connection or an address is not read.
- Only recipes are read, not native descriptors, evaluators, logs or events.
