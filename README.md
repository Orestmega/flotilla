# ⛵ flotilla

[![CI](https://github.com/Orestmega/flotilla/actions/workflows/ci.yml/badge.svg)](https://github.com/Orestmega/flotilla/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.26+-00ADD8?logo=go)
![License](https://img.shields.io/badge/license-MIT-blue)

**flotilla runs your programs and looks after them.** It is a small orchestrator
in the style of Kubernetes, packaged as one file. Download it, double-click it,
and the dashboard opens in your browser.

Tell flotilla what to run and how many copies you want. It starts them, restarts
crashed or unhealthy copies, rolls out new versions without downtime, rolls
back with one click, and spreads traffic and work across copies and computers.

Workloads are plain **OS processes**: a website, a bot, an API or a script. No
Docker, no YAML required, and it runs on Windows, macOS and Linux.

**Author:** [Orest Didukh](https://github.com/Orestmega)

<picture>
  <source media="(prefers-color-scheme: light)" srcset="docs/dashboard-light.jpg">
  <img src="docs/dashboard-dark.jpg" alt="The dashboard: apps, computers, usage and what needs attention">
</picture>

> 🇺🇦 Посібник користувача українською: [docs/USER_GUIDE.uk.md](docs/USER_GUIDE.uk.md)

## Getting started

1. Download the archive for your system from **[Releases](../../releases)**, then unpack it.
2. Start flotilla:
   - **Windows:** double-click `flotilla.exe`. The file is not code-signed, so Windows may show *"Windows protected your PC"*: click **More info → Run anyway**.
   - **macOS / Linux:** run `./flotilla` in a terminal. On macOS, if it is blocked as coming from an unidentified developer, run `xattr -d com.apple.quarantine flotilla` once.
3. The dashboard opens at http://127.0.0.1:7070. Create the first account (it becomes the cluster admin).
4. Click **Launch the demo app**, or **New app** to run your own program.

Building from source is a single command (requires Go 1.26+):

```bash
go build -o bin/ ./cmd/flotilla && ./bin/flotilla
```

**Updating:** stop flotilla, replace the file with the new one and start it again.
Your apps, accounts and settings stay. [CHANGELOG.md](CHANGELOG.md) says what is
new and what to know before you update.

## What you can do

| | |
|---|---|
| **One-click templates** | Static website, Python or Node.js app, Telegram bot, website from GitHub, scheduled folder backup, demo app, or any program |
| **Zero-downtime updates & rollback** | Every change is a new version rolled out instance by instance, with live progress, a history that says what changed, and a *Roll back* button that first shows what it will change |
| **Self-healing** | Crashed processes restart with back-off; failed health checks restart instances and take them out of traffic; memory limits restart runaway processes |
| **A reason for every failure** | The page of an app says why it does not run (wrong command, missing secret, crash, failed check), with its logs and the version that worked one click away |
| **Logs of a whole app** | All its instances in one live stream, a colour for each, with search, a filter for errors and warnings, terminal colours and download |
| **Live metrics & autoscaling** | CPU and memory charts for the cluster, every app, instance and computer; autoscaling adds and removes instances by load |
| **Jobs & schedules** | Run scripts once or on a cron schedule (with a human-readable description), with retries, history and logs |
| **Config & secrets** | Shared settings and secrets (encrypted on disk) as environment variables or files; persistent, temporary and host folders |
| **Routes** | An HTTP gateway routes `host/path` to apps, so several apps share one address |
| **Deploy from Git** | Point at a repository: flotilla clones, builds and runs it; *Pull latest* or auto-update rolls out new commits without downtime |
| **Notifications** | Telegram, Discord, Slack or webhook alerts when an app crashes, a computer goes offline, a job fails or a rollout finishes; the same alert repeats less and less often |
| **Projects** | Group apps, jobs and settings and switch between them |
| **Several computers** | Other machines join with one command; work is spread across them; "on every computer" apps; failover when a computer goes offline |
| **Polished dashboard** | Dark and light themes, command palette (Ctrl+K), Ukrainian and English, live updates, detail pages with events and usage |
| **YAML editor** | Colours and line numbers; a mistake is marked on its line and explained in plain words |
| **Accounts & RBAC** | User accounts, invite links, service accounts with API tokens, and Kubernetes-style roles (`view`, `edit`, `admin`, `cluster-admin` or your own) given cluster-wide or per project |
| **Cluster map** | A live picture of every computer, the instances on it with what each of them uses, and the traffic from services and routes to them; marks overloaded computers and apps that live on one computer only |
| **Audit log** | Who changed what (dashboard, CLI or API), with what changed (`replicas: 2 → 3`) and refused attempts; kept on disk, merged with events on each app's timeline |
| **Secure by default** | HTTPS out of the box (flotilla runs its own certificate authority; agents and the CLI pin it like `kubeadm join`), no open sign-up (first account only from the computer running flotilla), token-protected API and agents, localhost-only unless you pass `--remote` |

### Compared to Kubernetes

| Kubernetes | flotilla |
|---|---|
| Deployment, ReplicaSet, Pod | ✓ same model (rolling update, recreate, rollback, history) |
| DaemonSet, Job, CronJob | ✓ |
| Service, Ingress | ✓ (L4 proxy per service, HTTP gateway with host/path rules) |
| ConfigMap, Secret, volumes | ✓ (env, envFrom, file volumes; emptyDir, persistent, hostPath) |
| HorizontalPodAutoscaler, metrics-server | ✓ (CPU / memory, with downscale stabilization) |
| Liveness / readiness probes, resource requests & memory limits | ✓ |
| Namespaces | projects (labels; names stay cluster-wide) |
| RBAC: Role, RoleBinding, ServiceAccount, `kubectl auth can-i` | ✓ (`flotilla auth can-i`, `flotilla login`) |
| Audit logging | ✓ (`flotilla audit`, *Events → People's actions*) |
| kubectl | `flotilla` CLI (`get`, `apply`, `logs -f`, `rollout`, `top`, `drain`, …) |
| Dashboard, GitOps, alerting | **built in** (separate add-ons in Kubernetes) |
| One-click templates, single binary, runs on Windows | **built in** |
| Containers, HA control plane, network policies, OIDC | not (yet) |

<table>
  <tr>
    <td width="50%"><img src="docs/logs.jpg" alt="The logs of an app"><br><sub>The logs of all instances of an app in one live stream</sub></td>
    <td width="50%"><img src="docs/history.jpg" alt="The version history of an app"><br><sub>What every version has changed, and the way back</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/yaml.jpg" alt="The YAML editor"><br><sub>The YAML editor</sub></td>
    <td width="50%"><img src="docs/map.jpg" alt="The cluster map"><br><sub>The cluster map: computers, instances and traffic, live</sub></td>
  </tr>
</table>

Everything is also scriptable through the `flotilla` CLI and a REST API.

## How it works

flotilla has the same architecture as Kubernetes, scaled down to a size that one
person can still read (about 19,000 lines of Go, plus tests):

```mermaid
flowchart LR
    subgraph CP[flotilla up · control plane]
        API[API server<br/>REST + watch + auth]
        Store[(bbolt store)]
        Sched[Scheduler]
        Ctrl[Controllers<br/>deployment · daemonset · job · cronjob<br/>autoscaler · git · endpoints · gc]
        Metrics[(Metrics)]
        Gateway[HTTP gateway<br/>host/path routes]
        Notify[Notifications<br/>Telegram · Discord · webhook]
        Proxy[Service proxy<br/>L4 load balancer]
        UI[Web dashboard]
        API <--> Store
        Sched -- watch / bind --> Store
        Ctrl -- watch / reconcile --> Store
        Proxy -- watch services --> Store
        Metrics -- autoscaler --> Ctrl
        Ctrl -- events --> Notify
    end
    Browser -- HTTP + SSE --> UI
    CLI[flotilla CLI] -- HTTP + token --> API
    subgraph N1[this computer]
        A1[agent] --> P1((process))
        A1 --> P2((process))
    end
    subgraph N2[other computer · optional]
        A2[flotilla agent] --> P3((process))
    end
    A1 -- heartbeat · status --> API
    A2 -- heartbeat · status --> API
    A1 -- usage --> Metrics
    Client[visitors] -- :8080 --> Proxy -- round robin --> P1 & P3
    Client -- host / path --> Gateway --> P1
```

**What happens when you click *Create app*:**

1. The **API server** validates the `Deployment`, applies defaults and stores it.
2. The **deployment controller** hashes the pod template and creates a
   `ReplicaSet` for that version.
3. The **replica set controller** creates `Pod` objects until the desired count is reached.
4. The **scheduler** filters and scores computers (readiness, labels, CPU/memory,
   ports, spreading) and binds each pod to one.
5. The **agent** on that computer sees the pod through the watch stream. It
   allocates a port, starts the process, runs the health probes and reports status.
6. Once a pod is ready, the **endpoints controller** adds it to the service, and
   the **proxy** starts sending it connections.

Each controller is **level-triggered**. It compares the desired state with the
observed state and takes one step towards it. Watch events only wake it up
early, and a periodic resync guarantees progress, the same design that makes
Kubernetes robust.

### Rolling updates

Changing an app produces a new template hash, and therefore a new replica set.
On every pass the deployment controller scales the new replica set up while the
total stays ≤ `replicas + maxSurge`. It scales old replica sets down, unhealthy
pods first, without dropping below `replicas − maxUnavailable` ready pods. A
rollback copies an old template back, and that replica set becomes the newest
version again.

## Command line

The same binary is also the CLI. On the computer where flotilla runs, the access
token is picked up automatically:

```bash
flotilla get pods -o wide
flotilla apply -f examples/echo.yaml
flotilla rollout status deployment/echo
flotilla rollout undo deployment/echo
flotilla logs -f <pod>
flotilla logs -f deploy/echo      # all instances in one stream, new ones join in
flotilla scale deploy/echo --replicas 5
flotilla describe deploy echo
```

| Command | |
|---|---|
| `flotilla` / `flotilla up` | start the control plane and a local node, open the dashboard (`--remote` to allow other computers) |
| `flotilla server` | control plane only |
| `flotilla agent --server https://IP:7070 --token T --ca-hash sha256:…` | join a computer to a cluster (the exact command is in Settings → Computers) |
| `flotilla reset-password [--user NAME]` | forget an account's password (choose a new one in the dashboard on this computer) |
| `login`, `logout`, `auth whoami`, `auth can-i VERB RESOURCE` | sign the CLI in with your account and check your access |
| `create user NAME`, `create serviceaccount NAME`, `create invite` | add accounts (`--role`, `--project`) |
| `audit [NAME] [--user U]` | who changed what |
| `get`, `describe`, `apply`, `delete`, `scale`, `rollout`, `events`, `cordon`, `uncordon`, `drain` | kubectl-style cluster management |
| `logs POD`, `logs deploy/NAME` (or `ds/NAME`, `job/NAME`) | output of one instance, or of all instances of an app in one stream (`-f` follows, `--tail N`) |
| `top`, `trigger cronjob/NAME`, `pull deploy/NAME` | live usage, run a schedule now, deploy the newest Git commit |

## Accounts and access

Access works like Kubernetes RBAC: a **Role** lists allowed verbs on
resources, a **RoleBinding** gives a role to users or service accounts, either
for the whole cluster or inside one project (projects play the part of
namespaces).

| Built-in role | Can |
|---|---|
| `view` | see apps, jobs, computers, logs and usage; no secrets, no changes |
| `edit` | `view` + create, change and delete apps, jobs, services, routes, configs and secrets |
| `admin` | `edit` + computers, projects and notifications; sees accounts |
| `cluster-admin` | everything, including accounts, roles and the cluster token |

- There is **no open sign-up**. The first account is created on the computer
  running flotilla and becomes `cluster-admin`. Others are added by an admin or
  join through a **one-time invite link** that carries a role.
- **Service accounts** get API tokens for scripts and CI.
- `flotilla login` gives the CLI a personal token, so commands run with your
  role. A new password revokes it. On the flotilla computer itself the CLI
  still uses the cluster token.
- Custom roles are plain YAML:

```yaml
apiVersion: flotilla/v1
kind: Role
metadata: {name: deployer}
spec:
  rules:
    - resources: [deployments, pods, pods/log]
      verbs: [get, list, watch, update]
---
apiVersion: flotilla/v1
kind: RoleBinding
metadata: {name: ci-deployer}
spec:
  role: deployer
  project: shop          # leave out for the whole cluster
  subjects: [{kind: ServiceAccount, name: github-actions}]
```

As in Kubernetes, nobody can give others more rights than they have: somebody
who may invite people but only `view` apps can invite viewers, not admins.

Every change made through the API is recorded in an **audit log**
(`audit.log` in the data directory): who, what, which object, what changed
(but never the values of secrets, or of variables with names like
`DB_PASSWORD`) and whether the role allowed it. Admins
read it under *Events → People's actions*, on each app's timeline or with
`flotilla audit`.

Upgrading from a version with a single password turns it into the account
`admin` with the `cluster-admin` role.

## Manifest reference

The YAML editor in the dashboard and `flotilla apply` use this format:

```yaml
apiVersion: flotilla/v1
kind: Deployment
metadata:
  name: echo
  annotations:
    flotilla.io/change-cause: "initial release"   # shown in the version history
spec:
  replicas: 3                         # default 1
  selector: {app: echo}               # default: template labels (immutable)
  revisionHistoryLimit: 10
  strategy:
    type: RollingUpdate               # or Recreate
    rollingUpdate: {maxSurge: 1, maxUnavailable: 0}   # numbers or "25%"
  template:
    metadata:
      labels: {app: echo}             # default {app: <name>}
    spec:
      command: ["python", "app.py"]   # any executable
      args: ["--port=$(PORT)"]        # $(VAR) expands env vars, like Kubernetes
      workingDir: /srv/app
      env:
        - {name: VERSION, value: v1}
      ports:
        - name: http                  # allocated by the agent → $PORT, $FLOTILLA_PORT_HTTP
      resources:
        requests: {cpu: 250m, memory: 64Mi}   # used by the scheduler
      nodeSelector: {zone: a}
      restartPolicy: Always           # Always | OnFailure | Never
      readinessProbe:                 # gates traffic
        httpGet: {path: /healthz, port: http}
      livenessProbe:                  # restarts the process
        tcpSocket: {port: http}       # or httpGet / exec: {command: [...]}
        initialDelaySeconds: 5
---
apiVersion: flotilla/v1
kind: Service
metadata: {name: echo}
spec:
  selector: {app: echo}
  ports:
    - {name: http, port: 8080, targetPort: http}   # proxy port → pod port name
```

More kinds use the same structure:

```yaml
kind: CronJob                         # Job is the same without schedule/jobTemplate
metadata: {name: backup}
spec:
  schedule: "0 3 * * *"               # or @daily, @hourly, "@every 10m"
  concurrencyPolicy: Forbid           # Allow | Forbid | Replace
  jobTemplate:
    spec:
      backoffLimit: 2
      template:
        spec:
          command: ["python", "backup.py"]
          envFrom: [{secretRef: {name: backup-creds}}]
          volumes: [{name: archive, persistent: {}}]   # path in $FLOTILLA_VOLUME_ARCHIVE
---
kind: Secret                          # encrypted at rest; ConfigMap is the same, unencrypted
metadata: {name: backup-creds}
data: {S3_KEY: "…"}
---
kind: Autoscaler
metadata: {name: echo}
spec: {target: echo, minReplicas: 2, maxReplicas: 10, targetCPUPercent: 70}
---
kind: Ingress
metadata: {name: main}
spec:
  rules:
    - paths: [{path: /, service: web}, {path: /api, service: api, stripPrefix: true}]
    - host: blog.local
      paths: [{service: blog}]
---
kind: DaemonSet                       # one instance on every (matching) computer
metadata: {name: monitor}
spec: {template: {spec: {command: ["node-exporter"]}}}
---
kind: NotificationChannel
metadata: {name: phone}
spec: {type: telegram, telegramToken: "123:ABC", telegramChatID: "42", events: [crash, nodeDown]}
```

A pod template can also be built from Git: `source: {git: {url, branch, build: "npm ci", pollIntervalSeconds: 60}}`.

The agent sets these environment variables for every process: `PORT`,
`FLOTILLA_PORT_<NAME>`, `FLOTILLA_POD_NAME`, `FLOTILLA_NODE_NAME`,
`FLOTILLA_HOST_IP` and `PYTHONUNBUFFERED=1`.

## API

All endpoints except the public auth ones require a session cookie (the
dashboard) or `Authorization: Bearer <token>` (cluster token, service account
or personal token). Every request is checked against the caller's roles;
lists only contain objects the caller may see.

| Method | Path | |
|---|---|---|
| `GET` | `/api/v1/{resource}` | list (`?labelSelector=app=web`, `?nodeName=` for pods) |
| `POST` | `/api/v1/{resource}` | create |
| `GET` / `PUT` / `DELETE` | `/api/v1/{resource}/{name}` | read (`?format=manifest` for YAML) / replace spec / delete |
| `PUT` | `/api/v1/{resource}/{name}/status` | status updates from agents (node status = heartbeat) |
| `POST` | `/api/v1/apply` | create or update everything in a YAML/JSON manifest |
| `GET` | `/api/v1/pods/{name}/log?follow=true&tail=100` | log stream, proxied from the agent |
| `GET` | `/api/v1/{deployments\|daemonsets\|jobs}/{name}/log?follow=true&tail=200&format=json` | logs of all instances merged into one stream: a JSON object per line (`{"pod":"…","line":"…"}`), or text with a `pod \| ` prefix |
| `POST` | `/api/v1/deployments/{name}/scale \| rollback \| restart` | deployment actions |
| `GET` | `/api/v1/watch?kind=Pod,Node` | server-sent events stream of changes |
| `GET` | `/api/v1/events`, `/api/v1/info` | event log, server info |
| `POST` | `/api/v1/demo` | deploy the built-in demo app |
| `GET` / `POST` | `/api/v1/metrics`, `/api/v1/metrics/{pods,nodes,deployments}/{name}` | current usage and 30-minute history (agents post samples) |
| `POST` | `/api/v1/cronjobs/{name}/run`, `/api/v1/jobs/{name}/rerun`, `/api/v1/deployments/{name}/pull` | run now, run again, deploy newest commit |
| `POST` | `/api/v1/notificationchannels/{name}/test` | send a test notification |
| | `/api/auth/status \| setup \| login \| logout \| join \| tokens` | sign-in, first account, invite sign-up, CLI tokens |
| | `/api/auth/whoami \| can-i \| password` | your identity, roles and access checks |
| | `/api/auth/users \| serviceaccounts \| invites \| token` | account management (needs the matching role) |

`{resource}` is one of `nodes`, `pods`, `replicasets`, `deployments`, `daemonsets`, `services`, `jobs`, `cronjobs`, `autoscalers`, `configmaps`, `secrets`, `ingresses`, `notificationchannels`, `projects`, `roles` or `rolebindings`.

## Project layout

```
cmd/flotilla/        the single binary (UI, control plane, agent, CLI)
pkg/
  api/               resource types, defaults, validation, quantities, selectors, manifests
  store/             bbolt-backed versioned store + watch broadcaster
  auth/              accounts (PBKDF2), invites, service accounts, tokens, signed sessions, CSRF guard, rate limiting
  rbac/              roles and role bindings: who may do what, cluster-wide or per project
  pki/               built-in certificate authority, HTTPS + HTTP on one port, certificate pinning
  audit/             who changed what (append-only file)
  events/            what happened to apps and computers: the newest 2000 events, saved every few seconds
  apiserver/         REST API, watch (SSE), apply, log proxy, deployment actions
  server/            assembles the control plane
  scheduler/         filter & score scheduler
  controller/        deployment, replicaset, daemonset, job, cronjob, autoscaler, git, endpoints, node lifecycle, gc
  metrics/           in-memory usage time series
  ingress/           HTTP gateway (host/path routing)
  notify/            Telegram / Discord / Slack / webhook alerts
  secretbox/         AES-GCM encryption of secrets at rest
  agent/             registration, heartbeats, pod sync, supervisor, probes, logs, metrics, config/volumes/git preparation
  proxy/             service load balancer
  client/            typed Go client for the API
  ui/                embedded dashboard (vanilla JS modules, no build step)
internal/
  cli/               flotilla commands
  demoapp/           built-in demo web app (`flotilla demo-app`)
  sysinfo/           memory detection for Windows, macOS, Linux
  atomicfile/        crash-safe file replacement
  text/              shortens texts, hides passwords in addresses
  proctree/          ends an app together with every process it has started
examples/            example manifests
test/e2e/            full in-process cluster test with real processes
```

## Development

```bash
make test         # unit + end-to-end tests
make test-ui      # tests of the dashboard (Node.js 22+)
make race         # with the race detector
make lint         # golangci-lint
make run          # build and start flotilla
make cluster-up   # local multi-node dev cluster: 1 server + 3 agents
make snapshot     # build release archives for every platform (goreleaser)
```

Tagging `v*` triggers the release workflow, which builds archives for Windows,
macOS and Linux (amd64/arm64) and publishes them on GitHub Releases.

**Tests** cover each layer:

- **Controllers** are driven step by step with simulated agents. Every step
  checks the rollout invariants: `ready ≥ replicas − maxUnavailable` and
  `requested ≤ replicas + maxSurge`. Rollback, `Recreate`, scaling, node failure
  and cascading deletion are covered too.
- **Agent** tests use the test binary itself as the workload: exit codes,
  restart policies, back-off, probes, logs.
- **Auth** tests cover accounts, session expiry and invalidation, tokens,
  invites, service accounts, the CSRF guard, loopback-only setup, the
  last-admin guard, migration from the single-password version and rate
  limiting. **RBAC** tests check roles in projects and cluster-wide, and an
  end-to-end test runs real users with different roles against the API.
- The **end-to-end** test runs the real control plane with authentication and
  two agents with real processes. It checks spreading, load balancing, log
  streaming and that a rolling update completes **without a single failed
  request**.

- **Dashboard** tests check translations (every text exists in both languages,
  with the right plural forms), the status that an app gets, the merging of live
  logs, the comparison of versions and the explanations of YAML mistakes.

CI runs everything on Linux, macOS and Windows.

## Design decisions and trade-offs

- **One binary, three roles.** `flotilla up` runs the control plane and an agent
  in one process for the single-computer case. `server` and `agent` split them
  for clusters. All components talk through the same API.
- **Processes instead of containers.** This makes flotilla dependency-free and
  portable; the orchestration logic is the same either way. The cost: there is
  no isolation, and resource requests only drive scheduling. Each pod gets its
  own allocated host ports instead of its own IP.
- **bbolt instead of etcd.** The state is a single file. A cluster-wide resource
  version provides optimistic locking (`409 Conflict`) and orders watch events.
- **Watch via server-sent events.** SSE works with `curl` and `EventSource`. Slow
  watchers are disconnected instead of slowing writers down. They re-list,
  which is safe because every consumer is level-triggered.
- **Auth without a database, RBAC like Kubernetes.** Accounts live in a small
  JSON file (passwords hashed with PBKDF2-SHA256, tokens stored as SHA-256).
  Sessions are HMAC-signed cookies bound to the user's password hash, so a
  password change logs that user out (and revokes the user's CLI tokens).
  Mutating requests from cookies need a
  custom header (CSRF). Roles and bindings are normal API objects, so they can
  be applied from YAML; the dashboard hides what a role cannot do, but every
  check happens on the server.
- **HTTPS without setup.** On first start flotilla creates its own certificate
  authority and signs a server certificate for every address of the computer
  (re-issued when addresses change; the CA stays). One port serves both
  protocols: the first byte of a connection tells a TLS handshake from plain
  HTTP, so `http://127.0.0.1:7070` keeps working on the computer itself while
  the network must use `https://` (with HTTP/2, so any number of dashboard
  tabs and logs share one connection). Agents and the CLI pin the CA's
  fingerprint (`--ca-hash`; `flotilla login` asks once, like SSH). Agents
  encrypt their own API too, and the control plane pins the certificate each
  agent reports. Bring your own certificate with `--tls-cert`/`--tls-key`.
- **No frontend build.** The dashboard is plain ES modules embedded with
  `go:embed`, so the binary has no Node toolchain and no npm dependencies.

## Limitations and roadmap

- [ ] Startup probes for slow-starting apps
- [ ] CPU limits (only memory limits are enforced today)
- [ ] Real namespaces with per-namespace names and quotas
- [ ] Container runtime driver (containerd / Docker) behind a runtime interface
- [ ] Resource limits via cgroups (Linux) / job objects (Windows)
- [ ] Highly available control plane (Raft-replicated store)
- [ ] Run as a system service (`flotilla service install`) and a tray icon
- [ ] Sign-in with GitHub / Google (OIDC)

## Author

Created and maintained by [Orest Didukh](https://github.com/Orestmega). Bugs and
ideas are welcome in [issues](https://github.com/Orestmega/flotilla/issues).

## License

[MIT](LICENSE) © 2026 Orest Didukh
