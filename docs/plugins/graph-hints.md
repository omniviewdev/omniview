# Graph hints: advise how the graph draws your resources

A plugin can advise the graph with data. The hints sit in a visual pack, beside the icons and tones of your resource types, and the host reads them with the pack. You write no drawing code and no style: the Kit's canvas never reads a resource's name or a relationship's name, and a plugin never draws on it. The Graph page, a page's graph tab (a detail page's tab of kind `graph`) and any page of yours that uses the runtime's scene helpers apply what you declare. A graph tab is of one object: it draws no frames, and it has chips only where the connection is recorded.

Use hints when the structured view (**Structure**) draws your resources in a poor order, in too many cards or without the facts a person reads first. The defaults need none of them, and a pack with no `graph` section behaves as it did.

## Where they go

Add a `graph` member to a pack your `plugin.yaml` already declares under `visuals.packs` (capability `visuals`). The pack's `schema` stays `omniview.visuals/v1`.

```json
{
  "schema": "omniview.visuals/v1",
  "id": "pgo/kinds",
  "graph": {
    "relations": [{ "type": "pgo.replicates", "role": "flow", "first": "source" }],
    "types": [{
      "target": { "provider": "kubernetes", "type": "k8s:/pods" },
      "when": [{ "field": "pgo.cluster", "op": "present" }],
      "tier": 2,
      "groupBy": { "fact": "pgo.role" },
      "chips": [{ "fact": "pgo.lagMs", "format": "duration", "attentionAbove": 1000 }]
    }, {
      "target": { "provider": "pgo", "type": "pgo::v1::PostgresCluster" },
      "line": { "tone": "teal", "label": "Replication", "relations": ["pgo.replicates"] }
    }],
    "lenses": [{
      "id": "pgo.replication",
      "label": "Replication",
      "spine": ["flow"],
      "groupBy": [{ "by": "fact", "name": "pgo.role" }],
      "lanes": false,
      "direction": "right",
      "fold": { "dock": false, "stackAt": 4 },
      "relations": "all"
    }]
  }
}
```

The Kubernetes plugin carries a small `graph` section as a worked example in `visuals/kubernetes-kinds.json`: a tier for each of Deployments, ReplicaSets and Pods, replica counts and restarts as chips, and a fold threshold for Pods. It ships with [omniview-plugin-kubernetes#448](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/448), which is open and not yet merged, so no released Kubernetes plugin has it.

## What you can say

All three lists are optional. An unknown field, a field written twice or a `null` is an error, and so is a `graph` section declared twice.

**`relations`: the role of your own relationship types.** `type` must be your own `<plugin>.<name>`. `role` says what the line means to the layout. A lens's `spine` names the roles whose lines set ranks: by default `hierarchy` and `flow`, and `flow` and `reference` in the Dependencies lens.

| Role | Meaning | Drawn as |
| --- | --- | --- |
| `hierarchy` | The source makes or runs the target. | A trunk and branches, with no arrow. |
| `flow` | Requests or data move along it. | An elbow line with an arrow. |
| `reference` | The source reads or needs the target. | A thin line with an arrow, or a pill docked on the target. |
| `placement` | The source sits on or in the target. | The target is drawn first. A lens that groups by the relationship draws it as a frame. |

`first` is `source` or `target` and names the end that is drawn first. A relationship of the SDK's core set (`owns`, `selects`, `runs_on` and the rest) keeps its role, and a hint for one is refused. Without a hint your relationship is a `reference` in read order.

**`types`: what a resource of one type looks like in a structured view.** Each entry needs a `target` (`provider` and `type`) and at least one of:

| Field | Meaning |
| --- | --- |
| `tier` | A whole number from 0 to 15 that orders the types of one chain. A lens that draws lanes (Traffic does) pins the rank by it and names the lane; without lanes it only orders peers that the lines leave tied. A line always wins: a pin that the lines make impossible is not obeyed. |
| `fold` | `{ "atLeast": N }`, from 2 to 50: how many siblings of this type that have the same connections become one stack. |
| `form` | `card` or `dot`. |
| `groupBy` | `{ "fact": "name" }`: frame the resources by a recorded fact. |
| `chips` | At most four facts to show on the card, in priority order. `fact` names a recorded fact. `format` is a unit the Kit knows, or `duration` for a number of milliseconds. `attentionAbove` marks a number above it, in the unit as recorded, before it is scaled for display. A card draws as many of its first three chips as fit, each whole (cut at fourteen characters, with the whole text in its tip), and counts the rest as "+N". The host says four facts of its own (restarts, replicas ready of replicas wanted, and the age of a new resource) and its chips come first: if you declare a chip for one of them, the host's takes over that fact and the tone yours would have had, and yours is not drawn a second time. |
| `line` | `{ "tone", "label", "relations" }`: the colour of the lines that begin at the resource, and what it means. `tone` is `neutral`, `orange`, `green`, `blue`, `purple`, `pink`, `red` or `teal`. `label` is one line of plain text of at most 128 characters, with none that is invisible or turns the text: a colour is never drawn without its meaning, so the drawing lists each tone it shows with its label, and the list and a screen reader say it. `relations` names one to 16 relationship types; without it the entry is for every line that begins there. Where several entries match a resource, a line takes the first whose `relations` name its type, or that has none: put the entry for every line last. A line that ends at the resource is not coloured by it. |
| `missing` | `{ "fact", "label", "relations", "types" }`: what the resource leads to, for the host to draw where it knows that the connection has nothing of that name. `fact` names a recorded fact that holds the name, `label` says what kind of thing it is (the rule of a line's label), `relations` one to 16 relationship types that would reach it, and `types` one to 16 resource types of the target's own provider, with no `*`, that it could be one of. See [What is missing](#what-is-missing). |

A tone changes the ink of a line and its arrowhead and nothing else: a probable or removed relationship keeps its dashes. A selected line, a line that a comparison marks and a line that fails keep the colour that says so. A line that stands for several has a tone only where all of them have the same tone and label. In the person's own colours (forced colours) every line is plain, and the words remain. The graph of the Relationships section reads no hints, so its lines have no tone.

`when` narrows an entry to the resources whose recorded facts match all of up to eight selectors. A selector is `{ "field", "op", "value" | "values", "key" }`: `op` is `present`, `eq` or `in` (one to 32 values of one type), and `key` reads an entry of a fact that is a map of strings. A hint aimed at another provider's type needs a selector on a fact of your own named `<plugin>.<fact>`, so that it applies only to the resources you mark. The first matching entry sets each field (a `line` for each relationship type, and a `missing` whose fact holds a name), and an entry never reinterprets a value that an earlier chip already claimed. A fact that is missing is not zero: it matches no `eq` and draws no chip.

**`lenses`: your own presets for the lens picker.** A preset has the fields of the runtime's `GraphLens`: `id`, `label`, `spine` (up to four distinct roles; `[]` packs the frames without ranking), `groupBy` (at most two frames, outermost first), optional `boundaries` (at most three overlapping sets) and `keepTogether`, `lanes`, `direction` (`right` or `down`), `fold` (`dock` and `stackAt`) and `relations` (`"all"` or a list of relationship types). Every member but `boundaries` and `keepTogether` is required, so that an omitted filter never means "all". An `id` is 1 to 128 letters, digits and `. _ : / -`, and is not one of the four built-ins (`ownership`, `traffic`, `placement`, `dependencies`). A `label` is plain text of at most 128 characters. A person sees your presets next to the built-in lenses when the resource at the centre is one of your types.

A frame or boundary is chosen `by` one of: `scope` (with a `dimension`; an empty one is the whole scope), `fact` (with a `name`), `relation` (with a `type`), `connection`, `plugin` or `kind`.

## Who wins

A person's own choice (Group by, the direction) wins over the lens, and the lens wins over your pack. So a type's `groupBy` frames the resources, and its `fold` sets a stack size, only where the person has chosen no lens and no grouping. A `tier`, a `form`, `chips`, a `line` and a `missing` have no lens or choice of their own and apply in every structured view. Rings never read a hint.

## What the host asks for

A hint reads recorded facts, so the host asks for the facts you name (the selectors' `field`s, the `groupBy` facts, the chips' facts and the facts of `missing`) with the next read of the neighbourhood, after the first answer has told which types are drawn. A read carries at most 16 fact names in all, and the host fills them in this order: the status facts of the live-status setting, then the lens's own, then your selectors, groupings, and chips with the facts of `missing`, and last `displayName` (below), the host's own chip facts (`restarts`, `readyReplicas`, `desiredReplicas` and `createdAt`) and, with live status on, the instant the status began: those take the places that are left and none from you. Declare few. `status`, `statusRole` and `statusSince` are reserved: a pack cannot ask for them.

## How a resource is doing

A card can say the health of its resource, and it does so from facts and not from a hint. Declare the fact `statusRole` (kind `string`, tracked as `changes`) on a type, and `status` (kind `string`, tracked as `changes` too) for the word of your own that belongs to it. The role is one of seven, and any other value draws nothing:

| `statusRole` | Say it of a resource that | The graph tab says |
| --- | --- | --- |
| `healthy` | does what it is for | Healthy |
| `running` | is at work, and nothing is known of how well | Running |
| `progress` | is being made, changed or removed | In progress |
| `attention` | works, and a person should look | Needs attention |
| `error` | does not do what it is for | Error |
| `stopped` | was stopped on purpose | Stopped |
| `info` | has something to say that is no trouble | Information |

A page's graph tab and the graph of the Relationships section draw the role's glyph and word on the line of the kind, for a recorded connection only. The Graph page draws your `status` word with the glyph, and only while **live status** is on, which it is not by default. Leave the fact out when you do not know: a resource without a role has no mark, and is never said to be healthy. These two facts are not yours to put in a selector or a chip.

Track every fact that a drawing uses as `changes`: those of `when`, of a chip, of a name and of the health. A fact with no `track` is `latest`, and a change of a `latest` fact alone is not sent: the drawing keeps the earlier value until something else of the resource changes. Each change of a `changes` fact is a new version in the history, so round or leave out a value that changes all the time.

## What is missing

A record can point at a load balancer that was deleted. Nothing draws that by itself: a line needs two ends. With `missing`, a structured view of now draws a card with the name that the fact holds, the word "Not found" and your label, after the resources that name it and with one line from each (of the first of `relations`, with your `line`'s tone). All that name one thing share a card. It is not a resource: it opens nothing, and no count, filter, comparison, path or history has it.

```json
{
  "target": { "provider": "acme", "type": "dns.records" },
  "missing": { "fact": "targetName", "label": "Load balancer", "relations": ["exposes"], "types": ["lb.balancers"] }
}
```

The host draws it only when it knows all of this, and otherwise draws nothing:

- The resource refers to a value by a declared key, for one of `relations`, under a strong rule that is in force, and no resource of any open connection holds the value. A fact alone is not enough: declare the key.
- Every one of `types` declares keys and was listed whole in the connection, in every scope, and, for a type that is polled, in the last five minutes. A type that declares no key is never known whole, so do not name one. Say in your list whether you saw everything: a list that left out a region must not say that it was exhaustive.
- No line of one of `relations` goes from the resource to one of `types`, the walk goes on past the resource, and no other bound cut the answer.

So use one entry with a `when` for each kind of thing, with only the types it can be. A type that is polled can lag: something made since its last list is said to be missing until the next one. The graph of the Relationships section reads no hints and draws none.

## What a resource is called

An ID is often no name, so declare the fact `displayName` (kind `string`) on a type and give it what a person calls the resource: every place of the graph that names a recorded resource says it in place of the ID, on one line of at most 128 characters. A row of a list says the ID second; a card says its kind there, and the ID in its tip. A resource whose connection is not recorded keeps its ID in the Relationships section and in a page's graph tab, since reading a fact of it would list whole kinds of the connection.

## Bounds

The host refuses a pack that goes past a bound, so that the style of every type stays small.

- 256 relations, 8 lenses and 4,096 type entries for the whole plugin.
- At most 14 distinct chip facts in a pack and four chips for a type.
- One `groupBy` for a type.
- At most 296 declarations and 32 KiB of relations, lenses and wildcard type entries together, because the style of every type carries them, and the same sum with the entries of one exact type.

A `tier` outside 0 to 15, a `fold.atLeast` outside 2 to 50 and a lens's `fold.stackAt` outside 2 to 50 are not refused: they are set to the nearest value and reported as a warning.

## Check a pack

Check `omniview-dev version --require 'plugin verify'` first. Older bundled
controllers may lack either command. From a trusted Omniview host checkout
with graph support, build and use its controller directly:

```sh
DEV="$(GOWORK=off task --silent dev:cli:build)"
"$DEV" version --require 'plugin verify'
"$DEV" plugin verify --path /absolute/path/to/plugin
```

The command reads `plugin.yaml`, parses every declared pack with the host's own decoder and prints each clamped value as a warning (`graph.types[0].tier clamped to 15; use an integer from 0 to 15`). An error stops it with the place of the first fault (`graph.types[2]: …`), and it never prints the contents of your files. It does not build, run, install or publish the plugin.

## Not supported

- Drawing code, custom node or line renderers, arbitrary styling, and a card decorator or hover section of your own. Plugins give data; the host draws.
- A change to the role of a core relationship. Describe your own relationship types instead.
- A hint for a resource you do not record facts for: a hint that depends on a fact is silent until the fact arrives.

The decisions behind these rules are in [`docs/graph/DECISIONS.md`](../graph/DECISIONS.md) and the entry for a pack's `graph` section in [`docs/graph/MIGRATING.md`](../graph/MIGRATING.md#add-drawing-hints-to-a-visual-pack-f12). What the Graph page does with the result is in [`ui-next/graph/README.md`](../../ui-next/graph/README.md#plugin-hints).
