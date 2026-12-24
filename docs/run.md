# Run

## Image

`ghcr.io/kgh852/chat`, linux/amd64 and linux/arm64, pushed as `X.Y.Z` and `X.Y` when a
`vX.Y.Z` tag is pushed. The GHCR package starts private: make it public or give the cluster a
pull secret.

## Host key

```sh
docker run --rm ghcr.io/kgh852/chat:X.Y keygen
```

Store the printed value in Vault once and back it up. A new key makes every returning user see
`REMOTE HOST IDENTIFICATION HAS CHANGED`.

## Pod

These settings are the least the app needs. Names in angle brackets belong to lab.

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: chat
  labels:
    pod-security.kubernetes.io/enforce: restricted
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: chat
  namespace: chat
automountServiceAccountToken: false
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: chat
  namespace: chat
spec:
  replicas: 1
  strategy:
    rollingUpdate: {maxSurge: 1, maxUnavailable: 0}
  selector:
    matchLabels: {app: chat}
  template:
    metadata:
      labels: {app: chat}
    spec:
      serviceAccountName: chat
      automountServiceAccountToken: false
      enableServiceLinks: false
      terminationGracePeriodSeconds: 30
      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        seccompProfile: {type: RuntimeDefault}
      containers:
        - name: chat
          image: ghcr.io/kgh852/chat:<version>
          envFrom:
            - secretRef: {name: chat}
          env:
            - {name: GOMEMLIMIT, value: 410MiB}
          ports:
            - {name: ssh, containerPort: 2222}
            - {name: ops, containerPort: 9090}
          startupProbe:
            httpGet: {path: /healthz, port: ops}
            periodSeconds: 2
            failureThreshold: 60
          livenessProbe:
            httpGet: {path: /healthz, port: ops}
          readinessProbe:
            httpGet: {path: /readyz, port: ops}
            periodSeconds: 3
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: {drop: [ALL]}
          resources:
            requests: {cpu: 50m, memory: 128Mi}
            limits: {memory: 512Mi, ephemeral-storage: 64Mi}
---
apiVersion: v1
kind: Service
metadata:
  name: chat
  namespace: chat
spec:
  type: LoadBalancer
  externalTrafficPolicy: Local
  selector: {app: chat}
  ports:
    - {name: ssh, port: 2222, targetPort: ssh}
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: chat
  namespace: chat
spec:
  podSelector:
    matchLabels: {app: chat}
  policyTypes: [Ingress, Egress]
  ingress:
    - ports: [{port: ssh}]
    - from:
        - namespaceSelector:
            matchLabels: {kubernetes.io/metadata.name: <monitoring namespace>}
      ports: [{port: ops}]
  egress:
    - to:
        - namespaceSelector:
            matchLabels: {kubernetes.io/metadata.name: <postgres namespace>}
      ports: [{port: 5432}]
    - to:
        - namespaceSelector:
            matchLabels: {kubernetes.io/metadata.name: kube-system}
          podSelector:
            matchLabels: {k8s-app: kube-dns}
      ports: [{port: 53, protocol: UDP}, {port: 53, protocol: TCP}]
