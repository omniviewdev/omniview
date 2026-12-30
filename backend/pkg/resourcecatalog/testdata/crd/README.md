# CRD schema corpus

Real `openAPIV3Schema` objects of Kubernetes custom resource definitions. The
catalog tests (`annotations_test.go`) normalize them under the OpenAPI 3.0
dialect, navigate them and check the annotations the catalog keeps (`default`,
`x-kubernetes-list-map-keys`, `x-kubernetes-list-type`,
`x-kubernetes-map-type`) against the budgets of `omniview.schema-policy.v1`.
Each file is wrapped under `components.schemas` by the test, so the files hold
the schema exactly as a CRD declares it.

| File | What it covers | Source | Licence |
| --- | --- | --- | --- |
| `large.json.gz` | the largest schema in the set (about 500 KB of JSON), 22 levels of JSON nesting, `x-kubernetes-int-or-string` fields, atomic and granular map types, list types, empty-string defaults | `example/prometheus-operator-crd/monitoring.coreos.com_prometheuses.yaml` at `prometheus-operator/prometheus-operator` commit `43dcc05b972bef05a893557b9576d8683a660271` | Apache-2.0 |
| `list-map-keys.json.gz` | list-map keys, atomic lists with defaults, keys nested under rules, backend references and filters | `config/crd/standard/gateway.networking.k8s.io_httproutes.yaml` at `kubernetes-sigs/gateway-api` commit `2257d94be4feec0d2037176a321522d1fac41d04` | Apache-2.0 |
| `open-objects.json.gz` | open objects (`x-kubernetes-preserve-unknown-fields`) and `x-kubernetes-int-or-string` | `manifests/crds/application-crd.yaml` at `argoproj/argo-cd` commit `2ddd68c9065d16cebb4ba58fe93c123c283d75eb` | Apache-2.0 |

- Fetched 2026-12-21 from `raw.githubusercontent.com` at the commit named above.
  Each file is the first version's `.spec.versions[0].schema.openAPIV3Schema`,
  converted from YAML to compact JSON with `yq -o=json -I0`, then `gzip -9 -n`.
  Nothing else was edited.
- Each project is licensed under the Apache License 2.0
  (`https://www.apache.org/licenses/LICENSE-2.0`). The files are unmodified
  schema data, kept for tests only; they carry the notices of their projects'
  `LICENSE` files.
- The files hold schema only. No cluster object is committed.
- Real CRDs stay under 64 levels of JSON nesting, so the depth ceiling is
  exercised by a generated chain in the test, not by a corpus file.
