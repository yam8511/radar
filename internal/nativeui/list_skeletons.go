package nativeui

import (
	"fmt"
	"strings"
)

// skeletons are the manifests a new object starts from, by kind. They are the
// ones the web UI offers.
var skeletons = map[string]string{
	"Pod": `apiVersion: v1
kind: Pod
metadata:
  name: my-pod
  namespace: default
spec:
  containers:
    - name: app
      image: nginx:latest
      ports:
        - containerPort: 80
`,
	"Deployment": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: my-deployment
  namespace: default
spec:
  replicas: 1
  selector:
    matchLabels:
      app: my-deployment
  template:
    metadata:
      labels:
        app: my-deployment
    spec:
      containers:
        - name: app
          image: nginx:latest
          ports:
            - containerPort: 80
`,
	"Service": `apiVersion: v1
kind: Service
metadata:
  name: my-service
  namespace: default
spec:
  selector:
    app: my-app
  ports:
    - port: 80
      targetPort: 80
  type: ClusterIP
`,
	"EndpointSlice": `apiVersion: discovery.k8s.io/v1
kind: EndpointSlice
metadata:
  name: my-service-1
  namespace: default
  labels:
    kubernetes.io/service-name: my-service
addressType: IPv4
ports:
  - name: http
    protocol: TCP
    port: 80
endpoints:
  - addresses:
      - 10.0.0.10
    conditions:
      ready: true
      serving: true
`,
	"ConfigMap": `apiVersion: v1
kind: ConfigMap
metadata:
  name: my-configmap
  namespace: default
data:
  key: value
`,
	"Secret": `apiVersion: v1
kind: Secret
metadata:
  name: my-secret
  namespace: default
type: Opaque
stringData:
  key: value
`,
	"Namespace": `apiVersion: v1
kind: Namespace
metadata:
  name: my-namespace
`,
	"Job": `apiVersion: batch/v1
kind: Job
metadata:
  name: my-job
  namespace: default
spec:
  template:
    spec:
      containers:
        - name: job
          image: busybox:latest
          command: ["echo", "hello"]
      restartPolicy: Never
  backoffLimit: 3
`,
	"CronJob": `apiVersion: batch/v1
kind: CronJob
metadata:
  name: my-cronjob
  namespace: default
spec:
  schedule: "*/5 * * * *"
  jobTemplate:
    spec:
      template:
        spec:
          containers:
            - name: job
              image: busybox:latest
              command: ["echo", "hello"]
          restartPolicy: Never
`,
	"Ingress": `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: my-ingress
  namespace: default
spec:
  rules:
    - host: example.com
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service:
                name: my-service
                port:
                  number: 80
`,
	"PersistentVolumeClaim": `apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: my-pvc
  namespace: default
spec:
  accessModes:
    - ReadWriteOnce
  resources:
    requests:
      storage: 1Gi
`,
	"ServiceAccount": `apiVersion: v1
kind: ServiceAccount
metadata:
  name: my-service-account
  namespace: default
`,
	"StatefulSet": `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: my-statefulset
  namespace: default
spec:
  replicas: 1
  selector:
    matchLabels:
      app: my-statefulset
  serviceName: my-statefulset
  template:
    metadata:
      labels:
        app: my-statefulset
    spec:
      containers:
        - name: app
          image: nginx:latest
          ports:
            - containerPort: 80
`,
	"DaemonSet": `apiVersion: apps/v1
kind: DaemonSet
metadata:
  name: my-daemonset
  namespace: default
spec:
  selector:
    matchLabels:
      app: my-daemonset
  template:
    metadata:
      labels:
        app: my-daemonset
    spec:
      containers:
        - name: app
          image: nginx:latest
`,
}

// groupSkeletons are those of kinds whose name another group has too.
var groupSkeletons = map[string]string{
	"postgresql.cnpg.io/Cluster": `apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: my-cluster
  namespace: default
spec:
  instances: 3
  storage:
    size: 1Gi
`,
}

func skeletonYAML(item KindItem) string {
	if s, ok := groupSkeletons[item.Group+"/"+item.Kind]; ok {
		return s
	}
	if s, ok := skeletons[item.Kind]; ok && !item.CRD {
		return s
	}
	ns := "  namespace: default\n"
	if item.Cluster {
		ns = ""
	}
	return fmt.Sprintf("apiVersion: %s\nkind: %s\nmetadata:\n  name: my-%s\n%sspec: {}\n", item.APIVersion(), item.Kind, strings.ToLower(item.Kind), ns)
}