```

- No CPU limit: drawing screens is bursty, and throttling shows up as typing lag.
- Metrics need a second, cluster-internal Service or a `PodMonitor`. Do not add the ops port to
  the public Service.
- `GOGC=30` is set in the image. `GOMEMLIMIT` is 80% of the memory limit; change both together.
- The Postgres role owns the `chat` database and nothing else. Use the direct read-write
  Service, not a transaction-mode pooler. Each pod uses 6 connections, one of them only for `/readyz`.

## After the first deploy

1. Connect from two networks, then look at `chat_connections_total{result="limited"}`. If one
   network's connections count against the other, the client address is being rewritten and
   `externalTrafficPolicy: Local` is not in effect.
2. `kubectl exec` into the pod must fail, because the image has no shell.
3. Restart the pod and reconnect. There must be no host key warning.

## Startup and shutdown

Startup waits up to 30 s for Postgres and applies migrations under a lock. On `SIGTERM`:
`/readyz` fails, new connections are still accepted for `CHAT_SHUTDOWN_DRAIN_DELAY`, users see a
restart notice, and sessions get 10 s to end. Every deploy disconnects everyone.

Going from v0.1.2 or older to v0.1.3 keeps every message. People who wrote in a room become its
members, and whoever made it owns it; `lobby` goes to its first writer. The owner gets a code with
`/invite`. Rooms nobody wrote in are deleted. While old pods are still running during that one
rollout, their users can still read every room.

If Postgres goes away while running, open sessions stay and show an error on send; new
connections stop because `/readyz` fails.

## Release

```sh
git switch main && git pull
git tag vX.Y.Z && git push origin vX.Y.Z
```

CI refuses to publish a tag whose commit is not on `main`.

## Load

Current limit: 70 sessions per pod, measured with 512 MiB and `GOGC=30`. The attempts that led
there are kept below.

### First criteria

Written before measuring. One server process, Postgres in a container, clients over real SSH.

| Condition | Pass |
|---|---|
| Sessions | 200, the per-pod limit |
| Messages | 10 per second for 40 s, all in one room |
| Delivery, from enter to another user's screen | p99 under 500 ms |
| Lost messages | 0 |
| Server memory (RSS) | under 256 MiB |

Two runs, both must pass. A miss is recorded as a miss.

### First criteria: missed

2026-12-24, linux/amd64 container on a desktop PC, 200 sessions of 120x40:

| Run | Lost | p50 | p99 | Peak RSS |
|---|---|---|---|---|
| 1, as built | 0 | 60 ms | 511 ms | 638 MiB |
| 2, as built | 0 | 33 ms | 249 ms | 631 MiB |
| 3, `GOGC=50`, less redrawing work | 0 | 30 ms | 209 ms | 511 MiB |
| 4, same | 0 | 23 ms | 79 ms | 511 MiB |
| 5, same | 0 | 23 ms | 177 ms | 494 MiB |

Memory missed every time. Live heap was 267 MiB, 197 MiB of it the two screen buffers that
Bubble Tea keeps per session. That is about 1.3 MiB per session of this size and cannot be
tuned away.

## Second criteria, for a lower limit

Written before measuring. The per-pod limit drops to 100 sessions and the largest terminal to
200x60. `GOGC=50`, `GOMEMLIMIT=410MiB`, otherwise the same load.

| Condition | 120x40 terminals | 200x60 terminals |
|---|---|---|
| Delivery p99 | under 500 ms | under 500 ms |
| Lost messages | 0 | 0 |
| Server memory (RSS) | under 256 MiB | under 512 MiB, the pod limit |

Two runs each, all must pass.

### First attempt: missed

2026-12-24, same PC, 100 sessions, no message lost in any run:

| Run | Terminal | p50 | p99 | Peak RSS | Result |
|---|---|---|---|---|---|
| 1 | 120x40 | 15 ms | 70 ms | 253 MiB | pass |
| 2 | 200x60 | 32 ms | 143 ms | 413 MiB | pass |
| 3 | 120x40 | 15 ms | 58 ms | 253 MiB | pass |
| 4 | 200x60 | 99 ms | 1223 ms | 417 MiB | missed p99 |

Lint, tests and a code review were running on the same PC during the later runs. Whether that
caused run 4 is not proven, so the set counts as missed and is repeated on an idle PC.

### Second attempt: missed

2026-12-24, idle PC, after the input and session changes from the review, `GOGC=50`, no message
lost:

| Run | Terminal | p50 | p99 | Peak RSS | Result |
|---|---|---|---|---|---|
| 1 | 120x40 | 14 ms | 51 ms | 265 MiB | missed memory |
| 2 | 200x60 | 32 ms | 158 ms | 412 MiB | pass |
| 3 | 120x40 | 14 ms | 54 ms | 259 MiB | missed memory |
| 4 | 200x60 | 36 ms | 164 ms | 411 MiB | pass |
| 5, with a heap profile | 120x40 | 14 ms | 63 ms | 258 MiB | missed memory |

Live heap was 138 MiB, 104 MiB of it screen buffers. The rest of the peak is garbage waiting for
collection, and delivery time has room, so the next attempt collects earlier: `GOGC=30`. The
criteria stay the same.

### Third attempt: missed

2026-12-24, idle PC, `GOGC=30`, no message lost:

| Run | Terminal | p50 | p99 | Peak RSS | Result |
|---|---|---|---|---|---|
| 1 | 120x40 | 14 ms | 53 ms | 227 MiB | pass |
| 2 | 200x60 | 235 ms | 1356 ms | 425 MiB | missed p99 |
| 3 | 120x40 | 15 ms | 61 ms | 224 MiB | pass |
| 4 | 200x60 | 52 ms | 470 ms | 411 MiB | pass |
| 5, `GOMEMLIMIT=off` | 200x60 | 30 ms | 132 ms | 532 MiB | missed memory |

At `GOMEMLIMIT` the collector runs without pause: background marking took 16% of the CPU in run 4
and 6% in run 5. 100 of the largest terminals need more than the pod has.

## Third criteria, for 70 sessions

Written before measuring. Scaling run 5 by session count gives about 378 MiB for 70 sessions,
below `GOMEMLIMIT=410MiB`. The per-pod limit drops to 70. `GOGC=30`, the same message load, the
same conditions as the second criteria, two runs each, all must pass.

### Result: passed

2026-12-24, idle PC, 8000 deliveries observed per run, none lost:

| Run | Terminal | p50 | p99 | Peak RSS |
|---|---|---|---|---|
| 1 | 120x40 | 14 ms | 44 ms | 165 MiB |
| 2 | 200x60 | 24 ms | 83 ms | 372 MiB |
| 3 | 120x40 | 14 ms | 45 ms | 165 MiB |
| 4 | 200x60 | 24 ms | 80 ms | 370 MiB |

Measured on a desktop PC, not on the k3s node. Delivery times there will differ; memory should
be close.

### Private rooms, v0.1.3: passed

2026-12-24, same PC and criteria, all 70 sessions in one room. That is more than the 50 members a
real room can have. 8000 deliveries observed per run, none lost:

| Run | Terminal | p50 | p99 | Peak RSS |
|---|---|---|---|---|
| 1 | 120x40 | 24 ms | 82 ms | 172 MiB |
| 2 | 200x60 | 40 ms | 181 ms | 376 MiB |
| 3 | 120x40 | 23 ms | 76 ms | 170 MiB |
| 4 | 200x60 | 41 ms | 162 ms | 379 MiB |

Slower than before. Each message now also reads the member list, but the cause was not measured
separately.

To repeat, set `CHAT_TEST_DATABASE_URL` and run
`GOGC=30 GOMEMLIMIT=410MiB CHAT_LOAD=normal go test ./cmd/chat -run TestLoad -v` on Linux, then
again with `CHAT_LOAD=largest`.
