package kubepose

import (
	"fmt"
	"sort"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
)

// workloadTypeStatefulSet is the kubepose.workload.type value that turns a
// service into a StatefulSet.
const workloadTypeStatefulSet = "statefulset"

// headlessServiceSuffix names the extra headless Service that governs a
// StatefulSet whose regular Service has a ClusterIP (i.e. declares ports).
const headlessServiceSuffix = "-headless"

func isStatefulSet(service types.ServiceConfig) bool {
	return service.Annotations[WorkloadTypeAnnotationKey] == workloadTypeStatefulSet
}

func (t Transformer) createStatefulSet(resources *Resources, service types.ServiceConfig) *appsv1.StatefulSet {
	serviceName := getServiceName(service)

	for _, s := range resources.StatefulSets {
		if s.ObjectMeta.Name == serviceName {
			return s
		}
	}

	var replicas *int32
	if service.Deploy != nil && service.Deploy.Replicas != nil {
		replicas = ptr.To(int32(*service.Deploy.Replicas))
	}

	s := &appsv1.StatefulSet{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "apps/v1",
			Kind:       "StatefulSet",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:        serviceName,
			Annotations: mergeMaps(service.Annotations, t.Annotations),
			Labels:      mergeMaps(service.Labels, t.Labels),
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       replicas,
			UpdateStrategy: getStatefulSetUpdateStrategy(service),
			Selector: &metav1.LabelSelector{
				MatchLabels: getMatchLabels(service),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Annotations: mergeMaps(service.Annotations, t.Annotations),
					Labels: mergeMaps(service.Labels, map[string]string{
						AppSelectorLabelKey: serviceName,
					}),
				},
				Spec: t.createPodSpec(service),
			},
		},
	}
	resources.StatefulSets = append(resources.StatefulSets, s)
	return s
}

// getStatefulSetUpdateStrategy maps compose update_config onto a StatefulSet
// rolling update. A StatefulSet always stops a pod before starting its
// replacement, which is compose's stop-first order; start-first is rejected in
// validateService. parallelism maps to maxUnavailable, which the API server
// only honors where the MaxUnavailableStatefulSet feature is enabled;
// elsewhere pods are replaced one at a time.
func getStatefulSetUpdateStrategy(service types.ServiceConfig) appsv1.StatefulSetUpdateStrategy {
	if service.Deploy == nil || service.Deploy.UpdateConfig == nil || service.Deploy.UpdateConfig.Parallelism == nil {
		return appsv1.StatefulSetUpdateStrategy{}
	}
	return appsv1.StatefulSetUpdateStrategy{
		Type: appsv1.RollingUpdateStatefulSetStrategyType,
		RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{
			MaxUnavailable: ptr.To(intstr.FromInt32(int32(*service.Deploy.UpdateConfig.Parallelism))),
		},
	}
}

// finalizeStatefulSets runs once every workload has been built. Running it
// earlier would not work for groups: each member re-adds the pod volumes and
// merges its ports into the Service, so neither is final until the end.
//
// It gives each StatefulSet one PVC per replica by turning its named-volume
// claims into volumeClaimTemplates (and dropping the shared PVC that
// processVolumes created), and points spec.serviceName at a headless Service
// so every replica gets a stable DNS name (<name>-0.<service>).
func (t Transformer) finalizeStatefulSets(resources *Resources) {
	templated := make(map[string]bool)
	for _, s := range resources.StatefulSets {
		podSpec := &s.Spec.Template.Spec
		var volumes []corev1.Volume
		for _, v := range podSpec.Volumes {
			pvc := findPersistentVolumeClaim(resources, v.PersistentVolumeClaim)
			if pvc == nil {
				volumes = append(volumes, v)
				continue
			}
			// The template is named after the pod volume so the existing
			// volumeMounts resolve to it unchanged.
			s.Spec.VolumeClaimTemplates = append(s.Spec.VolumeClaimTemplates, corev1.PersistentVolumeClaim{
				ObjectMeta: metav1.ObjectMeta{
					Name:        v.Name,
					Annotations: pvc.Annotations,
					Labels:      pvc.Labels,
				},
				Spec: *pvc.Spec.DeepCopy(),
			})
			templated[pvc.Name] = true
		}
		podSpec.Volumes = volumes

		s.Spec.ServiceName = t.governingServiceName(resources, s)
	}

	if len(templated) == 0 {
		return
	}
	var pvcs []*corev1.PersistentVolumeClaim
	for _, pvc := range resources.PersistentVolumeClaims {
		if !templated[pvc.Name] {
			pvcs = append(pvcs, pvc)
		}
	}
	resources.PersistentVolumeClaims = pvcs
}

func findPersistentVolumeClaim(resources *Resources, source *corev1.PersistentVolumeClaimVolumeSource) *corev1.PersistentVolumeClaim {
	if source == nil {
		return nil
	}
	for _, pvc := range resources.PersistentVolumeClaims {
		if pvc.Name == source.ClaimName {
			return pvc
		}
	}
	return nil
}

