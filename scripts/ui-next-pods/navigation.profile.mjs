// The objects of the navigation check's large cluster (navigation.cluster.sh), as lists for `kubectl apply`: `node navigation.profile.mjs first|objects|status`. Each is as large as one of a working cluster, since what a list costs is
// the bytes of its whole objects: a Pod is about 3 kB, and a Node carries the 45 images it has pulled.
import { fileURLToPath } from 'node:url';

export const PROFILE = { pods: 300, nodes: 60, types: 60, namespaces: 12 };
const REPLICAS = 8;
const AT = '2026-12-01T08:00:00Z';

const range = (count) => Array.from({ length: count }, (_, index) => index);
const pad = (value, width) => String(value).padStart(width, '0');
const hex = (value, width) => value.toString(16).padStart(width, '0');
const namespaceOf = (service) => `team-${pad(service % PROFILE.namespaces, 2)}`;
const nodeName = (index) => `ip-10-0-0-${String(index)}.ec2.internal`;
const serviceName = (index) => `service-${pad(index, 3)}`;
const services = range(Math.ceil(PROFILE.pods / REPLICAS));
const image = (name) => `registry.example.com/shop/${name}:v2.14.3`;
const container = (name) => ({
  name: 'api',
  image: image(name),
  ports: [{ name: 'http', containerPort: 8080 }],
  env: [
    { name: 'LOG_LEVEL', value: 'info' },
    { name: 'DATABASE_URL', valueFrom: { secretKeyRef: { name: `${name}-secret`, key: 'url' } } },
    { name: 'POD_NAME', valueFrom: { fieldRef: { fieldPath: 'metadata.name' } } },
  ],
  resources: { limits: { cpu: '1', memory: '512Mi' }, requests: { cpu: '250m', memory: '256Mi' } },
  livenessProbe: { httpGet: { path: '/healthz', port: 'http' } },
  readinessProbe: { httpGet: { path: '/readyz', port: 'http' } },
});
const workload = (name) => ({
  replicas: REPLICAS,
  selector: { matchLabels: { app: name } },
  template: { metadata: { labels: { app: name } }, spec: { containers: [container(name)] } },
});
const condition = (type, status, reason) => ({
  type,
  status,
  reason,
  message: `the kubelet reports ${type}`,
  lastHeartbeatTime: AT,
  lastTransitionTime: AT,
});

const node = (index) => ({
  apiVersion: 'v1',
  kind: 'Node',
  metadata: {
    name: nodeName(index),
    labels: {
      'kubernetes.io/hostname': nodeName(index),
      'kubernetes.io/arch': 'amd64',
      'kubernetes.io/os': 'linux',
      'node.kubernetes.io/instance-type': 'm6i.2xlarge',
      'topology.kubernetes.io/zone': `us-east-1${'abc'[index % 3]}`,
    },
  },
  spec: { providerID: `aws:///us-east-1a/i-${hex(index, 17)}` },
  status: {
    capacity: { cpu: '8', memory: '32Gi', pods: '58', 'ephemeral-storage': '100Gi' },
    allocatable: { cpu: '7910m', memory: '31Gi', pods: '58', 'ephemeral-storage': '95Gi' },
    conditions: [
      ...['MemoryPressure', 'DiskPressure', 'PIDPressure'].map((type) =>
        condition(type, 'False', 'KubeletHasRoom'),
      ),
      condition('Ready', 'True', 'KubeletReady'),
    ],
    addresses: [
      { type: 'InternalIP', address: `10.0.0.${String(index)}` },
      { type: 'Hostname', address: nodeName(index) },
    ],
    nodeInfo: {
      machineID: hex(index, 32),
      systemUUID: hex(index, 32),
      bootID: hex(index, 32),
      kernelVersion: '6.1.0',
      osImage: 'Linux',
      containerRuntimeVersion: 'containerd://2.0.0',
      kubeletVersion: 'v1.34.1',
      kubeProxyVersion: '',
      operatingSystem: 'linux',
      architecture: 'amd64',
    },
    images: range(45).map((which) => ({
      names: [
        `registry.example.com/platform/image-${String(which)}@sha256:${hex(which, 64)}`,
        `registry.example.com/platform/image-${String(which)}:v1.${String(which)}.0`,
      ],
      sizeBytes: 100_000_000 + which,
    })),
  },
});

