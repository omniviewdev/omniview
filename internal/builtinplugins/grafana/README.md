# Grafana builtin

Evaluates the PromQL recipes of other plugins against the Grafana and Prometheus-compatible servers that a person saved. It serves signals only and has no signal of its own.

The host fixes its one connection, `grafana/default`. Each datasource is saved through the signals `Configure` calls, which ask a person, and is an evaluator of the catalog.

## Products and settings

| Product (type) | Settings | What it needs |
| --- | --- | --- |
| Prometheus (`prometheus`), also Thanos, Mimir and VictoriaMetrics | `url`, `username`, `allow_insecure_http` | A `username` only for basic authentication. |
| Grafana (`grafana`) | `url`, `datasource_uid`, `allow_insecure_http` | The UID of the Prometheus data source that is queried through it. |
| Grafana Cloud (`grafana_cloud`) | `url`, `username` | HTTPS, the instance ID as `username`, and a token. |

The state file says the kind of each (`grafana`, `prometheus` or `cloud`), as earlier builds wrote it, and a source is listed with the settings of its product alone.

The credential slot `token` takes a bearer credential, bound per datasource. The token is read at each request and never written to `datasources.json`, which lives in the plugin's private directory with mode 0600.

## A test

Three steps: the server answered, it accepted the sign-in, and it has data. A test that passed reads one number with its last hour: the CPU in use (`sum(rate(container_cpu_usage_seconds_total{...}[5m]))`), and where the source has none the targets that are up (`sum(up)`). A source with neither, or whose query is refused as one too heavy is, is asked for the names of its labels in that hour: one that has any passes with no number. A Grafana also offers its Prometheus data sources for `datasource_uid`; a token that may list them needs no UID typed.

No text of a server is in an answer. A failure is said by the steps, by the reason of one, and by one issue:

| What happened | answered | signedIn | hasData | Reason | Issue |
| --- | --- | --- | --- | --- | --- |
| Nothing answered | failed | skipped | skipped | | `unreachable` |
| No answer in time | failed | skipped | skipped | `tooSlow` | `unreachable` |
| The name of the address cannot be resolved | failed | skipped | skipped | `addressNotFound` | `unreachable` |
| The connection is refused (not one of a proxy of the environment) | failed | skipped | skipped | `connectionRefused` | `unreachable` |
| A certificate of an unknown issuer, or one that is refused for another reason | failed | skipped | skipped | `certificateUntrusted` | `url`, `unreachable` |
| A certificate for another name | failed | skipped | skipped | `certificateWrongName` | `url`, `unreachable` |
| A certificate that has expired or is not yet valid | failed | skipped | skipped | `certificateExpired` | `url`, `unreachable` |
| The sign-in was refused (401) | passed | failed | skipped | | `unauthorized` |
| The sign-in may not read (403 with `status: "error"`, or of a Grafana with a `message`) | passed | passed | failed | `noPermission` | `unauthorized` |
| A sign-in, block or other page answered (403 included), a redirect, or plain HTTP at an https address | passed | skipped | failed | `unexpectedAnswer` | `url`, `failed` |
| A limit is reached (429) | passed | skipped or passed | failed | `limitReached` | `failed` |
| The server answered with an error (5xx, a cut answer) | passed | skipped or passed | failed | `serverError` | `failed` |
| A Grafana too old to serve a data source by its UID (it answers 404, or 400 before 9) | passed | passed | failed | `notOffered` | `url`, `failed` |
| A Grafana with no data source of the UID | passed | passed | failed | | `datasource_uid`, `failed` |
| A Grafana that does not serve the UID and does not let its sources be listed | passed | passed | failed | `serverError` | `failed` |
| No UID yet | passed | passed | skipped | | `datasource_uid`, `required` |
| The token cannot be read | skipped | skipped | skipped | | `required` |

A server that checks no sign-in accepts any token: the step then says only that it did not refuse it.

With no sign-in the SDK says `signedIn` as skipped, a server that wants one counts as reached and the step says `signInWanted`, also of one that refuses only the read, which then has no `noPermission`, and `failed` reads as `unreachable`.

## Rules

- No redirects are followed.
- Plain HTTP needs `allow_insecure_http`. A cloud needs HTTPS and a username. A Grafana takes no username.
- Saving a datasource with another address, kind, UID or username forgets the bound token, which a person binds again.
- A test of values that are not saved sends a token only when the host lends one for that test, to the origin of its URL alone.
- Errors hold no address, response body or token.
- An answer that writes the token back is refused.
- A server answers a wrong query with 400 or 422 and an error of the Prometheus API. Every other failure (not reached, too slow, any other status, a redirect, a page that is not an API answer, a token that cannot be read) is one of the source, and a read that nothing was answered of says which. A test of a saved datasource whose server does not answer in time fails with that, and has no issue.
- A server's `warnings` and `isPartial` are not read: a partial answer is not marked as one.

**Residual risk:** with `allow_insecure_http` the token crosses the network in the clear, and an HTTP proxy of the environment sees it.

The `connections.json` of earlier builds is not read. Where one holds a connection and nothing was saved here, the window says so once; `connections.told` marks that it did.
