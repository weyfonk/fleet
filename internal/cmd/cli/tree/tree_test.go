package tree

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/rancher/fleet/pkg/apis/fleet.cattle.io/v1alpha1"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	fakedyn "k8s.io/client-go/dynamic/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func newWorkload(kind, namespace, name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "fleet.cattle.io/v1alpha1",
		"kind":       kind,
		"metadata": map[string]any{
			"namespace": namespace,
			"name":      name,
		},
	}}
}

func TestGetDeps_NoBundles(t *testing.T) {
	tests := []struct {
		name string
		kind string
	}{
		{name: "gitrepo", kind: "GitRepo"},
		{name: "helmop", kind: "HelmOp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := v1alpha1.AddToScheme(scheme); err != nil {
				t.Fatalf("failed to add fleet types to scheme: %v", err)
			}

			c := fake.NewClientBuilder().WithScheme(scheme).Build()
			d := fakedyn.NewSimpleDynamicClient(scheme)

			_, err := getDeps(context.Background(), c, d, newWorkload(tt.kind, "fleet-local", "my-workload"))
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}
}

func TestGetDeps_HelmOpUsesHelmOpLabel(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add fleet types to scheme: %v", err)
	}

	repoLabelBundle := &v1alpha1.Bundle{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "repo-label-bundle",
			Namespace: "fleet-local",
			Labels:    map[string]string{v1alpha1.RepoLabel: "my-gitrepo"},
		},
	}
	helmOpLabelBundle := &v1alpha1.Bundle{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "helmop-label-bundle",
			Namespace: "fleet-local",
			Labels:    map[string]string{v1alpha1.HelmOpLabel: "my-helmop"},
		},
	}

	content := &v1alpha1.Content{
		ObjectMeta: metav1.ObjectMeta{
			Name: "s-ca3d163bab055381827226140568f3bef7eaac187cebd76878e0b63e9e442",
		},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(repoLabelBundle, helmOpLabelBundle, content).Build()
	d := fakedyn.NewSimpleDynamicClient(scheme)

	tree, err := getDeps(context.Background(), c, d, newWorkload("HelmOp", "fleet-local", "my-helmop"))
	if err != nil {
		t.Fatalf("getDeps failed: %v", err)
	}

	if tree.Kind != "HelmOp" {
		t.Errorf("expected root kind HelmOp, got %q", tree.Kind)
	}
	if len(tree.Children) != 1 {
		t.Fatalf("expected 1 child bundle, got %d", len(tree.Children))
	}
	if tree.Children[0].Name != helmOpLabelBundle.Name {
		t.Errorf("expected bundle %q, got %q", helmOpLabelBundle.Name, tree.Children[0].Name)
	}
}

