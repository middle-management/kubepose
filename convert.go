package kubepose

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	corev1 "k8s.io/api/core/v1"
)

type Transformer struct {
	Annotations map[string]string
	Labels      map[string]string
}

func (t Transformer) Convert(project *types.Project) (*Resources, error) {
	for _, name := range project.ServiceNames() {
		if err := validateService(project.Services[name]); err != nil {
			return nil, fmt.Errorf("service %q: %w", name, err)
		}
	}
	if err := validateStatefulSetVolumes(project); err != nil {
		return nil, err
	}

	resources := &Resources{}

	secretMappings, err := t.processSecrets(project, resources)
	if err != nil {
		return nil, fmt.Errorf("error processing secrets: %w", err)
	}

	configMappings, err := t.processConfigs(project, resources)
	if err != nil {
		return nil, fmt.Errorf("error processing configs: %w", err)
	}

	volumeMappings, err := t.processVolumes(project, resources)
	if err != nil {
		return nil, fmt.Errorf("error processing volumes: %w", err)
	}

	// Create a map to track created service accounts to avoid duplicates
	createdServiceAccounts := make(map[string]bool)

	// Process service accounts first
	for _, service := range project.Services {
		if saName, ok := service.Annotations[ServiceAccountNameAnnotationKey]; ok && saName != "" {
			if !createdServiceAccounts[saName] {
				resources.ServiceAccounts = append(resources.ServiceAccounts,
					t.createServiceAccount(saName, service))
				createdServiceAccounts[saName] = true
			}
		}
	}

	// Group services by kubepose.service.group
	groups := make(map[string][]types.ServiceConfig)
	for _, service := range project.Services {
		// Handle standalone pods (non-Always restart policy)
		if _, isCronJob := service.Annotations[CronJobScheduleAnnotationKey]; !isCronJob && getRestartPolicy(service) != corev1.RestartPolicyAlways {
			pod := t.createPod(service)
			pod.Spec.InitContainers = t.createPreStartContainers(service)
			pod.Spec.Containers = []corev1.Container{t.createContainer(service)}
			t.updatePodSpecWithSecrets(&pod.Spec, service, secretMappings)
			t.updatePodSpecWithConfigs(&pod.Spec, service, configMappings)
			t.updatePodSpecWithVolumes(&pod.Spec, service, volumeMappings, resources)
			inheritPreStartVolumeMounts(&pod.Spec, service)
			resources.Pods = append(resources.Pods, pod)
			continue
		}

		groupName := service.Annotations[ServiceGroupAnnotationKey]
		if groupName == "" {
			groupName = service.Name // Use service name as group if not specified
		}
		groups[groupName] = append(groups[groupName], service)
	}

	var groupNames []string
	for groupName := range groups {
		groupNames = append(groupNames, groupName)
	}
	sort.Strings(groupNames)

	// Process groups in sorted order
	for _, groupName := range groupNames {
		services := groups[groupName]

		// Find main services (not init)
		var appServices, initServices []types.ServiceConfig
		for _, svc := range services {
			if svc.Annotations[ContainerTypeAnnotationKey] == "init" {
				initServices = append(initServices, svc)
			} else {
				appServices = append(appServices, svc)
			}
		}

		if len(appServices) == 0 {
			if len(initServices) > 0 {
				return nil, fmt.Errorf("group %q contains only %s: init services, which would silently produce nothing; a sidecar needs an app service in its group", groupName, ContainerTypeAnnotationKey)
			}
			continue
		}

		// Sort services by name for consistent ordering
		sort.Slice(appServices, func(i, j int) bool {
			return appServices[i].Name < appServices[j].Name
		})
		sort.Slice(initServices, func(i, j int) bool {
			return initServices[i].Name < initServices[j].Name
		})

		// Every app member becomes the same workload, so they must agree on
		// its kind; otherwise one would emit a Deployment and another a
		// StatefulSet under the same name.
		for _, svc := range appServices[1:] {
			if isStatefulSet(svc) != isStatefulSet(appServices[0]) {
				return nil, fmt.Errorf("group %q: services %q and %q disagree on %s; set it on every app service in the group", groupName, appServices[0].Name, svc.Name, WorkloadTypeAnnotationKey)
			}
		}

		for _, service := range appServices {
			var podSpec *corev1.PodSpec
			if _, ok := service.Annotations[CronJobScheduleAnnotationKey]; ok {
				cj := t.createCronJob(resources, service)
				podSpec = &cj.Spec.JobTemplate.Spec.Template.Spec
			} else if service.Deploy != nil && service.Deploy.Mode == "global" {
				ds := t.createDaemonSet(resources, service)
				podSpec = &ds.Spec.Template.Spec
			} else if isStatefulSet(service) {
				s := t.createStatefulSet(resources, service)
				podSpec = &s.Spec.Template.Spec
			} else {
				deploy := t.createDeployment(resources, service)
				podSpec = &deploy.Spec.Template.Spec
				if hasHorizontalPodAutoscaler(service) {
					// The HPA owns the replica count; a pinned spec.replicas
					// would reset its chosen scale on every apply. Cleared
					// here rather than in createDeployment so it also covers
					// a grouped service whose Deployment was created first
					// by another member.
					deploy.Spec.Replicas = nil
					t.createHorizontalPodAutoscaler(resources, service)
				}
			}
			t.addContainersToSpec(podSpec, appServices, initServices)
			for _, svc := range append(appServices, initServices...) {
				t.updatePodSpecWithSecrets(podSpec, svc, secretMappings)
				t.updatePodSpecWithConfigs(podSpec, svc, configMappings)
				t.updatePodSpecWithVolumes(podSpec, svc, volumeMappings, resources)
			}
			for _, svc := range append(appServices, initServices...) {
				inheritPreStartVolumeMounts(podSpec, svc)
			}
			removeDuplicateVolumeMounts(podSpec.Containers)
			removeDuplicateVolumeMounts(podSpec.InitContainers)

			// Every long-running service gets a Kubernetes Service so it is
			// resolvable by name like in local compose (headless when it
			// declares no ports). CronJob pods are short-lived, so they only
			// get one when they declare ports.
			_, isCronJob := service.Annotations[CronJobScheduleAnnotationKey]
			if len(service.Ports) > 0 || len(service.Expose) > 0 || !isCronJob {
				svc := t.createService(service)
				var existing *corev1.Service
				for _, s := range resources.Services {
					if s.ObjectMeta.Name == svc.ObjectMeta.Name {
						existing = s
						break
					}
				}
				if existing != nil {
					// Another group member created the Service first; fold in
					// this member's ports so declaration order doesn't matter.
					mergeServicePorts(existing, svc.Spec.Ports)
				} else {
					resources.Services = append(resources.Services, svc)
					if _, ok := service.Annotations[ServiceExposeAnnotationKey]; ok {
						ingress := t.createIngress(service)
						if ingress == nil {
							continue
						}
						resources.Ingresses = append(resources.Ingresses, ingress)
					}
				}
			}
		}
	}

	t.finalizeStatefulSets(resources)

	return resources, nil
}

