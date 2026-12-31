# Changelog

## Unreleased

- feat: the run log shows what scale, set image, delete pod, drain node, taint node and the rollout restarts are about to change, including the command and its rollback, and why a rollback was skipped. Cause crash loop shows each container it sends the signal to.
- chore: the run log shows kubectl's own output instead of generic completion lines, when ingress and Envoy Gateway attacks add and remove their rule, and error titles that name the affected resource
- feat(chart): optional NetworkPolicy that only admits the Steadybit agent to the extension port (`networkPolicy.create` or `global.networkPolicy.create`, off by default)

## v2.7.9

### Dependency updates

- Go 1.26.0 → 1.27.0
- github.com/cenkalti/backoff/v5 v5.0.3 (removed)
- github.com/emicklei/go-restful/v3 v3.13.0 (removed)
- github.com/fxamacker/cbor/v2 v2.9.2 → v2.9.4
- github.com/go-openapi/jsonpointer v1.0.1 → v1.0.2
- github.com/go-openapi/jsonreference v1.0.1 → v1.0.2
- github.com/go-openapi/swag/* v0.29.2 (removed) (8 modules)
- github.com/json-iterator/go v1.1.12 (removed)
- github.com/klauspost/compress v1.20.5 → v1.21.0
- github.com/modern-go/concurrent v0.0.0-20180306012644-bacd9c7ef1dd (removed)
- github.com/modern-go/reflect2 v1.0.3-0.20250322232337-35a7c28c31ee (removed)
- github.com/steadybit/extension-kit v1.13.4 → v1.13.6
- go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp v0.72.0 → v0.73.0
- go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc v1.47.0 → v1.48.0
- go.opentelemetry.io/proto/otlp v1.11.1 → v1.12.0
- golang.org/x/oauth2 v0.36.0 → v0.37.0
- golang.org/x/sys v0.50.0 → v0.51.0
- golang.org/x/time v0.15.0 → v0.16.0
- google.golang.org/genproto/* v0.0.0-20261202194610-22e8acf14972 → v0.0.0-20261208174415-ec42e8b014cb (2 modules)
- k8s.io/api v0.37.4 → v0.38.0
- k8s.io/apimachinery v0.37.4 → v0.38.0
- k8s.io/client-go v0.37.4 → v0.38.0
- k8s.io/kube-openapi v0.0.0-20260721132016-d427ff9ee9ad → v0.0.0-20261014044854-ca3452a79603
- k8s.io/streaming v0.37.4 → v0.38.0
- sigs.k8s.io/structured-merge-diff/v6 v6.4.2 (removed)
- sigs.k8s.io/structured-merge-diff/v7 v7.0.1 (added)

## v2.7.8

### Dependency updates

- github.com/steadybit/action-kit/go/action_kit_test v1.4.17 → v1.4.19
- github.com/steadybit/discovery-kit/go/discovery_kit_api v1.8.0 → v1.9.0
- golang.org/x/net v0.63.0 → v0.64.0
- k8s.io/api v0.37.3 → v0.37.4
- k8s.io/apimachinery v0.37.3 → v0.37.4
- k8s.io/client-go v0.37.3 → v0.37.4
- k8s.io/streaming v0.37.3 → v0.37.4

## v2.7.7

- fix: kubectl v1.37.4 with golang.org/x/net v0.62.0 and golang.org/x/text v0.43.0 (CVE-2026-78661, CVE-2026-78669, CVE-2026-56851)
- fix: actions are grouped into the categories "Monitoring", "Network" and "State" instead of one flat list
- fix: user-visible texts follow the [wording guide](https://github.com/steadybit/extension-kit/blob/main/docs/wording.md): sentence case, double quotes, hints without "please", clearer action and parameter names (e.g. "Trigger Argo rollout restart", "Force F5 NGINX Ingress Controller") (#397, #401)
- chore(deps): bump alpine to 3.25, k8s.io/client-go to 0.37.3 and github.com/getkin/kin-openapi to v0.154.0

## v2.7.6

- build(deps): bump k8s.io/api from 0.37.2 to 0.37.3
- chore(deps): bump extension-kit to v1.13.1 and discovery-kit SDK to v1.5.1
- chore(deps): update action_kit_sdk to v1.4.3 and discovery_kit_sdk to v1.5.2
- chore(deps): update discovery_kit_sdk to v1.5.3
- chore(deps): update discovery_kit_sdk to v1.6.0
- chore: deprecate HAProxy Delay Traffic and HAProxy Block Traffic; they support the HAProxy Kubernetes Ingress Controller up to 3.2.x, 3.4.0 and later are not supported and support is not planned; both actions will be removed in a future release
- chore: log each klog line once
- chore: reduce repeated lines in the pod log
- chore: stop passing the unused token to ghcr-cleanup (#390)
- chore: warn again when an owner goes over the pod limit again
- ci: run the e2e tests in five parallel suites, outside the audit (#395)
- fix(advice): name the target in the probes validation instead of gateway (#391)
- fix: targets no longer disappear while the extension runs its first discovery after a restart. Until that discovery has finished, the extension tells the agent that it is not ready yet instead of reporting no targets, and the agent keeps the targets it already had. Needs [agent 2.5.1](https://changelog.steadybit.com/#agent-2.5.1) or later. Argo Rollouts and Envoy Gateway HTTP routes are not covered yet.

## v2.7.5

- build(deps): bump github.com/KimMachineGun/automemlimit
- build(deps): bump github.com/aymanbagabas/go-udiff from 0.4.1 to 0.4.2
- build(deps): bump golang.org/x/text from 0.43.0 to 0.44.0
- build(deps): bump the steadybit group across 1 directory with 2 updates
- chore: remove invalid artifacthub.io/images annotation
- ci: CLA check with a GitHub App token (#383)
- ci: restart test environments without the deployer token (#386)
- ci: stop passing unused secrets to the shared workflow (#385)
- fix: HAProxy Delay Traffic and HAProxy Block Traffic fail with a clear error on HAProxy Kubernetes Ingress Controller 3.4 or later instead of reporting success without effect; 3.4 removed the config snippets these attacks rely on, supported versions are up to 3.2.x
- fix: fail HAProxy actions on ingress controller 3.4+ (#382)

## v2.7.4

- build(deps): bump github.com/steadybit/action-kit/go/action_kit_api/v2
- build(deps): bump github.com/steadybit/discovery-kit/go/discovery_kit_sdk

## v2.7.3

- chore(deps): bump golang.org/x/net to v0.62.0
- chore: add CVE-2026-78661 to trivyignore
- feat: Log Error Count Check, Cause Crash Loop and the Envoy attacks show their optional settings in the groups "Log Filter", "Crash Behavior", "Response Details" and "Traffic Filter" on platforms that support parameter groups; Fail early of the log and pod count checks is shown with the other check settings
- feat: name the Additional Settings group of Force Enterprise NGINX
- feat: show Fail early with the check settings of the log and pod count checks
- feat: show Route Rule Name of the Envoy attacks in a Traffic Filter group
- feat: show the crash settings of Cause Crash Loop in a group
- feat: show the log filters of Log Error Count Check in a group
- feat: show the response details of Envoy Abort Traffic in a group

## v2.7.2

- build(deps): bump github.com/KimMachineGun/automemlimit
- build(deps): bump github.com/steadybit/extension-kit
- build(deps): bump k8s.io/client-go from 0.37.1 to 0.37.2
- fix: bound the crash loop skip window by the pod's termination grace period
- fix: don't fail crash loop on exec errors into a recently signalled container
- fix: treat a missing runc init namespace as a stopped container

## v2.7.1

- chore(deps): bump action_kit_test to v1.4.13 (#368)

## v2.7.0

- feat: new "Error Log Count" checks for Deployments, StatefulSets and DaemonSets. They count the log lines of the workload's pods matching an error pattern (pods created during the step, e.g. by a rollout, are picked up too) and report the cumulative error/line counts per pod as metrics, visualized in a line chart with a pod switcher. Optionally the check fails when the total error count or the error count of any pod exceeds a threshold. Log lines are only counted by the extension and never shipped to the platform. Each container is followed with a single long-lived log stream (`follow=true`) instead of repeated requests. To bound the load on the API server, a step follows at most `logErrorCount.maxContainersPerStep` containers (default 20) and all steps together at most `logErrorCount.maxConcurrentStreams` (default 40). A log volume budget (`logErrorCount.maxLogMiBPerSecond`, default 10 MiB/s averaged over 10s, roughly 0.1 CPU) protects the extension from log storms: when exceeded, the steps reading the most stop counting and report a warning, keeping their counts so far. Requires `get` on `pods/log` (added to the Helm chart); the checks are not registered without it.
- Rollout Restart Deployment attack: "Wait for rollout completion" and "Fail on already running rollout" are now shown in the main settings instead of additional settings
- Cause Crash Loop attack: no longer fails when a container is already shutting down from a previous kill
- chore: ignore CVE-2026-56851 in kubectl until upstream release

## v2.6.38

- chore(deps): bump golang.org/x/net to v0.61.0
- chore: add go stdlib CVEs to trivyignore for kubectl

## v2.6.37

- Cause Crash Loop attack: `SIGKILL` and `SIGSTOP` are no longer allowed as signal; experiments using them will now fail on start
- Initialize OpenTelemetry tracing
- Update dependencies

## v2.6.36

- Refuse to start when a required parameter is set but empty
- Update dependencies

## v2.6.35

- build(deps): bump github.com/steadybit/action-kit/go/action_kit_test
- chore(deps): bump github.com/KimMachineGun/automemlimit from 0.7.5 to 1.0.0
- chore: remove fixed CVEs from ignore list

## v2.6.34

- build(deps): bump github.com/steadybit/advice-kit/go/advice_kit_test
- build(deps): bump github.com/steadybit/discovery-kit/go/discovery_kit_test
- build(deps): bump k8s.io/client-go from 0.36.4 to 0.37.0

## v2.6.33

- build(deps): bump github.com/steadybit/action-kit/go/action_kit_test
- build(deps): bump github.com/stretchr/testify from 1.12.0 to 1.12.1
- build(deps): bump golang from 1.26-alpine to 1.27-alpine
- build(deps): bump k8s.io/api from 0.36.3 to 0.36.4
- build(deps): bump k8s.io/client-go from 0.36.3 to 0.36.4

## v2.6.32

- build(deps): bump github.com/stretchr/testify from 1.11.1 to 1.12.0
- chore(deps): bump steadybit kits and drop Go patch pin (#343)

## v2.6.31

- Update CHANGELOG.md
- chore(deps): update dependencies
- feat: support filtering targets out of discovery
- fix: emit the pod count metric immediately on Start (#342)
- fix: show "Workload owner" as the pod table's last column instead of the joined "Deployment name / StatefulSet name / DaemonSet name" fallback column; adds labels for `k8s.workload-owner` and `k8s.workload-type`
- fix: show workload owner column for pods instead of joined fallback labels

## v2.6.30

- Add a "Fail early" option to the pod count check. When enabled (the default, matching the previous behavior), the "All the time" mode fails as soon as the pod count condition is violated. When disabled, the check keeps collecting events for the whole duration and only fails at the end of the step. Only affects the "All the time" mode; "At least once" is unaffected.
- build(deps): bump github.com/steadybit/action-kit/go/action_kit_sdk
- build(deps): bump github.com/steadybit/discovery-kit/go/discovery_kit_sdk
- build(deps): bump github.com/steadybit/extension-kit
- build(deps): bump golang.org/x/text from 0.38.0 to 0.39.0
- build(deps): bump golang.org/x/text from 0.39.0 to 0.40.0
- chore(deps): bump go to 1.26.5 (#336)
- ci: skip build on .trivyignore.yml-only changes [skip ci]
- feat(pod count check): add fail early option (#335)
- refactor: register extension index via exthttp.RegisterRevisionedHandler (#337)

## v2.6.29

- feat: add flags to independently disable namespace/node/pod label inheritance during discovery
- Update dependencies

## v2.6.28

- feat: Envoy Gateway support (opt-in, disabled by default via `discovery.disabled.envoyGateway`). Discovers HTTPRoutes served by an Envoy Gateway `GatewayClass` and adds two attacks that apply an Envoy Gateway `BackendTrafficPolicy` for the attack duration: "Envoy Delay Traffic" and "Envoy Abort Traffic" (the latter can optionally overwrite the response body). Attacks refuse to run when another `BackendTrafficPolicy` already targets the route (Envoy Gateway resolves conflicts oldest-wins).
- fix: sort multi-value discovery attributes (`k8s.container.id`, `k8s.pod.name`, `k8s.namespace`, `k8s.replicaset`, `k8s.deployment`, `k8s.daemonset`, `k8s.statefulset`, `k8s.service.name`) before attaching them to targets, so unrelated Go map/list iteration order no longer registers as a spurious attribute change on every discovery cycle
- fix: validate the crash-loop `signal` parameter and pass it to the fallback shell as a positional argument, preventing command injection into the target pod (the signal option list is a UI hint only and was not enforced)
- fix: reject control characters in ingress request-matcher conditions (path/method/header), preventing injection of additional directives into the nginx/HAProxy ingress controller configuration

## v2.6.27

- feat: shrink HPA/PDB rollup to boolean flags only (`k8s.specification.has-hpa` / `has-pdb`) — drops the detailed multi-valued attributes that caused per-cycle platform DB churn on large clusters
- feat: expose liveness/readiness HTTP probe paths as discovery attributes
- feat: add "Status Check Mode" (at least once / all the time) to the Deployment, StatefulSet, DaemonSet and ReplicaSet Pod Count Check. Defaults to "at least once" to keep the existing behavior (backward-compatible).
- feat: add "ready count = 0" pod count check mode to validate that pods are scaled down.
- The "Timeout" parameter of the Pod Count Check is now labeled "Duration" (label-only change, backward-compatible).
- feat: Deployment and StatefulSet Pod Count Checks now emit pod-count metrics and show the readiness widget alongside the check timeline.
- fix: always emit first and final metric points per check run to capture initial state and close widget gaps
- fix: only emit pod-count metrics when values change to avoid tiny bars in the widget
- Update dependencies

## v2.6.26

- build(deps): bump alpine from 3.23 to 3.24
- feat: scale argo rollout attack (#313)

## v2.6.25

- chore: update to go 1.26.4
- feat: add weekly auto patch-release workflow
- feat: roll up HPA + PDB attributes onto workload targets (#307)
- fix: more detailed error for kubectl exec failed

## v2.6.24

- Support discovery group attribute via `STEADYBIT_EXTENSION_DISCOVERY_GROUP` env var (or `discovery.group` Helm value) — when set, the extension adds `steadybit.group=<value>` to every discovered target
- Update dependencies

## v2.6.23

- Bump Go to 1.26.3

## v2.6.22

- Added advanced parameter "Signal" for the "Pod Crash Loop" attack to be able to specify the signal used to kill the container process (default is "SIGKILL")
- Update dependencies

## v2.6.21

- Bump Go to 1.26.2
- Update dependencies

## v2.6.20

- Bump Go to 1.25.9
- Support if-none-match for the extension list endpoint
- Add k8s.service.name to hosts
- Update dependencies

## v2.6.19

- Advice support new service validation step to ease experiment creation
- fix: reference to service.id in case it is an array
- Update alpine packages in Docker image to address CVEs
- Update dependencies

## v2.6.18

- Update dependencies
- Added categories to advice (for future use in the UI)

## v2.6.17

- Update dependencies
- Added a discover for Argo Rollouts and added a rollout restart attack

## v2.6.16

- Copy the pod attributes by ownership to statefulset/daemonsets/deployments/replicasets instead of the selector

## v2.6.15

- Update dependencies
- Add option to trace log the annotation edits for ingress attacks

## v2.6.14

- fix: haproxy attack using haproxy-ingress.github.io instead of haproxy.org annotation prefix

## v2.6.13

- Update dependencies

## v2.6.13

- Update dependencies

## v2.6.12

- Update dependencies

## v2.6.11

- add attributes containing all label keys

## v2.6.10

- Changing Advice's experiment templates
  - Schedule Pods Across Zones: attack 100% of the containers in one zone
  - Limit CPU/memory resources: attack 1 random container
  - Probes configured: attack 1 random container
- fix: nginx ingress delay action (prepare step failed in some cases)

## v2.6.9

- Discovery, Pod Count Check and Set Scale Action for ReplicaSets
- Nginx Ingress: Discovery, delay and block traffic attack

## v2.6.8

- Improve the experiment suggestion of the memory limit advice

## v2.6.7

- Resync internal k8s cache every 10m and increase update debounce to 20s (both values are configurable)
- Optimize advice generation
- Updated dependencies

## v2.6.6

- possibility to disable the advice / kubescore feature
- Updated dependencies
- Updated go version to 1.24.4

## v2.6.5

- HAProxy Ingress: Discovery, delay and block traffic attack

## v2.6.4

- added "Set Image" attack that allows to set the image of a container in a deployment
- added the namespace to the messages of "Pod Count Check"
- Updated dependencies

## v2.6.3

- add more prefill-queries
- rollout restart attack check for already running rollout restart

## v2.6.2

- Updated dependencies

## v2.6.1

- Update dependencies
- Support wall-clock changes

## v2.6.0
- Removed the advice `single_aws_zone`,`single_azure_zone` and `single_gcp_zone` and combined them using the generic attribute `k8s.label.topology.kubernetes.io/zone`. With the new advice, you are no longer required to install the cloud provider specific extension.
  - If you like to migrate your existing advice state, like created experiments and you are running ON-Premise, you can use the following migration script after installing the new version of the extension:
    ```sql
    update sb_onprem.advice
    set advice_definition_id='com.steadybit.extension_kubernetes.advice.single-zone',
        validation_states   = replace(validation_states::text, 'com.steadybit.extension_kubernetes.single-aws-zone',
                                      'com.steadybit.extension_kubernetes.single-zone')::jsonb
    where advice_definition_id = 'com.steadybit.extension_kubernetes.advice.single-aws-zone';

    update sb_onprem.advice
    set advice_definition_id='com.steadybit.extension_kubernetes.advice.single-zone',
        validation_states   = replace(validation_states::text, 'com.steadybit.extension_kubernetes.single-azure-zone',
                                      'com.steadybit.extension_kubernetes.single-zone')::jsonb
    where advice_definition_id = 'com.steadybit.extension_kubernetes.advice.single-azure-zone';

    update sb_onprem.advice
    set advice_definition_id='com.steadybit.extension_kubernetes.advice.single-zone',
        validation_states   = replace(validation_states::text, 'com.steadybit.extension_kubernetes.single-gcp-zone',
                                      'com.steadybit.extension_kubernetes.single-zone')::jsonb
    where advice_definition_id = 'com.steadybit.extension_kubernetes.advice.single-gcp-zone';
    ```

## v2.5.21

- Update dependencies
- Changed labels for selection templates

## v2.5.20

- Integrated support for experiment templates in Advice to ease service's validation
- Fixed a bug for Azure and GCP, where DaemonSets aren't considered in an Advice

## v2.5.19

- Avoid unnecessary enrichment rules for node labels, improving performance
- update dependencies
- Use uid instead of name for user statement in Dockerfile

## v2.5.18

- Update dependencies (go 1.23)

## v2.5.17

- Update dependencies

## v2.5.16

- Increased timeout in the experiment for the single zone advice to detect a pod as being down within 45 seconds instead of just 30 seconds

## v2.5.15

- Be able to install the extension with a role instead of a service account to be able to work only in one namespace
  Example installation:
	```bash
	helm upgrade steadybit-agent --install --namespace <replace-me-with-namespace> \
  --create-namespace \
  --set agent.key="<replace-me>" \
  --set global.clusterName="<replace-me>" \
  --set extension-container.container.runtime="<replace-me>" \
  --set agent.registerUrl="<replace-me>"\
  --set rbac.roleKind="role" \
  --set agent.extensions.autodiscovery.namespace="<replace-me-with-namespace>" \
  --set extension-kubernetes.role.create=true \
  --set extension-kubernetes.roleBinding.create=true \
  --set extension-kubernetes.clusterRole.create=false \
  --set extension-kubernetes.clusterRoleBinding.create=false \
  steadybit/steadybit-agent
  ```

## v2.5.14

- Update dependencies

## v2.5.13

- Populate all k8s.node labels to host target type.
- Update dependencies


## v2.5.12

- Renamed "Pod Count Check" to "(Deployment, StatefulSet, DaemonSet) Pod Count Check"
- Pod-Targets now have a unique id. (Used by the UI to fetch details for a specific pod)
- Update dependencies

## v2.5.11

- Update dependencies (go 1.22)
- Added "Pod Count Check" for StatefulSets and DaemonSets
- Improved advice's experiment for multi availability zones (`single-azure-zone`, `single-aws-zone`, and `single-gcp-zone`) to establish a 20s base-line in the beginning of the experiment
- Add namespace label to container, k8s-container, k8s-deployment, k8s-statefulset and k8s-daemonset
- Use FreeMarker syntax for advice templates.
- Ignore Pods not in state "Running" in all discoveries

## v2.5.10

- Fixed advice's experiment for multi availability zones (`single-azure-zone`, `single-aws-zone`, and `single-gcp-zone`) to consistently use the same zone in every step
- Improved instruction text for advice `k8s-single-replica` to better explain how to increase replicas for deployments and HorizontalPodAutoscaler

## v2.5.9

 - Update dependencies
 - Remove some attributes which have been used by the old 'weakspot' feature
 - Clarify the log message, if the extension stops listing pods, containers and hosts for deployments, statefulsets, etc. because of the `discovery.maxPodCount` configuration

## v2.5.8

 - Update dependencies
 - feat: add `host.domainname` attribute containing the host FQDN

## v2.5.7

- Update dependencies
- fix: update deployments if services/hpas have changes
- fix: integrate kubescore check `horizontalpodautoscaler-replicas`

## v2.5.6

- Update dependencies

## v2.5.5

- use TargetEnrichmentRule Matcher Regex for copying k8s.label.* to container (exclude k8s.label.topology.*) (needs platform version >= 2.0.0 and agent version >= 2.0.2)

## v2.5.4

- Crash Loop Attack: validate specified container name with spec
- Crash Loop Attack: ignore when to be killed container is already gone
- Renamed attribute `k8s.deployment.replicas` to `k8s.specification.replicas`
- Update dependencies
- Add attributes `k8s.label.topology.kubernetes.io/zone`, `k8s.label.topology.kubernetes.io/region`, `k8s.label.node.kubernetes.io/instance-type`, `k8s.label.kubernetes.io/os` and `k8s.label.kubernetes.io/arch` to container, host, k8s-container, k8s-deplyoment, k8s-statefulset and k8s-daemonset

## v2.5.3

- Update extension-kit dependency to prevent a concurrent map write error

## v2.5.2

- invalid

## v2.5.1

- Update dependencies

## v2.5.0

- Discoveries added
  - pods
  - daemonsets
  - statefulsets
  - nodes
- Attack 'Delete Pod' added - :exclamation: Requires new permission `delete` for `pods` resources
- Attack 'Drain node' added - :exclamation: Requires new permission `create` for `pods/eviction` resources and `patch` for `nodes` resources
- Attack 'Taint node' added - :exclamation: Requires new permission `patch` for `nodes` resources
- Attack 'Scale Deployment' added - :exclamation: Requires new permission  `get`, `update` and `patch` for `deployments/scale` resources
- Attack 'Scale StatefulSet' added - :exclamation: Requires new permission `get`, `update` and `patch` for `statefulsets/scale` resources
- Attack 'Cause Crash Loop' added - :exclamation: Requires new permission `create` for `pod/exec` resources
- Added options to check if a pod count increased or decreased to the existing pod count check action
- Performance - Add hostnames to `kubernetes-deployment` during discovery instead of adding it via enrichment rule
- Performance - Enrich hosts via `kubernetes-node` instead of frequent enrichments via `kubernetes-container`
- Added `pprof` endpoints for debugging purposes
- Memory optimizations
- Removed the attribute `k8s.container.ready` as this causes unnecessary enrichment noise
- Added additional attributes to support advice / weakspots - :exclamation: Requires new permission `get`, `list`, and `watch` for `horizontalpodautoscalers` resources

## v2.4.2

- Possibility to exclude attributes from discovery

## v2.4.1

- fix k8s.service.name attribute incorrect for containers in multiple services

## v2.4.0

- `kubernetes-container` are handled as enrichment data and not as targets anymore. (This requires at least agent 1.0.92 and platform 1.0.79)

## v2.3.6

- fix node count check config parsing

## v2.3.5

- update dependencies

## v2.3.4

- ignore container with label `steadybit.com.discovery-disabled"="true"` during discovery

## v2.3.3

- migration to new unified steadybit actionIds and targetTypes
- ignore all labeled deployments and containers from discovery

## v2.3.2

- fix node count check config parsing

## v2.3.1

- update dependencies

## v2.3.0

- Read only file system

## v2.2.0

- Code refactorings

## v2.1.1

- Kubernetes Event Log will now listen to a stop method and send the last messages before exiting

## v2.1.0

 - Kubernetes Event Log and Pod Metrics will need a cluster-selection to support multiple kubernetes clusters

## v2.0.0

 - Added Discoveries for Deployments and Container
 - Added Pod Count Check and Node Count check
 - Added Pod Count Metrics and Event Logs

## v1.3.0

 - Support creation of a TLS server through the environment variables `STEADYBIT_EXTENSION_TLS_SERVER_CERT` and `STEADYBIT_EXTENSION_TLS_SERVER_KEY`. Both environment variables must refer to files containing the certificate and key in PEM format.
 - Support mutual TLS through the environment variable `STEADYBIT_EXTENSION_TLS_CLIENT_CAS`. The environment must refer to a comma-separated list of files containing allowed clients' CA certificates in PEM format.

## v1.2.0

 - Support for the `STEADYBIT_LOG_FORMAT` env variable. When set to `json`, extensions will log JSON lines to stderr.

## v1.1.1

 - Rollout readiness check always fails when a timeout is specified.

## v1.1.0

 - upgrade `extension-kit` to support additional debugging log output.

## v1.0.0

 - Initial release
