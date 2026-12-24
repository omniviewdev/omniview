package resource

import (
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The fixture below is shaped like the Kubernetes plugin's relationship table (omniview-plugin-kubernetes, resourcers/relationships.go): `k8s:<group>/<plural>` types, namespace scope taken from
// metadata.namespace, ownership declared by the child with EdgeIncoming and a gjson query, and "resolve-only" rows that carry no Extractor. Rows are copied for the types the tests need; row numbers
// in comments refer to that table. The tests of the extraction read the bodies of its cluster through the compiled paths of these rows, and hold them to what gjson reads of the same body.

const (
	k8sPods         = "k8s:/pods"
	k8sNodes        = "k8s:/nodes"
	k8sConfigMaps   = "k8s:/configmaps"
	k8sReplicaSets  = "k8s:apps/replicasets"
	k8sDeployments  = "k8s:apps/deployments"
	k8sDaemonSets   = "k8s:apps/daemonsets"
	k8sStatefulSets = "k8s:apps/statefulsets"
	k8sJobs         = "k8s:batch/jobs"
	k8sHPAs         = "k8s:autoscaling/horizontalpodautoscalers"
	k8sNamespace    = "default"
)

func k8sNamespaceScope() []resourcev2.ScopeExtractor {
	return []resourcev2.ScopeExtractor{{Dimension: "namespace", FieldPath: "metadata.namespace"}}
}

// k8sOwnedBy is the child-declared ownership row (rows 1-4 and 13).
func k8sOwnedBy(target, kind string) resourcev2.RelationshipDescriptor {
	return resourcev2.RelationshipDescriptor{
		Type: resourcev2.RelOwns, TargetType: target, ScopeExtractors: k8sNamespaceScope(),
		Label: "owned by", Direction: resourcev2.EdgeIncoming,
		Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: `metadata.ownerReferences.#(kind=="` + kind + `").name`},
	}
}

// k8sResolveOnly is a parent-declared row without an Extractor (rows 15, 18 and 21).
func k8sResolveOnly(relationship resourcev2.RelationshipType, target, label, inverse string) resourcev2.RelationshipDescriptor {
	return resourcev2.RelationshipDescriptor{
		Type: relationship, TargetType: target, ScopeExtractors: k8sNamespaceScope(),
		Label: label, InverseLabel: inverse, Cardinality: "one-to-many",
	}
}

func k8sFixtureRelationships(typ string) []resourcev2.RelationshipDescriptor {
	switch typ {
	case k8sPods:
		return []resourcev2.RelationshipDescriptor{
			k8sOwnedBy(k8sReplicaSets, "ReplicaSet"),
			k8sOwnedBy(k8sDaemonSets, "DaemonSet"),
			k8sOwnedBy(k8sStatefulSets, "StatefulSet"),
			k8sOwnedBy(k8sJobs, "Job"),
			{
				Type: resourcev2.RelRunsOn, TargetType: k8sNodes, Label: "runs on", TargetScope: []resourcev2.ScopeEntry{},
				Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: "spec.nodeName"},
			},
		}
	case k8sNodes:
		// Row 12: resolve-only, the inverse presentation of the Pod's runs_on row.
		return []resourcev2.RelationshipDescriptor{{Type: resourcev2.RelRunsOn, TargetType: k8sPods, Label: "runs", InverseLabel: "runs on", Cardinality: "one-to-many"}}
	case k8sReplicaSets:
		return []resourcev2.RelationshipDescriptor{k8sOwnedBy(k8sDeployments, "Deployment")}
	case k8sDeployments:
		return []resourcev2.RelationshipDescriptor{
			// Row 15: resolve-only, and no extractor-backed row declares `manages`.
			k8sResolveOnly(resourcev2.RelManages, k8sReplicaSets, "manages", "managed by"),
			{
				Type: resourcev2.RelUses, TargetType: k8sConfigMaps, ScopeExtractors: k8sNamespaceScope(), Label: "uses",
				Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: "spec.template.spec.volumes.#.configMap.name"},
			},
		}
	case k8sDaemonSets, k8sStatefulSets:
		// Rows 18 and 21: resolve-only, the inverse presentation of the Pod's owner rows.
		return []resourcev2.RelationshipDescriptor{k8sResolveOnly(resourcev2.RelOwns, k8sPods, "owns", "owned by")}
	case k8sHPAs:
		// Rows 30 and 31: resolve-only, the HPA resourcer reads scaleTargetRef.kind at runtime.
		return []resourcev2.RelationshipDescriptor{
			{Type: resourcev2.RelManages, TargetType: k8sDeployments, ScopeExtractors: k8sNamespaceScope(), Label: "manages"},
			{Type: resourcev2.RelManages, TargetType: k8sStatefulSets, ScopeExtractors: k8sNamespaceScope(), Label: "manages"},
		}
	}
	return nil
}

type k8sObject struct {
	name string
	body map[string]any
}

func k8sNamespacedObject(name string, owner, spec map[string]any) k8sObject {
	metadata := map[string]any{"name": name, "namespace": k8sNamespace}
	if owner != nil {
		metadata["ownerReferences"] = []any{owner}
	}
	body := map[string]any{"metadata": metadata}
	if spec != nil {
		body["spec"] = spec
	}
	return k8sObject{name: name, body: body}
}

func k8sOwnerReference(kind, name string) map[string]any {
	return map[string]any{"kind": kind, "name": name}
}

func k8sFixtureCluster() map[string][]k8sObject {
	onNode := map[string]any{"nodeName": "node-1"}
	return map[string][]k8sObject{
		k8sNodes:        {{name: "node-1", body: map[string]any{"metadata": map[string]any{"name": "node-1"}}}},
		k8sPods:         {k8sNamespacedObject("agent-x1", k8sOwnerReference("DaemonSet", "agent"), onNode), k8sNamespacedObject("db-0", k8sOwnerReference("StatefulSet", "db"), onNode)},
		k8sDaemonSets:   {k8sNamespacedObject("agent", nil, nil)},
		k8sStatefulSets: {k8sNamespacedObject("db", nil, nil)},
		k8sReplicaSets:  {k8sNamespacedObject("web-5d", k8sOwnerReference("Deployment", "web"), nil)},
		k8sDeployments: {k8sNamespacedObject("web", nil, map[string]any{"template": map[string]any{"spec": map[string]any{
			"volumes": []any{map[string]any{"configMap": map[string]any{"name": "web-config"}}},
		}}})},
		k8sHPAs: {k8sNamespacedObject("web", nil, nil)},
	}
}
