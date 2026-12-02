package kubepose_test

import (
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/middle-management/kubepose"
	corev1 "k8s.io/api/core/v1"
)

func statefulAnnotations(extra map[string]string) map[string]string {
	annotations := map[string]string{kubepose.WorkloadTypeAnnotationKey: "statefulset"}
	for k, v := range extra {
		annotations[k] = v
	}
	return annotations
}

func namedVolume(name, target string) types.ServiceVolumeConfig {
	return types.ServiceVolumeConfig{
		Type:   types.VolumeTypeVolume,
		Source: name,
		Target: target,
		Volume: &types.ServiceVolumeVolume{},
	}
}

func TestConvertStatefulSetValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		project *types.Project
		wantErr string
	}{
		{
			name: "unknown workload type",
			project: projectWith(types.ServiceConfig{
				Name:    "db",
				Restart: "always",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: map[string]string{
					kubepose.WorkloadTypeAnnotationKey: "replicaset",
				}},
			}),
			wantErr: `unsupported kubepose.workload.type "replicaset"`,
		},
		{
			name: "combined with cronjob schedule",
			project: projectWith(types.ServiceConfig{
				Name:    "db",
				Restart: "always",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(map[string]string{
					kubepose.CronJobScheduleAnnotationKey: "0 * * * *",
				})},
			}),
			wantErr: "cannot be combined with " + kubepose.CronJobScheduleAnnotationKey,
		},
		{
			name: "combined with global mode",
			project: projectWith(types.ServiceConfig{
				Name:          "db",
				Restart:       "always",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(nil)},
				Deploy:        &types.DeployConfig{Mode: "global"},
			}),
			wantErr: "deploy.mode: global",
		},
		{
			name: "combined with an HPA",
			project: projectWith(types.ServiceConfig{
				Name:    "db",
				Restart: "always",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(map[string]string{
					kubepose.HpaMaxReplicasAnnotationKey: "3",
				})},
				Deploy: &types.DeployConfig{Resources: types.Resources{Reservations: &types.Resource{NanoCPUs: 1}}},
			}),
			wantErr: kubepose.HpaMaxReplicasAnnotationKey + " cannot be combined with",
		},
		{
			name: "without restart always",
			project: projectWith(types.ServiceConfig{
				Name:          "db",
				Restart:       "no",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(nil)},
			}),
			wantErr: "requires restart: always",
		},
		{
			name: "on an init container service",
			project: projectWith(types.ServiceConfig{
				Name:    "db",
				Restart: "always",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(map[string]string{
					kubepose.ContainerTypeAnnotationKey: "init",
				})},
			}),
			wantErr: "has no effect on an init container",
		},
		{
			name: "start-first update order",
			project: projectWith(types.ServiceConfig{
				Name:          "db",
				Restart:       "always",
				ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(nil)},
				Deploy:        &types.DeployConfig{UpdateConfig: &types.UpdateConfig{Order: "start-first"}},
			}),
			wantErr: "start-first is not supported",
		},
		{
			name: "group members disagree on the workload type",
			project: &types.Project{Services: types.Services{
				"db": {
					Name:    "db",
					Restart: "always",
					ContainerSpec: types.ContainerSpec{Image: "alpine", Annotations: statefulAnnotations(map[string]string{
						kubepose.ServiceGroupAnnotationKey: "app",
					})},
				},
				"web": {
					Name:    "web",
					Restart: "always",
					ContainerSpec: types.ContainerSpec{Image: "nginx", Annotations: map[string]string{
						kubepose.ServiceGroupAnnotationKey: "app",
					}},
				},
			}},
			wantErr: `group "app": services "db" and "web" disagree on ` + kubepose.WorkloadTypeAnnotationKey,
		},
		{
			name: "named volume shared with a Deployment",
			project: &types.Project{
				Services: types.Services{
					"db": {
						Name:          "db",
						Restart:       "always",
						ContainerSpec: types.ContainerSpec{Volumes: []types.ServiceVolumeConfig{namedVolume("data", "/data")}, Image: "alpine", Annotations: statefulAnnotations(nil)},
					},
					"backup": {
						Name:          "backup",
						Restart:       "always",
						ContainerSpec: types.ContainerSpec{Volumes: []types.ServiceVolumeConfig{namedVolume("data", "/backup")}, Image: "alpine"},
					},
				},
				Volumes: types.Volumes{"data": {}},
			},
			wantErr: `volume "data" is used by StatefulSet "db" and shared with other workloads (backup, db)`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := kubepose.Transformer{}.Convert(tc.project)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}

