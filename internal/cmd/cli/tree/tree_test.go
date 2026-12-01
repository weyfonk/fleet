package tree

import (
	"bytes"
	"context"
	"testing"

	"github.com/rancher/fleet/pkg/apis/fleet.cattle.io/v1alpha1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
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

			_, err := getDeps(context.Background(), c, newWorkload(tt.kind, "fleet-local", "my-workload"))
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

	tree, err := getDeps(context.Background(), c, newWorkload("HelmOp", "fleet-local", "my-helmop"))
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

func TestOutput(t *testing.T) {
	tree := resourceTree{
		Name:      "my-gitrepo",
		Namespace: "fleet-local",
		Kind:      "GitRepo",
		Children: []resourceTree{
			{
				Name:      "my-bundle",
				Namespace: "fleet-local",
				Kind:      "bundle",
				Children: []resourceTree{
					{Name: "my-bundle-local", Namespace: "cluster-ns", Kind: "bundledeployment"},
					{Name: "my-non-namespaced-resource", Kind: "content"},
				},
			},
		},
	}

	var buf bytes.Buffer
	output(&buf, tree, "")

	want := "GitRepo fleet-local / my-gitrepo\n" +
		"\tbundle fleet-local / my-bundle\n" +
		"\t\tbundledeployment cluster-ns / my-bundle-local\n" +
		"\t\tcontent my-non-namespaced-resource\n"
	if buf.String() != want {
		t.Errorf("unexpected output:\n%q\nwant:\n%q", buf.String(), want)
	}
}