func TestGetDeps_OwnedResources(t *testing.T) {
	const (
		workloadNamespace = "fleet-default"
		workloadName      = "my-workload"
		bundleName        = "my-bundle"
		clusterName       = "my-cluster"
		clusterNamespace  = "cluster-ns"
		bundleDepName     = "my-bundle-cluster"
		secretName        = "my-registry-secret"
		cmName            = "my-config-map"
	)

	tests := []struct {
		name       string
		kind       string
		label      string
		secretType corev1.SecretType
	}{
		{
			name:       "gitrepo downstream secret",
			kind:       "GitRepo",
			label:      v1alpha1.RepoLabel,
			secretType: corev1.SecretTypeDockerConfigJson,
		},
		{
			name:       "helmop downstream secret",
			kind:       "HelmOp",
			label:      v1alpha1.HelmOpLabel,
			secretType: corev1.SecretType(v1alpha1.SecretTypeHelmOpsAccess),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := v1alpha1.AddToScheme(scheme); err != nil {
				t.Fatalf("failed to add fleet types to scheme: %v", err)
			}
			if err := corev1.AddToScheme(scheme); err != nil {
				t.Fatalf("failed to add core types to scheme: %v", err)
			}

			bundle := &v1alpha1.Bundle{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bundleName,
					Namespace: workloadNamespace,
					Labels:    map[string]string{tt.label: workloadName},
				},
				Spec: v1alpha1.BundleSpec{
					BundleDeploymentOptions: v1alpha1.BundleDeploymentOptions{
						DownstreamResources: []v1alpha1.DownstreamResource{
							{Kind: "Secret", Name: secretName},
							{Kind: "ConfigMap", Name: cmName},
						},
					},
					Targets:    []v1alpha1.BundleTarget{{ClusterName: clusterName}},
					ContentsID: "manifest-id",
				},
			}
			cluster := &v1alpha1.Cluster{
				ObjectMeta: metav1.ObjectMeta{Name: clusterName, Namespace: workloadNamespace},
				Status:     v1alpha1.ClusterStatus{Namespace: clusterNamespace},
			}
			bd := &v1alpha1.BundleDeployment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bundleDepName,
					Namespace: clusterNamespace,
					Labels: map[string]string{
						v1alpha1.BundleLabel:          bundleName,
						v1alpha1.BundleNamespaceLabel: workloadNamespace,
					},
				},
			}

			secret := func(name string, ownerRef metav1.OwnerReference, secretType corev1.SecretType) *corev1.Secret {
				return &corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{
						Name:            name,
						Namespace:       clusterNamespace,
						OwnerReferences: []metav1.OwnerReference{ownerRef},
					},
					Type: secretType,
				}
			}
			ownedSecret := secret(secretName, metav1.OwnerReference{
				APIVersion: "fleet.cattle.io/v1alpha1",
				Kind:       "BundleDeployment",
				Name:       bundleDepName,
			}, tt.secretType)
			unownedSecret := secret("unowned-secret", metav1.OwnerReference{
				APIVersion: "fleet.cattle.io/v1alpha1",
				Kind:       "BundleDeployment",
				Name:       "other-bundle-deployment",
			}, corev1.SecretTypeOpaque)
			wrongKindSecret := secret("wrong-kind-secret", metav1.OwnerReference{
				APIVersion: "fleet.cattle.io/v1alpha1",
				Kind:       "Bundle",
				Name:       bundleDepName,
			}, corev1.SecretTypeOpaque)

			cm := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Name:      cmName,
					Namespace: clusterNamespace,
				},
			}

			c := fake.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(bundle, cluster, bd, ownedSecret, unownedSecret, wrongKindSecret).
				Build()
			d := fakedyn.NewSimpleDynamicClient(scheme, cm)

			got, err := getDeps(context.Background(), c, d, newWorkload(tt.kind, workloadNamespace, workloadName))
			if err != nil {
				t.Fatalf("getDeps failed: %v", err)
			}

			want := resourceTree{
				Name:      workloadName,
				Namespace: workloadNamespace,
				Kind:      tt.kind,
				Children: []*resourceTree{
					{
						Name:      bundleName,
						Namespace: workloadNamespace,
						Kind:      "bundle",
						Children: []*resourceTree{
							{
								Name:      bundleDepName,
								Namespace: clusterNamespace,
								Kind:      "bundledeployment",
								Children: []*resourceTree{
									{
										Name:      secretName,
										Namespace: clusterNamespace,
										Kind:      "secret",
										Type:      string(tt.secretType),
										Source:    "DownstreamResources",
									},
									{
										Name:      cmName,
										Namespace: clusterNamespace,
										Kind:      "configmap",
										Source:    "DownstreamResources",
									},
								},
							},
						},
					},
				},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected tree:\n%#v\nwant:\n%#v", got, want)
			}

			var buf bytes.Buffer
			output(&buf, got, "")
			wantOutput := fmt.Sprintf(
				"%s %s / %s\n"+
					"\tbundle %s / %s\n"+
					"\t\tbundledeployment %s / %s\n"+
					"\t\t\tsecret[%s] %s / %s (from: DownstreamResources)\n"+
					"\t\t\tconfigmap %s / %s (from: DownstreamResources)\n",
				tt.kind, workloadNamespace, workloadName,
				workloadNamespace, bundleName,
				clusterNamespace, bundleDepName,
				tt.secretType, clusterNamespace, secretName,
				clusterNamespace, cmName,
			)
			if buf.String() != wantOutput {
				t.Errorf("unexpected output:\n%q\nwant:\n%q", buf.String(), wantOutput)
			}
		})
	}
}