func TestConvertStatefulSet(t *testing.T) {
	t.Parallel()

	t.Run("group members share the volume claim template and the merged ports", func(t *testing.T) {
		t.Parallel()
		// The sidecar contributes the ports and is converted after the app
		// service, so the governing Service must be chosen at the end.
		project := &types.Project{
			Services: types.Services{
				"app": {
					Name:    "app",
					Restart: "always",
					ContainerSpec: types.ContainerSpec{Volumes: []types.ServiceVolumeConfig{namedVolume("data", "/data")}, Image: "alpine", Annotations: statefulAnnotations(map[string]string{
						kubepose.ServiceGroupAnnotationKey: "pod",
					})},
				},
				"proxy": {
					Name:    "proxy",
					Restart: "always",
					ContainerSpec: types.ContainerSpec{Volumes: []types.ServiceVolumeConfig{namedVolume("data", "/usr/share/nginx/html")}, Image: "nginx", Annotations: statefulAnnotations(map[string]string{
						kubepose.ServiceGroupAnnotationKey: "pod",
					})},
					WorkloadSpec: types.WorkloadSpec{Ports: []types.ServicePortConfig{{Target: 80, Published: "8080", Protocol: "tcp"}}},
				},
			},
			Volumes: types.Volumes{"data": {}},
		}
		resources, err := kubepose.Transformer{}.Convert(project)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(resources.Deployments) != 0 || len(resources.StatefulSets) != 1 {
			t.Fatalf("expected one StatefulSet and no Deployments, got %d and %d", len(resources.StatefulSets), len(resources.Deployments))
		}
		s := resources.StatefulSets[0]
		if len(s.Spec.VolumeClaimTemplates) != 1 || s.Spec.VolumeClaimTemplates[0].Name != "data" {
			t.Fatalf("expected one volumeClaimTemplate named data, got %+v", s.Spec.VolumeClaimTemplates)
		}
		if len(s.Spec.Template.Spec.Volumes) != 0 {
			t.Fatalf("expected the PVC pod volume to be replaced by the template, got %+v", s.Spec.Template.Spec.Volumes)
		}
		for _, c := range s.Spec.Template.Spec.Containers {
			if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].Name != "data" {
				t.Fatalf("container %s: expected a mount of data, got %+v", c.Name, c.VolumeMounts)
			}
		}
		if len(resources.PersistentVolumeClaims) != 0 {
			t.Fatalf("expected the standalone PVC to be dropped, got %d", len(resources.PersistentVolumeClaims))
		}
		if s.Spec.ServiceName != "pod-headless" {
			t.Fatalf("expected serviceName pod-headless, got %q", s.Spec.ServiceName)
		}
		services := map[string]*corev1.Service{}
		for _, svc := range resources.Services {
			services[svc.Name] = svc
		}
		if svc := services["pod"]; svc == nil || svc.Spec.ClusterIP == corev1.ClusterIPNone {
			t.Fatalf("expected a ClusterIP Service named pod, got %+v", svc)
		}
		if svc := services["pod-headless"]; svc == nil || svc.Spec.ClusterIP != corev1.ClusterIPNone || len(svc.Spec.Ports) != 1 {
			t.Fatalf("expected a headless Service pod-headless with the merged port, got %+v", svc)
		}
	})

	t.Run("host path volumes stay pod volumes", func(t *testing.T) {
		t.Parallel()
		project := &types.Project{
			Services: types.Services{
				"db": {
					Name:          "db",
					Restart:       "always",
					ContainerSpec: types.ContainerSpec{Volumes: []types.ServiceVolumeConfig{namedVolume("host", "/host")}, Image: "alpine", Annotations: statefulAnnotations(nil)},
				},
				// Sharing a host path is not per-replica storage, so it is allowed.
				"web": {
					Name:          "web",
					Restart:       "always",
					ContainerSpec: types.ContainerSpec{Volumes: []types.ServiceVolumeConfig{namedVolume("host", "/host")}, Image: "nginx"},
				},
			},
			Volumes: types.Volumes{"host": {Labels: types.Labels{kubepose.VolumeHostPathLabelKey: "/mnt/host"}}},
		}
		resources, err := kubepose.Transformer{}.Convert(project)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := resources.StatefulSets[0]
		if len(s.Spec.VolumeClaimTemplates) != 0 {
			t.Fatalf("expected no volumeClaimTemplates, got %+v", s.Spec.VolumeClaimTemplates)
		}
		if v := s.Spec.Template.Spec.Volumes; len(v) != 1 || v[0].HostPath == nil {
			t.Fatalf("expected the hostPath pod volume to remain, got %+v", v)
		}
		if s.Spec.ServiceName != "db" {
			t.Fatalf("expected the portless headless Service db to govern, got %q", s.Spec.ServiceName)
		}
	})
}
