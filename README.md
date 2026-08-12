# sitemonitor-operator

[![Tests](https://github.com/AstonMarty13/sitemonitor-operator/actions/workflows/test.yml/badge.svg)](https://github.com/AstonMarty13/sitemonitor-operator/actions/workflows/test.yml)
[![E2E](https://github.com/AstonMarty13/sitemonitor-operator/actions/workflows/test-e2e.yml/badge.svg)](https://github.com/AstonMarty13/sitemonitor-operator/actions/workflows/test-e2e.yml)
[![Lint](https://github.com/AstonMarty13/sitemonitor-operator/actions/workflows/lint.yml/badge.svg)](https://github.com/AstonMarty13/sitemonitor-operator/actions/workflows/lint.yml)

A Kubernetes operator that turns a list of URLs into a running uptime dashboard.

Declare what you want watched:

```yaml
apiVersion: monitoring.astonmarty13.dev/v1alpha1
kind: SiteMonitor
metadata:
  name: production
spec:
  sites:
    - https://example.com
    - https://github.com
  interval: 30s
```

The operator reconciles a ConfigMap, a Deployment running
[gocheck](https://github.com/AstonMarty13/gocheck) and a Service in front of it:

```console
$ kubectl get sm
NAME                 SITES   READY   AVAILABLE   AGE
sitemonitor-sample   4       1       True        16s

$ kubectl get all -l app.kubernetes.io/instance=sitemonitor-sample
NAME                                     READY   STATUS    RESTARTS   AGE
pod/sitemonitor-sample-8cc577676-jxmpp   1/1     Running   0          16s

NAME                         TYPE        CLUSTER-IP    PORT(S)    AGE
service/sitemonitor-sample   ClusterIP   10.96.16.83   8080/TCP   16s

NAME                                 READY   UP-TO-DATE   AVAILABLE   AGE
deployment.apps/sitemonitor-sample   1/1     1            1           16s
```

Deleting the `SiteMonitor` removes all three — they carry its owner reference.

## Quickstart

Needs [kind](https://kind.sigs.k8s.io/) and Docker.

```sh
kind create cluster --name sitemonitor
make install                                  # install the CRD
make deploy IMG=ghcr.io/astonmarty13/sitemonitor-operator:latest
kubectl apply -f config/samples/monitoring_v1alpha1_sitemonitor.yaml
```

Watch it converge, then open the dashboard:

```sh
kubectl get sm -w
kubectl port-forward svc/sitemonitor-sample 8080:8080
open http://localhost:8080
```

To run the operator from source against the cluster instead:

```sh
make install
make run
```

## API

### `spec`

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `sites` | `[]string` | *required* | URLs to poll. 1–200 entries, each matching `^https?://`. |
| `interval` | duration | `30s` | Delay between two checks of the same site. |
| `timeout` | duration | `5s` | Per-request HTTP timeout. Keep it below `interval`. |
| `replicas` | int32 | `1` | Dashboard pods to run (0–10). |
| `image` | string | `ghcr.io/astonmarty13/gocheck:latest` | gocheck image to deploy. |
| `resources` | ResourceRequirements | — | Compute resources for the dashboard container. |

### `status`

| Field | Description |
| --- | --- |
| `conditions` | `Available`, `Progressing`, `Degraded` |
| `observedSites` | Number of URLs written to the dashboard config |
| `readyReplicas` | Ready dashboard pods, copied from the Deployment |
| `observedGeneration` | The `metadata.generation` this status was computed from |

Validation lives in the CRD's OpenAPI schema rather than in Go, so the API
server rejects bad input before the controller ever sees it:

```console
$ kubectl apply -f - <<'EOF'
apiVersion: monitoring.astonmarty13.dev/v1alpha1
kind: SiteMonitor
metadata: {name: bad}
spec: {sites: ["ftp://example.com"]}
EOF
The SiteMonitor "bad" is invalid: spec.sites[0]: Invalid value: "ftp://example.com":
spec.sites[0] in body should match '^https?://'
```

## How it works

The controller owns three resources and reconciles them towards the spec:

```
SiteMonitor
├── ConfigMap   sites.txt rendered from .spec.sites
├── Deployment  gocheck, mounting the ConfigMap read-only
└── Service     ClusterIP :8080 → dashboard
```

`Owns()` on all three means a change to any of them re-triggers reconciliation,
so drift is corrected immediately rather than at the next resync.

### Design notes

**A config hash on the pod template.** gocheck reads `sites.txt` once at
startup. Updating the ConfigMap alone would leave running pods serving the old
list indefinitely — the file changes on disk, but nothing re-reads it. The
controller hashes the rendered content into a pod-template annotation, so
changing `.spec.sites` changes the pod spec and rolls the Deployment. This is
the mechanism that makes a spec edit actually take effect.

**The Deployment selector is written only on create.** `spec.selector` is
immutable; setting it on every reconcile would fail against existing objects.

**`Snapshot`-style status.** `readyReplicas` is read back from the Deployment
after writing it, so status reports observed reality rather than intent.

**Idempotency is a tested property, not an aspiration.** The suite asserts that
a second reconcile does not bump the Deployment's `resourceVersion`. A
controller that writes on every pass triggers its own watch events and hot-loops
in a real cluster.

## Development

```sh
make test          # envtest integration suite
make test-e2e      # spins up a kind cluster, deploys, exercises a real CR
make lint
make manifests generate   # regenerate CRDs, RBAC and deepcopy after API changes
```

`make test` runs against a real API server via
[envtest](https://book.kubebuilder.io/reference/envtest.html), so CRD defaulting
and validation are covered rather than mocked.

The e2e suite creates its own throwaway kind cluster, deploys the operator,
applies a CR, curls the dashboard from inside the cluster, and verifies garbage
collection on delete.

## Related

- [gocheck](https://github.com/AstonMarty13/gocheck) — the uptime monitor this operator deploys
- [gostruct](https://github.com/AstonMarty13/gostruct) — Go project scaffolding CLI

## License

Apache 2.0