func newBundle(namespace, name string, labels map[string]string) *unstructured.Unstructured {
	bundle := newWorkload("Bundle", namespace, name)
	bundle.SetLabels(labels)
	_ = unstructured.SetNestedField(bundle.Object, "some-manifest-id", "spec", "contentsId")

	return bundle
}

func TestGetTrees(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("failed to add fleet types to scheme: %v", err)
	}

	d := fakedyn.NewSimpleDynamicClient(
		scheme,
		newWorkload("GitRepo", "my-namespace", "gitrepo-a"),
		newWorkload("GitRepo", "my-namespace", "gitrepo-b"),
		newWorkload("GitRepo", "other-namespace", "gitrepo-c"),
		newWorkload("HelmOp", "my-namespace", "helmop-a"),
		newBundle("my-namespace", "gitrepo-a-bundle", map[string]string{v1alpha1.RepoLabel: "gitrepo-a"}),
		newBundle("my-namespace", "helmop-a-bundle", map[string]string{v1alpha1.HelmOpLabel: "helmop-a"}),
		newBundle("my-namespace", "standalone-bundle", nil),
		newBundle("my-namespace", "agent-bundle", map[string]string{v1alpha1.InternalBundleLabel: "true"}),
	)
	c := fake.NewClientBuilder().WithScheme(scheme).Build()

	t.Run("returns a single named workload", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "gitrepo", "my-namespace", "gitrepo-a", false, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		if len(got) != 1 || got[0].Name != "gitrepo-a" {
			t.Errorf("expected only gitrepo-a, got %#v", got)
		}
	})

	t.Run("lists every workload of the type in the namespace when no name is given", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "gitrepo", "my-namespace", "", false, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		names := make([]string, 0, len(got))
		for i := range got {
			names = append(names, got[i].Name)
		}

		if len(names) != 2 || !contains(names, "gitrepo-a") || !contains(names, "gitrepo-b") {
			t.Errorf("expected gitrepo-a and gitrepo-b, got %v", names)
		}
	})

	t.Run("lists workloads across all namespaces when no namespace is given", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "gitrepo", "", "", false, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		names := make([]string, 0, len(got))
		for i := range got {
			names = append(names, got[i].Name)
		}

		if len(names) != 3 ||
			!contains(names, "gitrepo-a") ||
			!contains(names, "gitrepo-b") ||
			!contains(names, "gitrepo-c") {
			t.Errorf("expected gitrepo-a, gitrepo-b and gitrepo-c, got %v", names)
		}
	})

	t.Run("returns a named workload across all namespaces", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "gitrepo", "", "gitrepo-c", false, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		if len(got) != 1 || got[0].Name != "gitrepo-c" {
			t.Errorf("expected only gitrepo-c, got %#v", got)
		}
	})

	t.Run("returns an error for a missing named workload across all namespaces", func(t *testing.T) {
		_, err := getTrees(context.Background(), c, d, "gitrepo", "", "missing", false, false)
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
	})

	t.Run("returns an error for a missing named workload with an explicit type", func(t *testing.T) {
		_, err := getTrees(context.Background(), c, d, "gitrepo", "my-namespace", "missing", false, false)
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
	})

	t.Run("skips a missing named workload when all types are listed", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "gitrepo", "my-namespace", "missing", true, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		if len(got) != 0 {
			t.Errorf("expected no trees, got %#v", got)
		}
	})

	t.Run("skips bundles owned by GitRepos or HelmOps when all types are listed", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "bundle", "my-namespace", "", true, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		if len(got) != 2 ||
			!contains(treeNames(got), "standalone-bundle") ||
			!contains(treeNames(got), "agent-bundle") {
			t.Errorf("expected standalone-bundle and agent-bundle, got %#v", got)
		}
	})

	t.Run("does not skip owned bundles when the bundle type is explicit", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "bundle", "my-namespace", "", false, false)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		if len(got) != 4 {
			t.Errorf("expected 4 bundles, got %#v", got)
		}
	})

	t.Run("skips internal agent bundles when user bundles only is set", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "bundle", "my-namespace", "", false, true)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		names := treeNames(got)
		if contains(names, "agent-bundle") {
			t.Errorf("expected internal agent bundle to be skipped, got %v", names)
		}
		if len(names) != 3 {
			t.Errorf("expected 3 bundles, got %v", names)
		}
	})

	t.Run("skips a named internal agent bundle when user bundles only is set", func(t *testing.T) {
		got, err := getTrees(context.Background(), c, d, "bundle", "my-namespace", "agent-bundle", false, true)
		if err != nil {
			t.Fatalf("getTrees failed: %v", err)
		}

		if len(got) != 0 {
			t.Errorf("expected no trees, got %#v", got)
		}
	})
}

