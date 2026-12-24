# Grafana builtin

Evaluates the PromQL recipes of other plugins against the Grafana and Prometheus-compatible servers that a person saved. It serves signals only and has no signal of its own.

The host fixes its one connection, `grafana/default`. Each datasource is saved through the signals `Configure` calls, which ask a person, and is an evaluator of the catalog.

## Settings

| Setting | Meaning |
| --- | --- |
| `url` | Address of the server. |
| `kind` | `grafana`, `prometheus` or `cloud`. |
| `datasource_uid` | Grafana only: the Prometheus datasource that is queried through it. |
| `username` | Prometheus with basic authentication, or a cloud instance. |
| `allow_insecure_http` | Allows plain HTTP, token included. |

The credential slot `token` takes a bearer credential, bound per datasource. The token is read at each request and never written to `datasources.json`, which lives in the plugin's private directory with mode 0600.

## Rules

- No redirects are followed.
- Plain HTTP needs `allow_insecure_http`. A cloud needs HTTPS and a username. A Grafana takes no username.
- Saving a datasource with another address, kind, UID or username forgets the bound token, which a person binds again.
- A test of values that are not saved sends no token.
- Errors hold no address, response body or token.
- An answer that writes the token back is refused.
- A server answers a wrong query with 400 or 422 and an error of the Prometheus API. Every other failure (not reached, too slow, any other status, a redirect, a page that is not an API answer, a token that cannot be read) is one of the source, and a read that nothing was answered of says which. A test of a saved datasource whose server does not answer in time fails with that, and has no issue.
- A server's `warnings` and `isPartial` are not read: a partial answer is not marked as one.

**Residual risk:** with `allow_insecure_http` the token crosses the network in the clear, and an HTTP proxy of the environment sees it.

The `connections.json` of earlier builds is not read. Where one holds a connection and nothing was saved here, the window says so once; `connections.told` marks that it did.
