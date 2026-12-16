# Links migration notes

What a links phase renamed, moved or removed, and what a plugin author does now. Each change has one entry. Nothing is kept under its old name: no alias, no deprecated wrapper, no second path. A break of an SDK surface also has its entry in [`docs/contract/MIGRATING.md`](../contract/MIGRATING.md).

## Key declarations (L3)

Plugin SDK v0.47.0, surface `sdk/link@2`. The host reads what a plugin declares of keys with the SDK's own reader, so a plugin and a host that read one catalog read it alike.

| Before | Now |
| --- | --- |
| A key field was read for every record of its type. A path cannot say "only a Service of type `LoadBalancer`", so a Service that kept stale load balancer annotations still referred to what they named, and a node's provider ID of another cloud was counted as a value no kind accepts. | A plugin declares `KeyField.When`: a `link.KeyCondition` with a path that has no `#`, one to eight texts and `Prefix`. A record whose text at that path is one of the values, or begins with one when `Prefix` is set, is read. Any other record gives no key of the field and counts nothing: a value that is not read is not one that its kind refuses. Two fields that differ only in their condition are two fields. |
| A host read a declared condition as no condition. | The host reads it in the same scan of the body that reads the keys: the path of the condition is one of the paths the body is scanned for. A catalog that declares a condition needs this host. A host built on an SDK before v0.47.0 refuses it; a host built on v0.47.0 and not yet on this change would read the field for every record. |
| `link.KindAWSLogsGroup` (`aws.logs.group`), a log group by its name. It joined the log groups of two accounts that share a name as one resource. | Log groups are held and referred to by `aws.arn`: `arn:<partition>:logs:<region>:<account>:log-group:<name>`, with no `:*` after the name. The kind is gone and `link.Core()` has 16 kinds. |
| `SG-0123abcd`, `I-0123456789ABCDEF0` and `Vol-…` read as the lower-case identifier. | AWS writes its identifiers in lower case, and the controller of a load balancer reads `SG-0123abcd` as a name, so `aws.vpc.id`, `aws.ec2.instance`, `aws.ebs.volume`, `aws.efs.filesystem` and `aws.efs.accesspoint` refuse a value with a capital in it. The field counts it as a value its kind refuses. |
| The provider ID of a node, the in-tree identifier of a volume, the handle of a volume of the EFS CSI driver and the `dualstack.` alias of Route 53 were values no kind accepted. | `aws.ec2.instance` and `aws.ebs.volume` read `aws:///<zone>/<id>` and `aws://<zone>/<id>`. `aws.efs.filesystem` reads the handle of a volume of the CSI driver of EFS, and `aws.efs.accesspoint` the handle that names an access point. `aws.elb.dns` reads `dualstack.<name>` as `<name>`. |