const pod = (index) => {
  const service = Math.floor(index / REPLICAS);
  const name = serviceName(service);
  const ready = ['Initialized', 'Ready', 'ContainersReady', 'PodScheduled'].map((type) => ({
    type,
    status: 'True',
    lastTransitionTime: AT,
  }));
  return {
    apiVersion: 'v1',
    kind: 'Pod',
    metadata: {
      name: `${name}-7d9c5b6f8-${pad(index, 5)}`,
      namespace: namespaceOf(service),
      labels: { app: name, 'pod-template-hash': '7d9c5b6f8', 'app.kubernetes.io/part-of': 'shop' },
      annotations: { 'prometheus.io/scrape': 'true', 'prometheus.io/port': '9090' },
      ownerReferences: [
        {
          apiVersion: 'apps/v1',
          kind: 'ReplicaSet',
          name: `${name}-7d9c5b6f8`,
          uid: `11111111-0000-4000-8000-${pad(service, 12)}`,
          controller: true,
        },
      ],
    },
    spec: { nodeName: nodeName(index % PROFILE.nodes), containers: [container(name)] },
    status: {
      phase: 'Running',
      conditions: ready,
      hostIP: '10.0.0.1',
      podIP: `10.1.${String(Math.floor(index / 250))}.${String(index % 250)}`,
      startTime: AT,
      qosClass: 'Burstable',
      containerStatuses: [
        {
          name: 'api',
          state: { running: { startedAt: AT } },
          lastState: {},
          ready: true,
          started: true,
          restartCount: 0,
          image: image(name),
          imageID: `registry.example.com/shop/${name}@sha256:${hex(index, 64)}`,
          containerID: `containerd://${hex(index, 64)}`,
        },
      ],
    },
  };
};

const ofService = (index) => {
  const name = serviceName(index);
  const at = (named, labels) => ({
    name: named,
    namespace: namespaceOf(index),
    ...(labels ? { labels: { app: name } } : {}),
  });
  const counts = {
    replicas: REPLICAS,
    readyReplicas: REPLICAS,
    availableReplicas: REPLICAS,
    observedGeneration: 1,
  };
  const available = {
    type: 'Available',
    status: 'True',
    reason: 'MinimumReplicasAvailable',
    message: 'the Deployment is available',
    lastUpdateTime: AT,
    lastTransitionTime: AT,
  };
  return [
    {
      apiVersion: 'apps/v1',
      kind: 'Deployment',
      metadata: at(name, true),
      spec: workload(name),
      status: { ...counts, updatedReplicas: REPLICAS, conditions: [available] },
    },
    {
      apiVersion: 'apps/v1',
      kind: 'ReplicaSet',
      metadata: at(`${name}-7d9c5b6f8`, true),
      spec: workload(name),
      status: counts,
    },
    {
      apiVersion: 'v1',
      kind: 'Service',
      metadata: at(name),
      spec: { selector: { app: name }, ports: [{ port: 80, targetPort: 8080 }] },
    },
    {
      apiVersion: 'v1',
      kind: 'Secret',
      metadata: at(`${name}-secret`),
      stringData: { url: 'example' },
    },
    ...range(4).map((which) => ({
      apiVersion: 'v1',
      kind: 'ConfigMap',
      metadata: at(`${name}-config-${String(which)}`),
      data: { 'app.yaml': 'key: value\n'.repeat(60) },
    })),
  ];
};

const type = (index) => {
  const group = `navigation${String(index % 12)}.example.com`;
  const plural = `widget${String(index)}s`;
  const schema = {
    openAPIV3Schema: {
      type: 'object',
      properties: { spec: { type: 'object', 'x-kubernetes-preserve-unknown-fields': true } },
    },
  };
  return {
    apiVersion: 'apiextensions.k8s.io/v1',
    kind: 'CustomResourceDefinition',
    metadata: { name: `${plural}.${group}` },
    spec: {
      group,
      scope: 'Namespaced',
      names: { plural, singular: `widget${String(index)}`, kind: `Widget${String(index)}` },
      versions: [{ name: 'v1', served: true, storage: true, schema }],
    },
  };
};

/** What the cluster needs before the rest: the Namespaces and the custom resource types. */
export const first = () => [
  ...range(PROFILE.namespaces).map((index) => ({
    apiVersion: 'v1',
    kind: 'Namespace',
    metadata: { name: `team-${pad(index, 2)}` },
  })),
  ...range(PROFILE.types).map(type),
];
/** The objects, without their status: an API server drops it from a write of the object. */
export const objects = () => all().map(({ status, ...rest }) => rest);
/** The status of the objects that have one, for a write of the `status` subresource. */
export const status = () =>
  all()
    .filter((item) => item.status !== undefined)
    .map(({ apiVersion, kind, metadata, status: said }) => ({
      apiVersion,
      kind,
      metadata: {
        name: metadata.name,
        ...(metadata.namespace ? { namespace: metadata.namespace } : {}),
      },
      status: said,
    }));

const all = () => [
  ...range(PROFILE.nodes).map(node),
  ...services.flatMap(ofService),
  ...range(PROFILE.pods).map(pod),
];

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const items = { first, objects, status }[process.argv[2]]?.();
  if (items === undefined) {
    console.error('usage: node navigation.profile.mjs first|objects|status');
    process.exit(2);
  }

  console.log(JSON.stringify({ apiVersion: 'v1', kind: 'List', items }));
}
