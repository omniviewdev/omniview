# Migrating to signals

## Grafana metrics

The Grafana builtin now serves signals only. It no longer answers the finite metrics API, so the old UI shows no Grafana metrics.

- Save each server again as a datasource of the `grafana/default` connection, and bind its token to the datasource. The `connections.json` of earlier builds is not read and holds tokens in plain text; delete it from the profile's `builtin/grafana` directory.
- The metric controller's saved bindings in `metrics/configuration.json` still name the old provider. A saved Grafana default makes the finite path answer "unavailable", also in the `ui-next` graph, with no fallback. Remove that file, or the default in it.
- Share a datasource with a resource connection (signals bindings) to have its recipes answered from it.
