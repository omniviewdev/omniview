# `omniview_dev_*` MCP tools against a live host

Run on 2026-12-08 against a real host started by `omniview-dev` from a scratch collection, with the Vault plugin linked for development, called over the relay's HTTP MCP endpoint (`POST http://127.0.0.1:19590/mcp`, streamable HTTP, bearer token). Every response below is the relay's answer as received; nothing is edited except that the bearer token is never printed.

## Setup

- Collection: `/tmp/ws4-mcp-demo/collection`, repositories `omniview` (this branch), `vault` (`origin/main`, plugin id `vault`), `plugin-sdk` (`v0.34.0`, source; vault pins v0.33.0, below the controller's floor v0.34.0, so the SDK has to be selected as source).
- Workspace `demo`, `--mode browser --live-frontend=false --watch=false`, created and started with the `omniview-dev` built from the host checkout (`task --silent dev:cli:build`).
- Host code: branch `feat/ws4-plugin-devtools` (checkout of `430f6c151`, then the devtools change that keeps the family offered while a plugin is loaded again, `9902f19e8` when it was applied; the branch has since been rebased, and its commit for that change now looks like `ee230a2bb`). `git diff 9902f19e8 -- backend internal main.go` of the running checkout is empty. Frontend was not served.
- The Vault plugin is the workspace's own copy of the repository (`.../workspaces/demo/vault`), a scratch worktree: the compile error below was made in it, not in the real repository.
- Relay config seeded into the profile's `settings.db` before the host started, with a small program that calls the host's own `SaveMCPRelayConfig` (a Go overlay build, nothing added to any checkout): `enabled: true`, `port: 19590`, a known random token, `global.preset: "all"`. For the last section `toolOverrides.omniview_dev_unload.confirm = false` was added and the host restarted (see "Unload").
- Client: a 40-line Python script (initialize, `notifications/initialized`, `tools/list`, `tools/call`).

## What was found first, and fixed

On the first run of this demo (host at `430f6c151`), `omniview_dev_rebuild` and `omniview_dev_reload` did their work (the plugin was rebuilt and restarted) but answered:

```json
{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"tool invocation failed"}],"isError":true}}
```

The audit log said `Outcome: "result-retired"` for each of them (`14:31:11 omniview_dev_rebuild`, `14:32:00` and `14:32:11 omniview_dev_reload`). Polling `tools/list` every 10 ms during a `dev_reload` showed the family vanish and return:

```
0.0  7      # omniview_dev_* tools offered
2.16 0      # while the manager loads vault again (record absent from ListPlugins)
2.41 7
```

`Tools()` returned nothing while the plugin was absent from the manager's list, the relay's catalog changed, and the authority retired the call in flight. Fixed on the branch by WS4Wiring; with the fix the same polling shows `0.0 7` and nothing else, and the three calls below succeed. The rest of this file is the run with the fix.

## `tools/list`


| Tool | read-only | destructive | idempotent | title |
|---|---|---|---|---|
| `omniview_dev_load` | False | False | False | Load a development plugin |
| `omniview_dev_logs` | True | False | True | Read development output |
| `omniview_dev_plugins` | True | False | True | List development plugins |
| `omniview_dev_problems` | True | False | True | List development problems |
| `omniview_dev_rebuild` | False | False | False | Rebuild a development plugin |
| `omniview_dev_reload` | False | False | False | Reload a development plugin |
| `omniview_dev_unload` | False | True | False | Unload a development plugin |

`omniview_dev_logs` input schema, as listed:

```json
{
  "additionalProperties": false,
  "properties": {
    "after": {
      "description": "Return the lines after this line number; omit for the last lines.",
      "minimum": 0,
      "type": "integer"
    },
    "limit": {
      "description": "Most lines to return; 200 when omitted.",
      "maximum": 1000,
      "minimum": 1,
      "type": "integer"
    },
    "plugin_id": {
      "description": "ID of a development plugin; dev_plugins lists them.",
      "minLength": 1,
      "type": "string"
    }
  },
  "required": [
    "plugin_id"
  ],
  "type": "object"
}
```

## Calls

### 1. List the development plugins

Call `omniview_dev_plugins` with `{}` (0.1 s):

```json
{
  "revision": 5,
  "plugins": [
    {
      "id": "vault",
      "name": "HashiCorp Vault",
      "version": "0.1.0",
      "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
      "phase": "ready",
      "ui": false,
      "backend": true,
      "generation": "08101449-3eb7-46e1-9829-5ca01de5051f",
      "stages": [
        {
          "name": "build",
          "state": "ready"
        },
        {
          "name": "backend",
          "state": "ready"
        },
        {
          "name": "controllers",
          "state": "ready"
        }
      ],
      "lastBuild": {
        "at": "2026-12-08T14:40:29-06:00",
        "durationMs": 1377
      },
      "problems": [],
      "errors": 0,
      "warnings": 0,
      "actions": [
        {
          "action": "restart"
        },
        {
          "action": "rebuild"
        },
        {
          "action": "reload"
        },
        {
          "action": "stop"
        }
      ]
    }
  ],
  "worst": "ready"
}
```

### 2. Reload (with the tool family polled concurrently: it stayed at 7)

`tools/list` was polled every 10 ms in a second process during the call; it printed one line, `0.0 7`, and no change.

Call `omniview_dev_reload` with `{"plugin_id":"vault"}` (0.3 s):

```json
{
  "ok": true,
  "plugin": {
    "id": "vault",
    "name": "HashiCorp Vault",
    "version": "0.1.0",
    "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
    "phase": "ready",
    "ui": false,
    "backend": true,
    "generation": "08101449-3eb7-46e1-9829-5ca01de5051f",
    "stages": [
      {
        "name": "build",
        "state": "ready"
      },
      {
        "name": "backend",
        "state": "ready"
      },
      {
        "name": "controllers",
        "state": "ready"
      }
    ],
    "lastBuild": {
      "at": "2026-12-08T14:40:29-06:00",
      "durationMs": 1377
    },
    "problems": [],
    "errors": 0,
    "warnings": 0,
    "actions": [
      {
        "action": "restart"
      },
      {
        "action": "rebuild"
      },
      {
        "action": "reload"
      },
      {
        "action": "stop"
      }
    ]
  }
}
```

### 3. Rebuild

Call `omniview_dev_rebuild` with `{"plugin_id":"vault"}` (1.2 s):

```json
{
  "ok": true,
  "plugin": {
    "id": "vault",
    "name": "HashiCorp Vault",
    "version": "0.1.0",
    "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
    "phase": "ready",
    "ui": false,
    "backend": true,
    "generation": "08101449-3eb7-46e1-9829-5ca01de5051f",
    "stages": [
      {
        "name": "build",
        "state": "ready"
      },
      {
        "name": "backend",
        "state": "ready"
      },
      {
        "name": "controllers",
        "state": "ready"
      }
    ],
    "lastBuild": {
      "at": "2026-12-08T14:40:43-06:00",
      "durationMs": 925
    },
    "problems": [],
    "errors": 0,
    "warnings": 0,
    "actions": [
      {
        "action": "restart"
      },
      {
        "action": "rebuild"
      },
      {
        "action": "reload"
      },
      {
        "action": "stop"
      }
    ]
  }
}
```

### 4. Logs (last lines)

Call `omniview_dev_logs` with `{"plugin_id":"vault","limit":40}` (0.1 s):

```json
{
  "entries": [
    {
      "seq": 1,
      "timestamp": "2026-12-08T14:40:28-06:00",
      "source": "go-watch",
      "level": "info",
      "message": "Watching 379 directories for Go changes",
      "pluginID": "vault"
    },
    {
      "seq": 2,
      "timestamp": "2026-12-08T14:40:28-06:00",
      "source": "go-build",
      "level": "info",
      "message": "Running initial build...",
      "pluginID": "vault"
    },
    {
      "seq": 3,
      "timestamp": "2026-12-08T14:40:42-06:00",
      "source": "go-build",
      "level": "info",
      "message": "Rebuilding after manual-trigger",
      "pluginID": "vault"
    }
  ],
  "next": 3,
  "more": false
}
```

### 5. Problems of a clean plugin

Call `omniview_dev_problems` with `{"plugin_id":"vault"}` (0.1 s):

```json
{
  "phase": "ready",
  "problems": []
}
```

## A compile error

The scratch plugin copy got a new file, `pkg/zz_broken.go`: `var broken int = "not an int"`. Its own watcher rebuilt it (log line 4 below); then:

### 6. Rebuild fails: `ok: false`, the compiler's error with file, line and column

Call `omniview_dev_rebuild` with `{"plugin_id":"vault"}` (0.4 s):

```json
{
  "ok": false,
  "error": "Plugin build failed: pkg/zz_broken.go:4:18: cannot use \"not an int\" (untyped string constant) as int value in variable declaration",
  "plugin": {
    "id": "vault",
    "name": "HashiCorp Vault",
    "version": "0.1.0",
    "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
    "phase": "failed",
    "ui": false,
    "backend": true,
    "generation": "08101449-3eb7-46e1-9829-5ca01de5051f",
    "stages": [
      {
        "name": "build",
        "state": "error"
      },
      {
        "name": "backend",
        "state": "pending"
      },
      {
        "name": "controllers",
        "state": "pending"
      }
    ],
    "lastBuild": {
      "at": "2026-12-08T14:41:02-06:00",
      "durationMs": 308
    },
    "error": "Plugin build failed: pkg/zz_broken.go:4:18: cannot use \"not an int\" (untyped string constant) as int value in variable declaration",
    "problems": [
      {
        "source": "go-build",
        "severity": "error",
        "file": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault/pkg/zz_broken.go",
        "location": "pkg/zz_broken.go:4:18",
        "line": 4,
        "column": 18,
        "message": "cannot use \"not an int\" (untyped string constant) as int value in variable declaration"
      }
    ],
    "errors": 1,
    "warnings": 0,
    "actions": [
      {
        "action": "rebuild"
      },
      {
        "action": "restart"
      },
      {
        "action": "reload"
      },
      {
        "action": "stop"
      }
    ]
  }
}
```

### 7. Problems

Call `omniview_dev_problems` with `{"plugin_id":"vault"}` (0.2 s):

```json
{
  "phase": "failed",
  "error": "Plugin build failed: pkg/zz_broken.go:4:18: cannot use \"not an int\" (untyped string constant) as int value in variable declaration",
  "problems": [
    {
      "source": "go-build",
      "severity": "error",
      "file": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault/pkg/zz_broken.go",
      "location": "pkg/zz_broken.go:4:18",
      "line": 4,
      "column": 18,
      "message": "cannot use \"not an int\" (untyped string constant) as int value in variable declaration"
    }
  ]
}
```

### 8. Logs after line 3 (`after` pages the output)

Call `omniview_dev_logs` with `{"plugin_id":"vault","after":3,"limit":40}` (0.1 s):

```json
{
  "entries": [
    {
      "seq": 4,
      "timestamp": "2026-12-08T14:40:58-06:00",
      "source": "go-build",
      "level": "info",
      "message": "Rebuilding after zz_broken.go",
      "pluginID": "vault"
    },
    {
      "seq": 5,
      "timestamp": "2026-12-08T14:40:59-06:00",
      "source": "go-build",
      "level": "error",
      "message": "# github.com/omniviewdev/omniview-plugin-vault/pkg",
      "pluginID": "vault"
    },
    {
      "seq": 6,
      "timestamp": "2026-12-08T14:40:59-06:00",
      "source": "go-build",
      "level": "error",
      "message": "pkg/zz_broken.go:4:18: cannot use \"not an int\" (untyped string constant) as int value in variable declaration",
      "pluginID": "vault"
    },
    {
      "seq": 7,
      "timestamp": "2026-12-08T14:40:59-06:00",
      "source": "go-build",
      "level": "error",
      "message": "{\"type\":\"omniview:plugin/build-failed\",\"title\":\"Plugin build failed\",\"status\":500,\"detail\":\"# github.com/omniviewdev/omniview-plugin-vault/pkg\\npkg/zz_broken.go:4:18: cannot use \\\"not an int\\\" (untyped string constant) as int value in variable declaration\\n\"}",
      "pluginID": "vault"
    },
    {
      "seq": 8,
      "timestamp": "2026-12-08T14:41:02-06:00",
      "source": "go-build",
      "level": "info",
      "message": "Rebuilding after manual-trigger",
      "pluginID": "vault"
    },
    {
      "seq": 9,
      "timestamp": "2026-12-08T14:41:02-06:00",
      "source": "go-build",
      "level": "error",
      "message": "# github.com/omniviewdev/omniview-plugin-vault/pkg",
      "pluginID": "vault"
    },
    {
      "seq": 10,
      "timestamp": "2026-12-08T14:41:02-06:00",
      "source": "go-build",
      "level": "error",
      "message": "pkg/zz_broken.go:4:18: cannot use \"not an int\" (untyped string constant) as int value in variable declaration",
      "pluginID": "vault"
    },
    {
      "seq": 11,
      "timestamp": "2026-12-08T14:41:02-06:00",
      "source": "go-build",
      "level": "error",
      "message": "{\"type\":\"omniview:plugin/build-failed\",\"title\":\"Plugin build failed\",\"status\":500,\"detail\":\"# github.com/omniviewdev/omniview-plugin-vault/pkg\\npkg/zz_broken.go:4:18: cannot use \\\"not an int\\\" (untyped string constant) as int value in variable declaration\\n\"}",
      "pluginID": "vault"
    }
  ],
  "next": 11,
  "more": false
}
```

### 9. The plugin as listed while broken

Call `omniview_dev_plugins` with `{}` (0.1 s):

```json
{
  "revision": 18,
  "plugins": [
    {
      "id": "vault",
      "name": "HashiCorp Vault",
      "version": "0.1.0",
      "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
      "phase": "failed",
      "ui": false,
      "backend": true,
      "generation": "08101449-3eb7-46e1-9829-5ca01de5051f",
      "stages": [
        {
          "name": "build",
          "state": "error"
        },
        {
          "name": "backend",
          "state": "pending"
        },
        {
          "name": "controllers",
          "state": "pending"
        }
      ],
      "lastBuild": {
        "at": "2026-12-08T14:41:02-06:00",
        "durationMs": 308
      },
      "error": "Plugin build failed: pkg/zz_broken.go:4:18: cannot use \"not an int\" (untyped string constant) as int value in variable declaration",
      "problems": [
        {
          "source": "go-build",
          "severity": "error",
          "file": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault/pkg/zz_broken.go",
          "location": "pkg/zz_broken.go:4:18",
          "line": 4,
          "column": 18,
          "message": "cannot use \"not an int\" (untyped string constant) as int value in variable declaration"
        }
      ],
      "errors": 1,
      "warnings": 0,
      "actions": [
        {
          "action": "rebuild"
        },
        {
          "action": "restart"
        },
        {
          "action": "reload"
        },
        {
          "action": "stop"
        }
      ]
    }
  ],
  "worst": "failed"
}
```

The file was removed and the plugin rebuilt:

### 10. Rebuild succeeds

Call `omniview_dev_rebuild` with `{"plugin_id":"vault"}` (1.6 s):

```json
{
  "ok": true,
  "plugin": {
    "id": "vault",
    "name": "HashiCorp Vault",
    "version": "0.1.0",
    "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
    "phase": "ready",
    "ui": false,
    "backend": true,
    "generation": "08101449-3eb7-46e1-9829-5ca01de5051f",
    "stages": [
      {
        "name": "build",
        "state": "ready"
      },
      {
        "name": "backend",
        "state": "ready"
      },
      {
        "name": "controllers",
        "state": "ready"
      }
    ],
    "lastBuild": {
      "at": "2026-12-08T14:41:08-06:00",
      "durationMs": 1227
    },
    "problems": [],
    "errors": 0,
    "warnings": 0,
    "actions": [
      {
        "action": "restart"
      },
      {
        "action": "rebuild"
      },
      {
        "action": "reload"
      },
      {
        "action": "stop"
      }
    ]
  }
}
```

### 11. Problems are empty again

Call `omniview_dev_problems` with `{"plugin_id":"vault"}` (0.1 s):

```json
{
  "phase": "ready",
  "problems": []
}
```

## Refused calls

### 12. Load a plugin that is running

Call `omniview_dev_load` with `{"plugin_id":"vault"}` (0.1 s):

```json
{
  "content": [
    {
      "type": "text",
      "text": "Cannot start vault: The plugin is running: stop it first."
    }
  ],
  "isError": true
}
```

### 13. Unknown plugin

Call `omniview_dev_logs` with `{"plugin_id":"nope"}` (0.1 s):

```json
{
  "content": [
    {
      "type": "text",
      "text": "Plugin not found: No plugin with id 'nope' was found."
    }
  ],
  "isError": true
}
```

## Unload

`omniview_dev_unload` is annotated destructive, so with the `all` preset the relay asks the user to confirm it. No one answered in the headless host:

```json

{
 "seconds": 120.0,
 "status": 200,
 "content_type": "text/event-stream",
 "body": ""
}
```

The audit log shows the request and then the timeout, two minutes later: `14:36:07 omniview_dev_unload consent-requested`, `14:38:07 omniview_dev_unload consent-timeout` (three times over the run, each with the same empty body for the client). The relay code returns `errorResult("confirmation timed out after 2 minutes")` for that case, yet the client received HTTP 200, `text/event-stream` and an empty body. This is the relay's consent path, not the devtools tools; it is noted in the summary rather than fixed here.

To call unload at all, the relay config was reseeded with `omniview_dev_unload` confirmation off (the `omniview_dev_unload` entry of `global.toolOverrides`), and the host restarted with `omniview-dev workspace up`:

### 14. Unload: plugin stopped, stays linked, offers only `start`

Call `omniview_dev_unload` with `{"plugin_id":"vault"}` (0.1 s):

```json
{
  "ok": true,
  "plugin": {
    "id": "vault",
    "name": "HashiCorp Vault",
    "version": "0.1.0",
    "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
    "phase": "stopped",
    "ui": false,
    "backend": true,
    "stages": [],
    "problems": [],
    "errors": 0,
    "warnings": 0,
    "actions": [
      {
        "action": "start"
      }
    ]
  }
}
```

### 15. The list after unload (revision 8: the tools were still offered; `tools/list` polled during unload stayed at 7)

Call `omniview_dev_plugins` with `{}` (0.1 s):

```json
{
  "revision": 8,
  "plugins": [
    {
      "id": "vault",
      "name": "HashiCorp Vault",
      "version": "0.1.0",
      "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
      "phase": "stopped",
      "ui": false,
      "backend": true,
      "stages": [],
      "problems": [],
      "errors": 0,
      "warnings": 0,
      "actions": [
        {
          "action": "start"
        }
      ]
    }
  ],
  "worst": "stopped"
}
```

### 16. Reload of a stopped plugin is refused

Call `omniview_dev_reload` with `{"plugin_id":"vault"}` (0.1 s):

```json
{
  "content": [
    {
      "type": "text",
      "text": "Cannot reload vault: The plugin is stopped: start it first."
    }
  ],
  "isError": true
}
```

### 17. Load starts it again

Call `omniview_dev_load` with `{"plugin_id":"vault"}` (1.2 s):

```json
{
  "ok": true,
  "plugin": {
    "id": "vault",
    "name": "HashiCorp Vault",
    "version": "0.1.0",
    "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
    "phase": "ready",
    "ui": false,
    "backend": true,
    "generation": "c22e4ab9-68c1-4b82-9832-3fc2dc1724c0",
    "stages": [
      {
        "name": "build",
        "state": "ready"
      },
      {
        "name": "backend",
        "state": "ready"
      },
      {
        "name": "controllers",
        "state": "ready"
      }
    ],
    "lastBuild": {
      "at": "2026-12-08T14:46:12-06:00",
      "durationMs": 862
    },
    "problems": [],
    "errors": 0,
    "warnings": 0,
    "actions": [
      {
        "action": "restart"
      },
      {
        "action": "rebuild"
      },
      {
        "action": "reload"
      },
      {
        "action": "stop"
      }
    ]
  }
}
```

### 18. The list after load

Call `omniview_dev_plugins` with `{}` (0.1 s):

```json
{
  "revision": 13,
  "plugins": [
    {
      "id": "vault",
      "name": "HashiCorp Vault",
      "version": "0.1.0",
      "source": "/private/tmp/ws4-mcp-demo/collection/workspaces/demo/vault",
      "phase": "ready",
      "ui": false,
      "backend": true,
      "generation": "c22e4ab9-68c1-4b82-9832-3fc2dc1724c0",
      "stages": [
        {
          "name": "build",
          "state": "ready"
        },
        {
          "name": "backend",
          "state": "ready"
        },
        {
          "name": "controllers",
          "state": "ready"
        }
      ],
      "lastBuild": {
        "at": "2026-12-08T14:46:12-06:00",
        "durationMs": 862
      },
      "problems": [],
      "errors": 0,
      "warnings": 0,
      "actions": [
        {
          "action": "restart"
        },
        {
          "action": "rebuild"
        },
        {
          "action": "reload"
        },
        {
          "action": "stop"
        }
      ]
    }
  ],
  "worst": "ready"
}
```

## Audit trail

The host's `MCP invocation audit` log for the run with the fix (`admitted` lines left out), for the final window and the first calls:

```
14:35:44 omniview_dev_reload  dispatched / succeeded
14:35:55 omniview_dev_rebuild dispatched / succeeded   (the compile error: ok:false is a result, not a failure)
14:36:07 omniview_dev_unload  consent-requested
14:38:07 omniview_dev_unload  consent-timeout
14:46:11 omniview_dev_unload  dispatched / succeeded
14:46:11 omniview_dev_plugins dispatched / succeeded
14:46:12 omniview_dev_load    dispatched / succeeded
```

No `result-retired` appears after the fix; the three before it are at 14:31:11, 14:32:00 and 14:32:11.