// validateService rejects service configurations that the converter cannot
// faithfully translate. Failing fast here keeps the rest of the conversion
// pipeline panic-free.
func validateService(service types.ServiceConfig) error {
	if service.HealthCheck != nil && len(service.HealthCheck.Test) > 0 {
		switch service.HealthCheck.Test[0] {
		case "CMD-SHELL", "CMD":
			if len(service.HealthCheck.Test) < 2 {
				return fmt.Errorf("healthcheck test %q requires a command (the probe would be rejected by Kubernetes on apply)", service.HealthCheck.Test[0])
			}
		case "NONE":
		default:
			return fmt.Errorf("unsupported healthcheck test type %q (expected CMD, CMD-SHELL, or NONE)", service.HealthCheck.Test[0])
		}
	}
	for _, port := range service.Ports {
		if port.Published == "" {
			continue
		}
		if _, err := strconv.Atoi(port.Published); err != nil {
			return fmt.Errorf("invalid published port %q: only single numeric ports are supported", port.Published)
		}
	}
	for _, e := range service.Expose {
		target, _, _ := strings.Cut(e, "/")
		if _, err := strconv.Atoi(target); err != nil {
			return fmt.Errorf(`invalid expose entry %q: only "port" or "port/protocol" is supported`, e)
		}
	}
	// Named users and groups resolve against the image's /etc/passwd locally
	// but cannot be mapped to Kubernetes securityContext IDs; silently
	// running as a different user than compose would is not acceptable.
	if err := validateNumericUserGroup(service.User); err != nil {
		return err
	}
	for _, g := range service.GroupAdd {
		if _, err := strconv.ParseInt(g, 10, 64); err != nil {
			return fmt.Errorf("group_add %q: only numeric group IDs are supported on Kubernetes", g)
		}
	}
	for i, hook := range service.PreStart {
		if err := validateNumericUserGroup(hook.User); err != nil {
			return fmt.Errorf("pre_start hook %d: %w", i, err)
		}
	}
	for _, event := range []struct {
		name  string
		hooks []types.ServiceHook
	}{
		{"post_start", service.PostStart},
		{"pre_stop", service.PreStop},
	} {
		for i, hook := range event.hooks {
			if err := validateLifecycleHook(service, event.name, i, hook); err != nil {
				return err
			}
		}
	}
	if schedule, ok := service.Annotations[CronJobScheduleAnnotationKey]; ok && schedule == "" {
		return fmt.Errorf("%s must not be empty", CronJobScheduleAnnotationKey)
	}
	// An init-typed service exists to become a native sidecar: an
	// initContainers entry with container-level restartPolicy Always.
	// Kubernetes forbids any other restartPolicy on init containers, so a
	// run-once variant of this annotation could not carry the restart value
	// anyway — pre_start hooks are the supported spelling for run-once work.
	// restart: always must be explicit: compose's default is no restart
	// (run-once), so silently promoting an unset value to a restart-forever
	// sidecar would diverge from what compose runs locally. The extra
	// getRestartPolicy check rejects a conflicting deploy.restart_policy.
	if service.Annotations[ContainerTypeAnnotationKey] == "init" {
		if !strings.EqualFold(service.Restart, "always") || getRestartPolicy(service) != corev1.RestartPolicyAlways {
			return fmt.Errorf("%s: init requires explicit restart: always (it becomes a sidecar container); use pre_start hooks for run-once init containers", ContainerTypeAnnotationKey)
		}
	}
	// Reject HPA annotations on the two service shapes that never reach the
	// Deployment branch in Convert; they would otherwise be silent no-ops.
	// Checked here (not in validateHpaAnnotations) to keep getRestartPolicy
	// and corev1 usage in the file that already imports them.
	if _, hasHpa := service.Annotations[HpaMaxReplicasAnnotationKey]; hasHpa {
		if service.Annotations[ContainerTypeAnnotationKey] == "init" {
			return fmt.Errorf("%s has no effect on an init container service", HpaMaxReplicasAnnotationKey)
		}
		if getRestartPolicy(service) != corev1.RestartPolicyAlways {
			return fmt.Errorf("%s requires restart: always (the service converts to a standalone Pod, which cannot be autoscaled)", HpaMaxReplicasAnnotationKey)
		}
	}
	if err := validateStatefulSetService(service); err != nil {
		return err
	}
	return validateHpaAnnotations(service)
}

