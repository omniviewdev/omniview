# Contract migrations

One entry per breaking change to a surface the host or the plugin SDK owns. A break is a new major of the surface, with the old major deleted in the same release and every first-party plugin updated alongside it. There is no compatibility code: a plugin moves to the new SDK and rebuilds. See the [contract model](README.md).

Entries are newest first, keyed by surface id. Surfaces with a persisted format also state the data migration step.

## Entry template

```md
### `owner/name@N` → `owner/name@N+1` (host v0.0.0 / SDK v0.0.0)

**What broke.** One sentence naming the items removed or changed.

**Why.** One sentence on why the new shape is better.

**Before.**

    // code, manifest or JSON the old major accepted

**After.**

    // the same thing on the new major

**Plugin changes.** The steps an author takes, in order. For a persisted format: the data migration the host runs or the author's one-time step.

**First-party plugins.** The plugin PRs that moved in the same release.
```

## Entries

### `sdk/link@1` → `sdk/link@2` (host unreleased / SDK v0.47.0)

**What broke.** `KindAWSLogsGroup` (`aws.logs.group`) is removed, and `aws.ec2.instance`, `aws.ebs.volume`, `aws.efs.filesystem`, `aws.efs.accesspoint` and `aws.vpc.id` refuse an identifier that is not in lower case; `KeyField` gains `When`, a `KeyCondition`, and the kinds of AWS read the forms that a body carries.

**Why.** A log group named by its name alone joined the groups of two accounts as one resource, `SG-0123abcd` is a name and joins no group, and a condition lets a field be read for the records it is about: a Service of type `LoadBalancer`, a volume of one driver.

**Before.**

    link.KeyField{Kind: link.KindAWSLogsGroup, Path: "LogGroupName"}
    link.KeyField{Kind: link.KindAWSVPCID, Path: `metadata.annotations.example\.test/security-groups`, Split: ",", Relationship: "uses"} // read for every Service, of any type

**After.**

    link.KeyField{Kind: link.KindAWSARN, Path: "LogGroupArn"}
    link.KeyField{
        Kind: link.KindAWSVPCID, Path: `metadata.annotations.example\.test/security-groups`, Split: ",", Relationship: "uses",
        When: &link.KeyCondition{Path: "spec.type", Values: []string{"LoadBalancer"}},
    }

**Plugin changes.** Rebuild on SDK `v0.47.0`. Hold and refer to a log group by its ARN, `arn:<partition>:logs:<region>:<account>:log-group:<name>`. Write AWS identifiers in lower case, or leave the field to count them as values its kind refuses. Declare `When` where a field is about one type of record. The condition travels with the key declarations, under `linkKeys`, and `WireVersion` is unchanged: a host built on an SDK before `v0.47.0` refuses a catalog that declares one, and a host from this change reads it in the scan of the body that reads the keys. A record that does not meet a condition gives no key of the field and counts nothing. See [`docs/links/MIGRATING.md`](../links/MIGRATING.md) and the SDK's [migration table](https://github.com/omniviewdev/plugin-sdk/blob/v0.47.0/docs/plugins/MIGRATING.md).

**First-party plugins.** `omniview-plugin-kubernetes` (links L3, PR 3) and `omniview-plugin-aws` (links L3, PRs 4 and 5) move on `v0.47.0` in the same release train: the first declares conditions, the second holds log groups by ARN.

### `sdk/resource@4` → `sdk/resource@5` (host unreleased / SDK v0.45.0)

**What broke.** The relationship vocabulary of `DerivedLink.Relation`, `ResourceType.Links` and `RelationshipDescriptor.Type` is closed, `LinkRelationController` and `LinkRelationMember` are removed, `DerivedLink` carries a `Direction`, `RelationshipExtractor.Method` is an `ExtractorMethod`, and the resource wire moves from `4` to `5`.

**Why.** A relationship now has one meaning and one direction for every plugin, so the host reads a link without knowing which plugin wrote it.

**Before.**

    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: uid, Target: owner}
    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationMember, Target: member}

**After.**

    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: uid, Target: owner}
    resourcev2.DerivedLink{Relation: resourcev2.LinkRelationMemberOf, Direction: resourcev2.EdgeIncoming, Target: member}

**Plugin changes.** Rebuild on SDK `v0.45.0`. Rename `LinkRelationController` to `LinkRelationOwns` and `LinkRelationMember` to `LinkRelationMemberOf`. Set `Direction` on every derived link: `EdgeIncoming` when the object that carries the link is the owned one or the member, `EdgeSymmetric` for `same_resource` alone. Use a relation of the closed vocabulary (a core type, or `<plugin>.<name>`) and set `Method` to `MethodFieldPath`, `MethodLabelSelector` or `MethodLabelSelectorObject`. The host takes a relation of a plugin's own only when its prefix is the ID of that plugin and every declaration of it names one direction; it records no edge of another and lists it among the relationships it does not record. A plugin on wire `4` and a host on wire `5` refuse each other's first call. The SDK's [migration table](https://github.com/omniviewdev/plugin-sdk/blob/v0.45.0/docs/plugins/MIGRATING.md) lists every change.

**First-party plugins.** All three move on `v0.45.0` in the same release train: `omniview-plugin-kubernetes` (PR 2k), `omniview-plugin-aws` (PR 2a) and `omniview-plugin-vault` (PR 2v). The last two declare no relationship and need only the new pin and a rebuild.