// governingServiceName returns the headless Service that gives a
// StatefulSet's pods their per-replica DNS names. Convert has already created
// a Service for every StatefulSet; when it is headless (no ports) it is reused.
// Otherwise it stays a ClusterIP Service, so the published-to-target port
// mapping and load balancing keep working, and an extra <name>-headless
// Service with the same selector and ports governs the StatefulSet.
func (t Transformer) governingServiceName(resources *Resources, s *appsv1.StatefulSet) string {
	var main *corev1.Service
	for _, svc := range resources.Services {
		if svc.Name == s.Name {
			main = svc
			break
		}
	}
	if main == nil {
		// Not reachable from Convert, which always creates the Service; keep
		// the StatefulSet valid regardless.
		return s.Name
	}
	if main.Spec.ClusterIP == corev1.ClusterIPNone {
		return main.Name
	}
	headless := main.DeepCopy()
	headless.Name = main.Name + headlessServiceSuffix
	headless.Spec.ClusterIP = corev1.ClusterIPNone
	resources.Services = append(resources.Services, headless)
	return headless.Name
}

// validateStatefulSetService rejects service settings a StatefulSet cannot
// honor. Called from validateService.
func validateStatefulSetService(service types.ServiceConfig) error {
	value, ok := service.Annotations[WorkloadTypeAnnotationKey]
	if !ok {
		return nil
	}
	if value != workloadTypeStatefulSet {
		return fmt.Errorf("unsupported %s %q (supported: %s)", WorkloadTypeAnnotationKey, value, workloadTypeStatefulSet)
	}
	if service.Annotations[ContainerTypeAnnotationKey] == "init" {
		return fmt.Errorf("%s has no effect on an init container service; set it on the group's app services", WorkloadTypeAnnotationKey)
	}
	if _, isCronJob := service.Annotations[CronJobScheduleAnnotationKey]; isCronJob {
		return fmt.Errorf("%s: %s cannot be combined with %s", WorkloadTypeAnnotationKey, value, CronJobScheduleAnnotationKey)
	}
	if service.Deploy != nil && service.Deploy.Mode == "global" {
		return fmt.Errorf("%s: %s cannot be used with deploy.mode: global", WorkloadTypeAnnotationKey, value)
	}
	if _, hasHpa := service.Annotations[HpaMaxReplicasAnnotationKey]; hasHpa {
		return fmt.Errorf("%s cannot be combined with %s: %s (each replica owns its own volumes, so scaling is not a stateless decision)", HpaMaxReplicasAnnotationKey, WorkloadTypeAnnotationKey, value)
	}
	if getRestartPolicy(service) != corev1.RestartPolicyAlways {
		return fmt.Errorf("%s: %s requires restart: always (the service would otherwise convert to a standalone Pod)", WorkloadTypeAnnotationKey, value)
	}
	if service.Deploy != nil && service.Deploy.UpdateConfig != nil && service.Deploy.UpdateConfig.Order == "start-first" {
		return fmt.Errorf("update_config.order: start-first is not supported with %s: %s; a StatefulSet always stops a pod before starting its replacement", WorkloadTypeAnnotationKey, value)
	}
	return nil
}

// validateStatefulSetVolumes rejects named volumes that a StatefulSet shares
// with another workload. A StatefulSet gets one PVC per replica from a
// volumeClaimTemplate, so the other workload would silently stop seeing the
// StatefulSet's data. Services in the same group share a pod and therefore
// count as one workload.
func validateStatefulSetVolumes(project *types.Project) error {
	users := make(map[string]map[string]bool)
	statefulUser := make(map[string]string)
	for _, name := range project.ServiceNames() {
		service := project.Services[name]
		workload := getServiceName(service)
		if _, isCronJob := service.Annotations[CronJobScheduleAnnotationKey]; !isCronJob && getRestartPolicy(service) != corev1.RestartPolicyAlways {
			// Converted to a standalone Pod named after the service.
			workload = service.Name
		}
		for _, v := range service.Volumes {
			if v.Type != types.VolumeTypeVolume {
				continue
			}
			volume, ok := project.Volumes[v.Source]
			if !ok {
				continue
			}
			if _, isHostPath := volume.Labels[VolumeHostPathLabelKey]; isHostPath {
				continue
			}
			if users[v.Source] == nil {
				users[v.Source] = make(map[string]bool)
			}
			users[v.Source][workload] = true
			if isStatefulSet(service) {
				statefulUser[v.Source] = workload
			}
		}
	}

	var volumeNames []string
	for volumeName := range statefulUser {
		volumeNames = append(volumeNames, volumeName)
	}
	sort.Strings(volumeNames)
	for _, volumeName := range volumeNames {
		if len(users[volumeName]) < 2 {
			continue
		}
		var workloads []string
		for w := range users[volumeName] {
			workloads = append(workloads, w)
		}
		sort.Strings(workloads)
		return fmt.Errorf("volume %q is used by StatefulSet %q and shared with other workloads (%s); a StatefulSet gives each replica its own volume, so it cannot be shared", volumeName, statefulUser[volumeName], strings.Join(workloads, ", "))
	}
	return nil
}
