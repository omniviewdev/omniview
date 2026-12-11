# Configure background resource inventory

The new shell's palette can find resources in already-started connections without first opening their list. Background inventory reads only provider, type, representation and scope combinations from the host's allowlist. The provider still has to support and authorize the read with the connection's own credentials. Installing a plugin, providing a palette hint or advertising a list verb does not allow background reads.

The shipped Kubernetes policy covers Pods, Services, Deployments, ServiceAccounts, Namespaces and ClusterRoles. It does not include Secrets, ConfigMaps, Events, audit data or custom resources. Namespaced reads use one namespace per job. Discovering partitions lists the namespaces available to the connection, even if Namespaces are not enabled for search. A route that cannot enumerate namespace values does not fall back to an all-namespaces request.

Inventory keeps resource identity and names in memory for the authenticated window. Enumeration can transport resource bodies from the provider, so review what the chosen representation returns, not just what appears in results. Closing a window retires its inventory. A search does not call the provider. Choosing a result checks that exact resource again. An empty search result does not prove absence, even after an inventory read reaches the end of its cursor.

## Disable or restrict inventory

Restart Omniview with `OMNIVIEW_DISABLE_ESTATE_INVENTORY=1` to turn off all background inventory, including shipped rules. Alternatively, create `resource-inventory.yaml` in the instance's state root (beside `windows.json`) with:

```yaml
disabled: true
```

The host reads the file on startup. Restart after each change. A missing file uses the shipped policy. A malformed file disables background inventory instead of falling back to defaults. Neither form of opt-out changes results from resource views you already opened in that window.

To turn off background reads for a single plugin, give it an empty list. Lists replace the shipped rules for that plugin; they do not append to them. Other plugins keep their existing rules.

```yaml
plugins:
  kubernetes: []
```

## Author a reviewed rule

Review the provider's data, cost and permissions before adding an exact rule under its plugin ID. Copy that plugin's native resource type, representation and query dimensions as published in its catalog. Do not add a plugin, type, or scope just because it supports enumeration. For example, this policy replaces the Kubernetes defaults with only Services in `default` and `checkout`:

```yaml
plugins:
  kubernetes:
    - type: k8s:/services
      representation: kubernetes.model.v1/v1
      partition_by: namespace
      scope:
        - {dimension: namespace, match: oneOf, values: [default, checkout]}
        - {dimension: name, match: any}
```

- `type` and `representation` are exact provider tokens, not patterns. List each type at most once, up to 32 types per plugin. No wildcard applies to plugin IDs or types.
- `scope` names every query dimension other than a discovered partition. For a dimensionless type use `scope: []`. Explicitly use `any` for query-only dimensions, and use `oneOf` with exactly one value for each fixed identity dimension.
- `partition_by` names one identity dimension whose values the provider can discover on that connection. Omit its constraint to use the provider's available values, or constrain it with `oneOf` to use only matching values. An empty list discovers no resources. If the provider cannot supply values, the host does not scan that partitioned kind. To read a single namespace without discovery, omit `partition_by` and specify that namespace with `oneOf`.
- New rules apply only to started connections with matching catalog support for enumeration and exact Get. They never start a connection or broaden its scope.

Plugin authors can give administrators a reviewed rule for their plugin using this same format. Approval lives in the host instance's file, not in a plugin bundle or its UI. No new SDK capability is required.

## Native and browser ownership

A native window uses the ID supplied by Wails' native transport. A browser document must match its own registered Wails events socket; naming a window or receiving a fallback window does not grant an attachment. Browser reconnects replace the previous attachment. The audit gateway and external agent tools cannot start or query the inventory.
