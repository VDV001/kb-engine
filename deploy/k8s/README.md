# Kubernetes manifests

Both the Kustomize base and the Helm chart require a bearer token for the API,
pages and `/metrics` by default. Create a Secret named `kbengine-auth` with
key `token` in the deployment namespace before applying either one. Use a
random token of 32–4096 printable ASCII characters without spaces or a trailing newline.

```sh
token_file=$(mktemp)
openssl rand -hex 32 | tr -d '\n' > "$token_file"
kubectl create secret generic kbengine-auth --from-file=token="$token_file"
kubectl apply -k deploy/k8s/base
kubectl rollout status deployment/kbengine --timeout=180s
kubectl port-forward svc/kbengine 8080:80
```

For Helm, use the same Secret in the release namespace and install the chart.

```sh
helm upgrade --install kbengine deploy/helm/kbengine --wait
kubectl port-forward svc/kbengine 8080:80
```

From another terminal, use the saved token file for the API and query readiness
without credentials.

```sh
curl -fsS http://localhost:8080/readyz
printf 'Authorization: Bearer %s\n' "$(cat /path/to/token-file)" |
  curl -fsS -H @- http://localhost:8080/api/stats
```

The pod mounts only the `token` key read-only with mode `0440` and
`fsGroup: 65532`, so the non-root engine can read it. A missing Secret or key
prevents the pod from starting. Helm can select a different Secret with
`--set auth.existingSecret=NAME`. Use an image from engine version `0.30.0` or
later if overriding the chart's image tag for bearer mode. When moving an
existing deployment to these defaults, provision the Secret before applying the
change. After updating the Secret, restart the Deployment to activate the new
token. The engine reads it at startup.

The container serves HTTP behind the Service. Terminate HTTPS at an ingress
or trusted proxy before sending bearer credentials from outside the cluster,
and restrict access to the internal HTTP backend.

For a throwaway demo with synthetic data, use
`helm upgrade --install kbengine deploy/helm/kbengine --set auth.mode=public`.
The Kustomize equivalent for the locally built `kbengine:ci` image is
`deploy/k8s/overlays/ci-demo`. In both cases the API, pages and metrics are
public to anyone who can reach the Service.

## What is in here

```
base/                  bearer-protected deployment
overlays/ci/           bearer-protected, one replica of the locally built image
overlays/ci-demo/      public demo, one replica of the locally built image
overlays/ci-negative/  public demo with a catalog the engine cannot parse
```

| File in `base/` | Applied by default | Why |
|---|---|---|
| `configmap-catalog.yaml` | yes | a minimal invented catalog, so the pod has data to serve |
| `deployment.yaml` | yes | two replicas, both probes, non-root, read-only root filesystem |
| `service.yaml` | yes | ClusterIP on port 80 → container port 8080 |
| `ingress.yaml` | **no** | needs an ingress controller |
| `hpa.yaml` | **no** | needs metrics-server |

The two optional files are excluded from `base/kustomization.yaml` rather than deleted:
each needs a cluster component that may not be installed, and an object nobody
serves would let `kubectl apply` succeed while nothing actually works. Both files
carry the one-line change that switches them on.

## The two probes are not interchangeable

`/healthz` reports that the process answers. `/readyz` additionally parses the
catalog. They fail separately, and the cluster must react differently:

| State | `/healthz` | `/readyz` | What should happen |
|---|---|---|---|
| healthy | 200 `ok` | 200 `ready` | pod serves traffic |
| catalog malformed | 200 `ok` | 503 + decode error | pod leaves the Service, **keeps running** |
| process wedged | no answer | no answer | pod restarts |

In bearer mode, unauthenticated requests to `/readyz` receive the readiness
status with a generic body. An authenticated request can read the decode error.

Restarting a pod with a broken catalog does not help — it comes back broken. So
the broken-data case drives readiness only, which leaves the pod up and the
reason readable at the endpoint instead of hidden in a crash loop.

This table was measured against the binary, not assumed: a catalog whose
`meta.categories` is a list instead of an object produces exactly row two.

## Two descriptions, one deployment

There is also a Helm chart in `deploy/helm/kbengine`, and it describes the same
pod. Pairs like this drift silently — a probe gets fixed in one place and not the
other — so CI installs both into the same cluster and compares the objects that
actually reached it (`scripts/gates/deploy-parity.sh`). The template text differs
by design; the pod spec must not.

Which to use: the chart, if you want parameters, `helm rollback` and installation
without cloning this repository. These manifests, if you want to read exactly
what will be applied and need no tooling beyond `kubectl`.

## What CI checks, and what it does not

Run `bash deploy/test-render.sh` with Helm, kubectl and Ruby to check the rendered
bearer and public variants, the S3 init container, and ServiceMonitor credentials
locally. The render checks run without a cluster.

The `k8s` job in `.github/workflows/ci.yml` builds the image from the working
tree and checks the public Helm release and demo overlay in kind. It checks the
API response body, requires a 404 for an invented API path, and compares the
deployed pod specs. It also checks a catalog delivered through an S3-compatible
gateway, Prometheus discovery and scraping, and a failed rollout with invalid
catalog data. Finally, it enables the bearer defaults for both deployments with
a temporary Secret and checks parity, anonymous probes, rejected requests and
authenticated API and metrics responses.

Not checked by CI, and not claimed anywhere:

- **Ingress and HPA** — no controller, no metrics-server (see above).
- **Production traffic and multi-node availability.** The rollout probe below
  runs on one kind node with a synthetic catalog and a bounded request rate.
- **Multi-node scheduling, PodDisruptionBudget, network policy.** Single-node
  cluster; none of it is exercised.
- **Real cloud storage.** The S3 check uses an in-cluster gateway. For catalogs
  larger than the ConfigMap ceiling of 1 MiB, the Helm chart supports
  `catalog.source=s3`.

## Rollout under client traffic

The CI job samples `/api/stats` through the Service's NodePort before, during
and after restarting a two-replica synthetic deployment. It requires both
original Pods to be replaced. In a separate phase it recreates the Pods with
a broken readiness route and requires client-visible failures while no replica
is available. The test uses a dedicated namespace in a disposable kind cluster.

To repeat on a machine with Docker, kind and kubectl, run from the repository
root. Use a fresh cluster with the local port mapping before loading the image.

```sh
docker build -t kbengine:ci .
kind create cluster --name kbengine-rollout --config deploy/k8s/test/kind-rollout.yaml
kind load docker-image kbengine:ci --name kbengine-rollout
python3 -B deploy/k8s/test/rollout_load.py --context kind-kbengine-rollout --report rollout.json
```

The JSON report records Deployment and Pod state, phase duration, target and
achieved request rates, outcomes including timeouts and missed generator slots,
and p95 latency of successful requests. Separate windows bracket observations
of Pods being replaced and of a Service without ready endpoints. The gate
counts only requests both started and completed inside the respective window.
The client opens a new HTTP connection
for each request, aims for 5 requests per second, allows 8 concurrent requests,
uses a one-second socket timeout and requires at least 80% of the target rate.
CI gives the step eight minutes. The baseline must have zero failed requests.
The test requires successful requests both inside the replacement window and
after the rollout. Failures in either phase and their start times appear in
the report with `uninterrupted_in_sample=false`. That field describes this
sample at this load. The negative phase must produce client failures while the
Service lacks ready endpoints. Discard the test cluster after the exercise.
