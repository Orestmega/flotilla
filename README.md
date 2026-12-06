# ⛵ flotilla

[![CI](https://github.com/Orestmega/flotilla/actions/workflows/ci.yml/badge.svg)](https://github.com/Orestmega/flotilla/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/go-1.25+-00ADD8?logo=go)
![License](https://img.shields.io/badge/license-MIT-blue)

**flotilla runs your programs and looks after them.** It is a small orchestrator
in the style of Kubernetes, packaged as one file. Download it, double-click it,
and the dashboard opens in your browser.

Tell flotilla what to run and how many copies you want. It starts them, restarts
crashed or unhealthy copies, rolls out new versions without downtime, rolls
back with one click, and spreads traffic and work across copies and computers.

Workloads are plain **OS processes**: a website, a bot, an API or a script. No
Docker, no YAML required, and it runs on Windows, macOS and Linux.

![dashboard](docs/dashboard.jpg)

> 🇺🇦 Посібник користувача українською: [docs/USER_GUIDE.uk.md](docs/USER_GUIDE.uk.md)

## Getting started

1. Download the archive for your system from **[Releases](../../releases)**, then unpack it.
2. Start flotilla:
   - **Windows:** double-click `flotilla.exe`
   - **macOS / Linux:** run `./flotilla`
3. The dashboard opens at http://127.0.0.1:7070. Choose a password.
4. Click **Launch the demo app**, or **New app** to run your own program.

Building from source is a single command (requires Go 1.25+):

```bash
go build -o bin/ ./cmd/flotilla && ./bin/flotilla
```

## What you can do in the dashboard

| | |
|---|---|
| **Add apps with a form** | Command, working folder, number of instances, environment variables, health check, public port. A YAML editor is there for power users |
| **Zero-downtime updates** | Every change creates a new version that is rolled out instance by instance; progress is shown live |
| **One-click rollback** | Version history with change notes, and a *Roll back* button for each version |
| **Self-healing** | Crashed processes restart with back-off; instances that fail their health check are restarted and get no traffic |
| **Load balancing** | Each published app gets a stable port; connections are spread across healthy instances |
| **Live logs and events** | Stream the output of any instance; see a readable event log ("Keeps crashing", "No room", …) |
| **Detail pages** | Every app, instance, service and computer has its own page with status, settings, logs and events |
| **Several computers** | Optional: other machines join with one command and the scheduler spreads work across them. If one goes offline, its apps move |
| **Secure by default** | Password-protected dashboard (first-run setup), token-protected API and agents, localhost-only unless you pass `--remote` |
| **Ukrainian and English UI** | Switch at any time |

<p align="center"><img src="docs/app.jpg" width="49%" alt="app page"> <img src="docs/new-app.jpg" width="49%" alt="new app form"></p>

Everything is also scriptable through the `flotilla` CLI and a REST API.

## How it works

flotilla has the same architecture as Kubernetes, scaled down to a size you can
read in a weekend (~7k lines of Go, plus tests):

```mermaid
flowchart LR
    subgraph CP[flotilla up · control plane]
        API[API server<br/>REST + watch + auth]
        Store[(bbolt store)]
        Sched[Scheduler]
        Ctrl[Controllers<br/>deployment · replicaset<br/>endpoints · node lifecycle · gc]
        Proxy[Service proxy<br/>L4 load balancer]
        UI[Web dashboard]
        API <--> Store
        Sched -- watch / bind --> Store
        Ctrl -- watch / reconcile --> Store
        Proxy -- watch services --> Store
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
    Client[visitors] -- :8080 --> Proxy -- round robin --> P1 & P3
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
flotilla scale deploy/echo --replicas 5
flotilla describe deploy echo
```

| Command | |
|---|---|
| `flotilla` / `flotilla up` | start the control plane and a local node, open the dashboard (`--remote` to allow other computers) |
| `flotilla server` | control plane only |
| `flotilla agent --server URL --token T` | join a computer to a cluster |
| `flotilla reset-password` | forget the dashboard password |
| `get`, `describe`, `apply`, `delete`, `logs`, `scale`, `rollout`, `events`, `cordon`, `uncordon`, `drain` | kubectl-style cluster management |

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

The agent sets these environment variables for every process: `PORT`,
`FLOTILLA_PORT_<NAME>`, `FLOTILLA_POD_NAME`, `FLOTILLA_NODE_NAME`,
`FLOTILLA_HOST_IP` and `PYTHONUNBUFFERED=1`.

## API

All endpoints except `/api/auth/*` require a session cookie (the dashboard) or
`Authorization: Bearer <cluster token>`.

| Method | Path | |
|---|---|---|
| `GET` | `/api/v1/{resource}` | list (`?labelSelector=app=web`, `?nodeName=` for pods) |
| `POST` | `/api/v1/{resource}` | create |
| `GET` / `PUT` / `DELETE` | `/api/v1/{resource}/{name}` | read (`?format=manifest` for YAML) / replace spec / delete |
| `PUT` | `/api/v1/{resource}/{name}/status` | status updates from agents (node status = heartbeat) |
| `POST` | `/api/v1/apply` | create or update everything in a YAML/JSON manifest |
| `GET` | `/api/v1/pods/{name}/log?follow=true&tail=100` | log stream, proxied from the agent |
| `POST` | `/api/v1/deployments/{name}/scale \| rollback \| restart` | deployment actions |
| `GET` | `/api/v1/watch?kind=Pod,Node` | server-sent events stream of changes |
| `GET` | `/api/v1/events`, `/api/v1/info` | event log, server info |
| `POST` | `/api/v1/demo` | deploy the built-in demo app |
| | `/api/auth/status \| setup \| login \| logout \| password \| token` | authentication |

`{resource}` is one of `nodes`, `pods`, `replicasets`, `deployments` or `services`.

## Project layout

```
cmd/flotilla/        the single binary (UI, control plane, agent, CLI)
pkg/
  api/               resource types, defaults, validation, quantities, selectors, manifests
  store/             bbolt-backed versioned store + watch broadcaster
  auth/              password (PBKDF2), signed sessions, cluster token, CSRF guard, rate limiting
  apiserver/         REST API, watch (SSE), apply, log proxy, deployment actions
  server/            assembles the control plane
  scheduler/         filter & score scheduler
  controller/        deployment, replicaset, endpoints, node lifecycle, gc
  agent/             registration, heartbeats, pod sync, process supervisor, probes, logs
  proxy/             service load balancer
  client/            typed Go client for the API
  ui/                embedded dashboard (vanilla JS modules, no build step)
internal/
  cli/               flotilla commands
  demoapp/           built-in demo web app (`flotilla demo-app`)
  sysinfo/           memory detection for Windows, macOS, Linux
examples/            example manifests
test/e2e/            full in-process cluster test with real processes
```

## Development

```bash
make test         # unit + end-to-end tests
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
- **Auth** tests cover password hashing, session expiry and invalidation,
  tokens, the CSRF guard, loopback-only setup and rate limiting.
- The **end-to-end** test runs the real control plane with authentication and
  two agents with real processes. It checks spreading, load balancing, log
  streaming and that a rolling update completes **without a single failed
  request**.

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
- **Auth without a database.** The password is hashed with PBKDF2-SHA256.
  Sessions are HMAC-signed cookies bound to the password hash, so changing the
  password logs everyone out. Mutating requests from cookies need a custom
  header (CSRF). The first password can only be set from localhost.
- **No frontend build.** The dashboard is plain ES modules embedded with
  `go:embed`, so the binary has no Node toolchain and no npm dependencies.

## Limitations and roadmap

- [ ] TLS for the API (currently meant for trusted networks; use `--remote` only on a LAN)
- [ ] Startup probes for slow-starting apps
- [ ] Container runtime driver (containerd / Docker) behind a runtime interface
- [ ] Resource limits via cgroups (Linux) / job objects (Windows)
- [ ] Highly available control plane (Raft-replicated store)
- [ ] Run as a system service (`flotilla service install`) and a tray icon
- [ ] Multiple users and roles

## License

[MIT](LICENSE)
