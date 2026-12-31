// The lists that may be drawn over several connections: those whose records were proven against every object of their fixtures, each by its type. The member `records` stays private until more are: a plugin that sends it for another type is not asked.

export const PROVEN: ReadonlySet<string> = new Set([
  'type:kubernetes/k8s:/namespaces',
  'type:kubernetes/k8s:/nodes',
  'type:kubernetes/k8s:/pods',
  'type:kubernetes/k8s:/services',
  'type:kubernetes/k8s:apps/daemonsets',
  'type:kubernetes/k8s:apps/deployments',
  'type:kubernetes/k8s:apps/statefulsets',
  'type:kubernetes/k8s:batch/cronjobs',
  'type:kubernetes/k8s:batch/jobs',
  'type:kubernetes/k8s:networking.k8s.io/ingresses',
]);