// getServiceName returns the kubernetes resource name for a compose service:
// the explicit group annotation if set, otherwise the service name itself.
func getServiceName(service types.ServiceConfig) string {
	if name := service.Annotations[ServiceGroupAnnotationKey]; name != "" {
		return name
	}
	return service.Name
}

// validateLifecycleHook rejects post_start and pre_stop hooks that a Kubernetes
// lifecycle handler cannot honor. A pre_start hook becomes its own init
// container and can therefore pick its own user and privileges; these hooks
// instead run inside the already-created service container, whose user and
// privileges are fixed when it is created and cannot be changed from the
// inside. Honoring them would need su/runuser to exist in the image and the
// container to already be privileged enough to switch - so the hook would
// quietly run as the wrong user, or not at all, instead of as compose runs it.
func validateLifecycleHook(service types.ServiceConfig, name string, index int, hook types.ServiceHook) error {
	if len(hook.Command) == 0 {
		return fmt.Errorf("%s hook %d requires a command (the lifecycle handler would be rejected by Kubernetes on apply)", name, index)
	}
	if hook.Privileged {
		return fmt.Errorf("%s hook %d: privileged is not supported; the hook runs inside the service container, whose privileges are fixed when it is created", name, index)
	}
	// An unset user means "run as the container's user", which is what the
	// lifecycle handler does anyway.
	if hook.User != "" && hook.User != service.User {
		if service.User == "" {
			return fmt.Errorf("%s hook %d: user %q is not supported; the hook runs inside the service container, which cannot switch user from the inside, and the service declares no user of its own", name, index, hook.User)
		}
		return fmt.Errorf("%s hook %d: user %q is not supported; the hook runs inside the service container, so only the service user %q can be used", name, index, hook.User, service.User)
	}
	return nil
}

func mergeMaps(maps ...map[string]string) map[string]string {
	merged := make(map[string]string)
	for _, m := range maps {
		for k, v := range m {
			merged[k] = v
		}
	}
	return merged
}

// escapeEnvs protects text that compose-go has already interpolated: any
// remaining "$" is literal and belongs to the container's shell, so it must
// survive kubelet's own $(VAR) and $$ expansion unchanged.
func escapeEnvs(input []string) []string {
	var args []string
	for _, arg := range input {
		var b strings.Builder
		for i := 0; i < len(arg); i++ {
			b.WriteByte(arg[i])
			if arg[i] == '$' && i+1 < len(arg) && (arg[i+1] == '$' || arg[i+1] == '(') {
				b.WriteByte('$')
			}
		}
		args = append(args, b.String())
	}
	return args
}
