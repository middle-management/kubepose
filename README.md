
# kubepose

> A minimalist tool to convert [Compose specification](https://compose-spec.io/) files to Kubernetes manifests

## Why kubepose?

kubepose provides a simpler alternative to [kompose](https://kompose.io/), focusing solely on converting Compose specifications to Kubernetes YAML files with:

- ✨ **Zero Configuration** Your compose file is the only input needed
- 🎯 **Predictable Output** Generates clean, standard Kubernetes manifests
- 🔒 **Immutable by Default** Secrets and configmaps are created immutably

## Installation

```bash
# Using go install
go install github.com/middle-management/kubepose/cmd/kubepose@latest

# Or download latest release from https://github.com/middle-management/kubepose/releases
curl -L "https://github.com/middle-management/kubepose/releases/latest/download/kubepose-$(uname -s)-$(uname -m)" -o kubepose

# Make it executable
chmod +x kubepose

# Move it somewhere in your PATH
sudo mv kubepose /usr/local/bin/
```

### Verify the signature of the release

The releases are signed using [cosign](https://github.com/sigstore/cosign). To verify the signature, you need to [install cosign first](https://docs.sigstore.dev/cosign/system_config/installation/).

```bash
# first download the certificate and signature files
curl -L "https://github.com/middle-management/kubepose/releases/latest/download/kubepose-$(uname -s)-$(uname -m).pem" -o kubepose-$(uname -s)-$(uname -m).pem
curl -L "https://github.com/middle-management/kubepose/releases/latest/download/kubepose-$(uname -s)-$(uname -m).sig" -o kubepose-$(uname -s)-$(uname -m).sig

# then use cosign to verify the signature
cosign verify-blob \
  --certificate kubepose-$(uname -s)-$(uname -m).pem \
  --signature kubepose-$(uname -s)-$(uname -m).sig \
  --certificate-identity "https://github.com/middle-management/kubepose/.github/workflows/release.yaml@refs/tags/<tag-version>" \
  --certificate-oidc-issuer "https://token.actions.githubusercontent.com" \
  kubepose-$(uname -s)-$(uname -m)
```

## Quick Start

```bash
# Convert compose files to K8s manifests
kubepose convert

# Specify input files explicitly
kubepose convert -f compose.yaml -f compose.prod.yaml

# Use with kubectl
kubepose convert | kubectl apply -n my-ns -f -

# Use with specific profiles
kubepose convert -p prod
```

kubepose follows the same file lookup order as `docker compose`:
```
compose.yaml
compose.yml
docker-compose.yaml
docker-compose.yml
```

## Examples

The tests in the `testdata` directory are integration tests which also work as examples of various Compose configurations and their corresponding Kubernetes output. Each feature has its own directory with a `compose.yaml` and its converted Kubernetes manifests in the `TestConvert` directory. See [`testdata/simple/compose.yaml`](testdata/simple/compose.yaml) and its corresponding [`testdata/TestConvert/simple/k8s.yaml`](testdata/TestConvert/simple/k8s.yaml) as an example.

## Key Features

- 🎮 **Simple CLI** - Single command with familiar `-f` and `-p` flags
- 🚀 **Application First** - Focus on deploying applications, not managing clusters
- 🔄 **Standard Conversion** - Predictable mapping to Kubernetes resources
- 📦 **No Dependencies** - Single binary with zero runtime requirements
- 🎯 **Targeted Scope** - Focused purely on Compose to Kubernetes conversion

## Supported Resources

### Core Workloads

| Feature | Status | Description |
|---------|:------:|-------------|
| Deployments | ✅ | Default workload type |
| DaemonSets | ✅ | Enable with `deploy.mode: global` |
| Multi-Container Pods | ✅ | Group via `kubepose.service.group` |
| Init Containers | ✅ | Use `pre_start` lifecycle hooks |
| Sidecar Containers | ✅ | Mark with `kubepose.container.type: init` (requires `restart: always`) |
| StatefulSets | ✅ | Enable with `kubepose.workload.type: statefulset`; named volumes become per-replica claims |
| CronJobs | ✅ | Enable with `kubepose.cronjob.schedule: "<cron>"` |
| HorizontalPodAutoscalers | ✅ | Enable with `kubepose.hpa.maxReplicas: "<n>"` |

### Container Configuration

| Feature | Status | Description |
|---------|:------:|-------------|
| Image & Tags | ✅ | Full support for image references |
| Commands | ✅ | Both `command` and `entrypoint` |
| Update Strategies | ✅ | Configurable update behavior |
| Environment | ✅ | Variables and values |
| Working Directory | ✅ | Via `working_dir` |
| Shell Access | ✅ | `stdin_open` and `tty` |
| Resource Limits | ✅ | CPU and memory constraints |
| Health Checks | ✅ | Supports test commands and HTTP checks |
| User Settings | ✅ | Numeric user/group IDs only; named IDs fail conversion since they would resolve differently than in local compose |
| Stop Grace Period | ✅ | `stop_grace_period` maps to `terminationGracePeriodSeconds` (sub-second values round up) |
| Pre-start Hooks | ✅ | `pre_start` maps to init containers |
| Post-start Hooks | ✅ | `post_start` maps to `lifecycle.postStart` |
| Pre-stop Hooks | ✅ | `pre_stop` maps to `lifecycle.preStop` |

### Networking

| Feature | Status | Description |
|---------|:------:|-------------|
| Ports | ✅ | TCP/UDP port mapping |
| Expose | ✅ | `expose` entries become Service ports (no host publishing) |
| Service Exposure | ✅ | Via Kubernetes annotations |
| Internal DNS | ✅ | Every long-running service gets a Kubernetes Service, headless when it declares no ports, so services resolve by name like on the compose network |
| Custom Networks | ❌ | Use Kubernetes networking |

### Storage & State

| Feature | Status | Description |
|---------|:------:|-------------|
| Named Volumes | ✅ | Converts to PersistentVolumeClaims |
| Bind Mounts | ✅ | Creates ConfigMaps for files |
| Host Paths | ✅ | Via `kubepose.volume.hostPath` label |
| Tmpfs | ✅ | Maps to emptyDir with Memory medium |
| Volume Labels | ✅ | Preserved in K8s resources |

### Configuration & Secrets

| Feature | Status | Description |
|---------|:------:|-------------|
| File-based Secrets | ✅ | Creates Kubernetes Secrets |
| Environment Secrets | ✅ | Creates Kubernetes Secrets |
| External Secrets | ✅ | References existing K8s Secrets |
| Labels | ✅ | Preserved in K8s resources |
| Annotations | ✅ | Preserved in K8s resources |
| Profiles | ✅ | For environment-specific configs |

## Unsupported Features

Some Docker Compose features are intentionally not supported as they either:
- Have no direct Kubernetes equivalent
- Are better handled by native Kubernetes features
- Fall outside kubepose's scope

Key unsupported features include:
- 🛠️ Build configuration (use `docker buildkit bake`)
- 🔗 Container linking (use Kubernetes Services)
- 🏗️ Startup dependencies — `depends_on` is ignored, see [Startup Dependencies](#startup-dependencies-depends_on)
- 🔐 Privileged mode and capabilities
- 📝 Logging configuration

## Best Practices

1. **Use Profiles** for environment-specific configurations
2. **Leverage Labels** for better resource organization
3. **Keep Secrets External** when possible
4. **Use Standard Ports** to maintain compatibility

## Status Legend

| Symbol | Meaning |
|:------:|----------|
| ✅ | Fully Supported |
| 🚧 | Coming Soon |
| ❌ | Not Supported |


### Autoscaling

Setting `kubepose.hpa.maxReplicas` on a service emits an `autoscaling/v2`
HorizontalPodAutoscaler targeting the service's Deployment, scaling on average
CPU utilization:

```yaml
services:
  web:
    annotations:
      kubepose.hpa.maxReplicas: 10 # required — enables the HPA
      kubepose.hpa.minReplicas: 3  # optional — defaults to deploy.replicas, else 1
      kubepose.hpa.cpu: 70         # optional — target average CPU %, defaults to 80
    deploy:
      replicas: 3
      resources:
        reservations:
          cpus: "2" # required — utilization is a percentage of the CPU request
          memory: 1G
```

The Deployment is emitted **without** `spec.replicas` so that re-applying
manifests does not reset the scale the HPA has chosen. `deploy.replicas` still
matters: it is the default `minReplicas`. The annotations are rejected on
CronJob (`kubepose.cronjob.schedule`), DaemonSet (`deploy.mode: global`) and
StatefulSet (`kubepose.workload.type: statefulset`) services, and require a CPU
reservation.

The generated HPA needs [metrics-server](https://github.com/kubernetes-sigs/metrics-server)
running in the cluster (preinstalled or one click on most managed clusters).
The CPU reservation must be explicit: a service with only `deploy.resources.limits`
is rejected, even though Kubernetes would default the request from the limit.
Memory-based targets are intentionally not supported — most runtimes do not
release memory under reduced load, so memory utilization never drops and the
HPA would scale up but never back down.

### StatefulSets

Setting `kubepose.workload.type: statefulset` on a service emits a StatefulSet
instead of a Deployment. Use it for services that keep state on a named volume,
such as a database or an app writing to SQLite:

```yaml
services:
  db:
    image: my-app
    annotations:
      kubepose.workload.type: statefulset
    deploy:
      replicas: 3 # optional — defaults to 1
    volumes:
      - db-data:/data

volumes:
  db-data:
    labels:
      kubepose.volume.size: 1Gi # optional — size and storage class apply per replica
```

What changes compared to a Deployment:

- **One volume per replica.** Named volumes become `volumeClaimTemplates`
  instead of a shared PersistentVolumeClaim, so each pod gets its own claim
  (`db-data-db-0`, `db-data-db-1`, ...) that follows it across restarts. The
  replicas do not share data: with `replicas: 3` you get three independent
  databases. Kubernetes keeps the claims when the StatefulSet is scaled down or
  deleted.
- **At most one pod per replica.** A pod is stopped before its replacement
  starts, so two processes never open the same SQLite file at once. This is
  compose's `update_config.order: stop-first`; `start-first` is rejected.
- **Stable DNS names.** Each pod is reachable as `<service>-<n>.<governing
  service>`. A service without ports already gets a headless Service, which
  governs the StatefulSet (`db-0.db`). A service with ports keeps its regular
  Service for load balancing and port mapping, and gets an extra
  `<service>-headless` Service that governs it (`db-0.db-headless`).

Every long-running service gets a Kubernetes Service, with or without ports
(CronJobs only get one when they declare ports). Which kind depends on the
ports and the workload:

| Service declares | Deployment, DaemonSet | StatefulSet |
|------------------|-----------------------|-------------|
| `ports` or `expose` | `api`: regular Service | `api`: regular Service, plus `api-headless` |
| neither | `api`: headless Service | `api`: headless Service (reused, nothing extra) |

The regular Service load-balances across replicas and maps published ports
(`api:8080`). The headless names reach one replica directly on its container
port (`api-0.api-headless:80`).

A named volume used by a StatefulSet cannot also be used by another workload,
since each replica gets its own copy; services in the same group share a pod
and are fine. `kubepose.workload.type` must be set on every app service in a
group, and is rejected together with `kubepose.cronjob.schedule`,
`deploy.mode: global`, `kubepose.hpa.maxReplicas` and a restart policy other
than `always`.

Switching an existing service from a Deployment to a StatefulSet does not carry
its data over: the per-replica claims are new and start empty.

### Update Strategies

kubepose supports Docker Compose's `update_config` for controlling how services are updated:

```yaml
services:
  web:
    deploy:
      update_config:
        parallelism: 2     # How many containers to update at once
        order: start-first # Update strategy: start-first, stop-first
        delay: 10s        # Minimum time between updates
        monitor: 60s      # Time to monitor for failure
```

The configuration maps to Kubernetes deployment strategies as follows:

| Compose Config | Deployment | DaemonSet | StatefulSet | Description |
|---------------|------------|-----------|-------------|-------------|
| `order: start-first` | RollingUpdate with `maxUnavailable: 0` | RollingUpdate with `maxSurge` | Rejected | Start new pods before stopping old |
| `order: stop-first` | Recreate | RollingUpdate with `maxUnavailable` | RollingUpdate (always stops first) | Stop old pods before starting new |
| `parallelism` | `maxSurge`/`maxUnavailable` | `maxSurge`/`maxUnavailable` | `maxUnavailable`¹ | Number of pods updated at once |
| `delay` | `minReadySeconds` | `minReadySeconds` | N/A | Time between updates |
| `monitor` | `progressDeadlineSeconds` | N/A | N/A | Time to monitor for failures |

¹ Only honored on clusters with the `MaxUnavailableStatefulSet` feature enabled; otherwise pods are replaced one at a time.

Example configurations:

```yaml
# Rolling update that starts new pods first
services:
  web:
    deploy:
      update_config:
        order: start-first
        parallelism: 2

# Stop all pods before starting new ones
services:
  db:
    deploy:
      update_config:
        order: stop-first

# Gradual rollout with monitoring
services:
  api:
    deploy:
      update_config:
        parallelism: 1
        delay: 30s
        monitor: 60s
```

Note that some aspects of Docker Compose's update configuration don't have direct equivalents in Kubernetes:
- `failure_action` is handled differently through Kubernetes' native deployment controller
- `max_failure_ratio` has no direct equivalent

### Pre-start Hooks

Compose `pre_start` lifecycle hooks are converted to Kubernetes init containers, which match the compose contract: they run in declared order, each must exit successfully before the next starts, and the service container only starts once all of them have finished.

```yaml
services:
  web:
    image: nginx
    volumes:
      - data:/var/lib/data
    pre_start:
      # Uses the service's image and environment by default
      - command: ./migrate.sh up
      # Or bring your own image, user and working directory
      - image: busybox
        command: chown -R 1000:1000 /var/lib/data
        user: "0:0"
        working_dir: /var/lib/data

volumes:
  data:
```

Hook fields map as follows:

| Compose Field | Kubernetes Field |
|---------------|------------------|
| `command` | init container `command` |
| `image` | init container `image` (defaults to the service's image) |
| `user` | `securityContext.runAsUser`/`runAsGroup` (numeric IDs only) |
| `privileged` | `securityContext.privileged` |
| `working_dir` | `workingDir` |
| `environment` | `env` (service environment with hook overrides applied) |

Hook containers inherit the service's volume mounts, matching compose's behavior of sharing the service's mounts.

Differences from compose semantics:
- `per_replica` has no Kubernetes equivalent: init containers always run once per pod, so every replica runs its own hooks.
- Init containers re-run whenever a pod is (re)created, whereas compose skips hooks that already succeeded for an unchanged service.

### Post-start and Pre-stop Hooks

Compose `post_start` and `pre_stop` hooks are converted to the container's Kubernetes [lifecycle handlers](https://kubernetes.io/docs/concepts/containers/container-lifecycle-hooks/). Like compose, which runs them with a `docker exec` into the running container, they run inside the service container itself rather than in a container of their own.

```yaml
services:
  web:
    image: nginx
    # A lone hook with nothing but a command is exec'd directly, so the
    # image needs no shell
    post_start:
      - command: ./warm-cache.sh
    pre_stop:
      - command: nginx -s quit

  worker:
    image: busybox
    command: sleep infinity
    post_start:
      # Several hooks, a working_dir or a hook environment are rendered
      # into a single /bin/sh script instead
      - command: echo started
      - command: ./register.sh
        working_dir: /srv
        environment:
          REGISTRY_URL: http://registry:8080
```

Kubernetes allows one handler per lifecycle event and execs its command list directly, without a shell. A single hook that carries nothing but a `command` therefore maps one to one and runs in images that have no shell at all. Anything else is rendered as one `/bin/sh -c` script: the hooks are chained with `&&` so they run in order and stop at the first failure, and each hook that sets `working_dir` or `environment` is wrapped in a subshell so neither leaks into the hooks after it. Arguments are quoted, so a `$VAR` in a hook command stays literal exactly as it does when compose execs it.

Hook fields map as follows:

| Compose Field | Kubernetes Field |
|---------------|------------------|
| `command` | `lifecycle.postStart`/`lifecycle.preStop` `exec.command` |
| `working_dir` | `cd` into the directory within the hook's subshell |
| `environment` | shell variable assignments on the hook's command (a key with no value is already inherited from the container environment) |
| `user` | not supported, see below |
| `privileged` | not supported, see below |

`image` and `per_replica` are `pre_start`-only in the compose spec and are not accepted on these hooks.

Conversion fails rather than silently dropping `privileged: true`, or a `user` that differs from the service's own: the hook runs inside a container whose user and privileges are fixed when the container is created, and switching from the inside would depend on `su`/`runuser` existing in the image and on the container already being privileged enough. Use a service-level `user`, or a `pre_start` hook, when the work needs different credentials.

Sidecars (`kubepose.container.type: init`) take lifecycle handlers too. `pre_start` hooks do not, since Kubernetes does not allow `lifecycle` on regular init containers - which is fine, because those hooks run to completion before the service container starts anyway.

Differences from compose semantics:
- A failing `pre_stop` hook does not abort the shutdown. Compose aborts the container stop; Kubernetes logs the failure and proceeds with termination.
- `pre_stop` shares the pod's `terminationGracePeriodSeconds` (set from `stop_grace_period`) with the container's own shutdown, so a slow hook eats into the time the container gets after `SIGTERM`.
- `postStart` runs concurrently with the container's entrypoint, and the container does not reach `Running` until it returns.

### Sidecar Containers

A service annotated with `kubepose.container.type: init` becomes a Kubernetes [native sidecar](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/): an `initContainers` entry with container-level `restartPolicy: Always`. The kubelet starts it before the app containers, keeps it running for the pod's lifetime, and terminates it after the app containers stop.

```yaml
services:
  web:
    image: nginx
    annotations:
      kubepose.service.group: myapp

  logshipper:
    image: fluentd
    restart: always # required
    annotations:
      kubepose.service.group: myapp
      kubepose.container.type: init
```

The sidecar must share a `kubepose.service.group` with at least one app service, and must declare `restart: always` explicitly. Leaving `restart` unset is rejected: compose's default is no restart, so a locally run-once service would silently become a restart-forever sidecar on Kubernetes. Other restart modes are rejected too — Kubernetes only allows `restartPolicy: Always` on init containers, so a run-once service cannot be expressed this way; use `pre_start` hooks instead.

Because the sidecar is a full compose service, it supports everything a service does: its own secrets, configs, volumes, resource limits, and healthchecks. Locally, `docker compose up` runs it as a regular long-running container alongside the group, which matches the sidecar behavior on Kubernetes.

### Startup Dependencies (depends_on)

`depends_on` is ignored during conversion. Kubernetes has no cross-pod startup ordering: all workloads are created at once and converge independently, so a local `docker compose up` starts services in dependency order while the deployed environment starts everything simultaneously.

Keep `depends_on` in your compose file for a pleasant local experience — it does no harm deployed. For the cluster, the equivalents are:

- `condition: service_started` / `service_healthy` — make the dependent service tolerate an unavailable dependency instead: crash or retry until it connects (Kubernetes restarts it with backoff), and declare a `healthcheck` so the converted readiness probe keeps the service out of rotation until its dependency is reachable.
- `condition: service_completed_successfully` — for run-once prerequisites like migrations, use a [`pre_start` hook](#pre-start-hooks) on the dependent service; it runs to completion before the service starts, both locally and as an init container in the pod.

### Container Groups and DNS

Grouping services into one pod with `kubepose.service.group` changes how they address each other compared to local compose. Locally every service has its own DNS name on the compose network; deployed, the group shares a single Kubernetes Service named after the *group*, and grouped containers reach each other on `localhost` since they share the pod's network namespace. When grouped services talk to each other, put the dependency's host in an environment variable (e.g. `DB_HOST=db` locally, `DB_HOST=localhost` deployed via a profile or override file) rather than hardcoding a service name.

## Contributing

Contributions are welcome! See our [Contributing Guide](CONTRIBUTING.md) for details.

## License

[MIT License](LICENSE)