func treeNames(trees []*resourceTree) []string {
	names := make([]string, 0, len(trees))
	for i := range trees {
		names = append(names, trees[i].Name)
	}

	return names
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func TestOutput(t *testing.T) {
	tree := resourceTree{
		Name:      "my-gitrepo",
		Namespace: "fleet-local",
		Kind:      "GitRepo",
		Children: []*resourceTree{
			{
				Name:      "my-bundle",
				Namespace: "fleet-local",
				Kind:      "bundle",
				Children: []*resourceTree{
					{
						Name:      "my-bundle-local",
						Namespace: "cluster-ns",
						Kind:      "bundledeployment",
						Children: []*resourceTree{
							{Name: "my-non-namespaced-resource", Kind: "content"},
						},
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	output(&buf, tree, "")

	want := "GitRepo fleet-local / my-gitrepo\n" +
		"\tbundle fleet-local / my-bundle\n" +
		"\t\tbundledeployment cluster-ns / my-bundle-local\n" +
		"\t\t\tcontent my-non-namespaced-resource\n"
	if buf.String() != want {
		t.Errorf("unexpected output:\n%q\nwant:\n%q", buf.String(), want)
	}
}

func TestOutputPretty(t *testing.T) {
	tree := resourceTree{
		Name:      "my-gitrepo",
		Namespace: "fleet-local",
		Kind:      "GitRepo",
		Children: []*resourceTree{
			{
				Name:      "my-bundle",
				Namespace: "fleet-local",
				Kind:      "bundle",
				Children: []*resourceTree{
					{
						Name:      "my-bundle-local",
						Namespace: "cluster-ns",
						Kind:      "bundledeployment",
						Cluster:   "local",
						Children: []*resourceTree{
							{Name: "my-non-namespaced-resource", Kind: "content"},
						},
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	outputPretty(&buf, tree, "", "└ ")

	want := "└ GitRepo fleet-local / my-gitrepo\n" +
		"\t└ bundle fleet-local / my-bundle\n" +
		"\t → For cluster local\n" +
		"\t\t└ bundledeployment cluster-ns / my-bundle-local\n" +
		"\t\t\t└ content my-non-namespaced-resource"
	if buf.String() != want {
		t.Errorf("unexpected output:\n%q\nwant:\n%q", buf.String(), want)
	}
}

func TestOutputPrettyAll(t *testing.T) {
	trees := map[string][]*resourceTree{
		"gitrepo": {
			{
				Name:      "gitrepo-a",
				Namespace: "fleet-local",
				Kind:      "GitRepo",
				Children: []*resourceTree{
					{Name: "gitrepo-a-bundle", Namespace: "fleet-local", Kind: "bundle"},
				},
			},
			{
				Name:      "gitrepo-b",
				Namespace: "fleet-local",
				Kind:      "GitRepo",
				Children: []*resourceTree{
					{Name: "gitrepo-b-bundle", Namespace: "fleet-local", Kind: "bundle"},
				},
			},
		},
		"helmop": {
			{
				Name:      "helmop-a",
				Namespace: "fleet-local",
				Kind:      "HelmOp",
			},
		},
		"bundle": {
			{Name: "standalone-bundle", Namespace: "fleet-local", Kind: "bundle"},
		},
	}

	var buf bytes.Buffer
	err := outputPrettyAll(
		&buf,
		[]string{"gitrepo", "helmop", "bundle"},
		func(workloadType string) ([]*resourceTree, error) {
			return trees[workloadType], nil
		},
	)
	if err != nil {
		t.Fatalf("outputPrettyAll failed: %v", err)
	}

	want := "GitRepos (2)\n" +
		"├ GitRepo fleet-local / gitrepo-a\n" +
		"\t└ bundle fleet-local / gitrepo-a-bundle\n" +
		"└ GitRepo fleet-local / gitrepo-b\n" +
		"\t└ bundle fleet-local / gitrepo-b-bundle\n" +
		"\n" +
		"HelmOps (1)\n" +
		"└ HelmOp fleet-local / helmop-a\n" +
		"\n" +
		"Bundles (1)\n" +
		"└ bundle fleet-local / standalone-bundle\n" +
		"\n" +
		"Summary: GitRepos (2), HelmOps (1), Bundles (3)\n"
	if buf.String() != want {
		t.Errorf("unexpected output:\n%q\nwant:\n%q", buf.String(), want)
	}
}

func TestOutputPrettyAllSummaryIncludesNestedResources(t *testing.T) {
	trees := map[string][]*resourceTree{
		"gitrepo": {
			{
				Name:      "gitrepo-a",
				Namespace: "fleet-local",
				Kind:      "GitRepo",
				Children: []*resourceTree{
					{
						Name:      "gitrepo-a-bundle",
						Namespace: "fleet-local",
						Kind:      "bundle",
						Children: []*resourceTree{
							{
								Name:      "gitrepo-a-bundle-local",
								Namespace: "cluster-ns",
								Kind:      "bundledeployment",
								Children: []*resourceTree{
									{Name: "registry-secret", Namespace: "cluster-ns", Kind: "secret"},
									{Name: "settings", Namespace: "cluster-ns", Kind: "configmap"},
								},
							},
							{Name: "manifest-content", Kind: "content"},
						},
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	err := outputPrettyAll(
		&buf,
		[]string{"gitrepo", "helmop", "bundle"},
		func(workloadType string) ([]*resourceTree, error) {
			return trees[workloadType], nil
		},
	)
	if err != nil {
		t.Fatalf("outputPrettyAll failed: %v", err)
	}

	wantSummary := "Summary: GitRepos (1), HelmOps (0), Bundles (1), BundleDeployments (1), Secrets (1), ConfigMaps (1), Contents (1)\n"
	if !strings.HasSuffix(buf.String(), wantSummary) {
		t.Errorf("expected summary %q, got output:\n%s", wantSummary, buf.String())
	}
}

func TestOutputJSON(t *testing.T) {
	trees := []*resourceTree{
		{
			Name:      "my-gitrepo",
			Namespace: "fleet-local",
			Kind:      "GitRepo",
			Children: []*resourceTree{
				{
					Name:      "my-bundle",
					Namespace: "fleet-local",
					Kind:      "bundle",
					Children: []*resourceTree{
						{
							Name:      "my-bundle-local",
							Namespace: "cluster-ns",
							Kind:      "bundledeployment",
							Children: []*resourceTree{
								{Name: "my-non-namespaced-resource", Kind: "content"},
							},
						},
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := outputJSON(&buf, trees); err != nil {
		t.Fatalf("outputJSON failed: %v", err)
	}

	output := buf.String()
	for _, unwanted := range []string{"Summary:", "GitRepos (", "Bundles ("} {
		if strings.Contains(output, unwanted) {
			t.Errorf("expected JSON output not to contain %q, got:\n%s", unwanted, output)
		}
	}

	var got []*resourceTree
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("failed to unmarshal output: %v", err)
	}
	if !reflect.DeepEqual(got, trees) {
		t.Errorf("unexpected trees:\n%#v\nwant:\n%#v", got, trees)
	}

	if !strings.Contains(output, `"kind": "GitRepo"`) {
		t.Errorf("expected lower-case JSON field names, got:\n%s", output)
	}
}
