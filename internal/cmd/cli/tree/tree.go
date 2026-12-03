package tree

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/dynamic"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/rancher/fleet/internal/cmd/controller/target"
	"github.com/rancher/fleet/internal/manifest"
	"github.com/rancher/fleet/pkg/apis/fleet.cattle.io/v1alpha1"
	fleet "github.com/rancher/fleet/pkg/apis/fleet.cattle.io/v1alpha1"
)

var (
	SupportedWorkloadTypes = []string{"gitrepo", "helmop", "bundle"}
)

type Options struct {
	Name            string
	Namespace       string
	WorkloadType    string
	Pretty          bool
	JSON            bool
	UserBundlesOnly bool
	Out             io.Writer
}

type resourceTree struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	Kind      string `json:"kind"`
	Source    string `json:"source,omitempty"` // (optional) for indicating which workload field references, or led to creation of, the resource.
	Type      string `json:"type,omitempty"`   // for secrets
	Cluster   string `json:"cluster,omitempty"`

	Children []*resourceTree `json:"children,omitempty"` // empty if the node is a leaf.
}

func Create(ctx context.Context, cfg *rest.Config, o Options) error {
	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(v1alpha1.AddToScheme(scheme))
	utilruntime.Must(batchv1.AddToScheme(scheme))

	c, err := createClient(cfg, scheme)
	if err != nil {
		return fmt.Errorf("failed to create Kubernetes client: %w", err)
	}

	d, err := createDynamicClient(cfg)
	if err != nil {
		return fmt.Errorf("failed to create dynamic Kubernetes client: %w", err)
	}

	types := []string{o.WorkloadType}
	allTypes := o.WorkloadType == ""
	if allTypes {
		types = SupportedWorkloadTypes
	}

	out := o.Out
	if out == nil {
		out = os.Stdout
	}

	if o.JSON {
		trees := make([]*resourceTree, 0)
		for _, workloadType := range types {
			typeTrees, err := getTrees(ctx, c, d, workloadType, o.Namespace, o.Name, allTypes, o.UserBundlesOnly)
			if err != nil {
				return err
			}

			trees = append(trees, typeTrees...)
		}

		return outputJSON(out, trees)
	}

	if o.Pretty {
		return outputPrettyAll(out, types, func(workloadType string) ([]*resourceTree, error) {
			return getTrees(ctx, c, d, workloadType, o.Namespace, o.Name, allTypes, o.UserBundlesOnly)
		})
	}

	for _, workloadType := range types {
		trees, err := getTrees(ctx, c, d, workloadType, o.Namespace, o.Name, allTypes, o.UserBundlesOnly)
		if err != nil {
			return err
		}

		outputAll(out, trees, "")
	}

	return nil
}

func outputJSON(w io.Writer, trees []*resourceTree) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	return enc.Encode(trees)
}

// outputPrettyAll prints one section per workload type, with a subtitle showing
// how many resources of that type the trees contain, followed by a summary of
// all counts.
func outputPrettyAll(w io.Writer, types []string, getTrees func(string) ([]*resourceTree, error)) error {
	treesByType := make(map[string][]*resourceTree, len(types))
	for _, workloadType := range types {
		trees, err := getTrees(workloadType)
		if err != nil {
			return err
		}

		treesByType[workloadType] = trees
	}

	counts := make(map[string]int, len(types))
	summary := make(map[string]int, len(types))
	for _, trees := range treesByType {
		for i := range trees {
			countResourceTypes(trees[i], counts, summary, true)
		}
	}

	printedSection := false
	for _, workloadType := range types {
		trees := treesByType[workloadType]
		if len(trees) == 0 {
			continue
		}

		if printedSection {
			fmt.Fprintln(w)
		}
		printedSection = true

		fmt.Fprintf(w, "%s (%d)\n", workloadTypeTitle(workloadType), counts[workloadType])

		for i, t := range trees {
			marker := getPrettyMarker(trees, i)

			outputPretty(w, *t, "", marker)
			fmt.Fprintln(w)
		}
	}

	if printedSection {
		fmt.Fprintln(w)
	}

	fmt.Fprintf(w, "Summary: %s\n", strings.Join(summaryParts(types, summary), ", "))

	return nil
}

func getPrettyMarker(trees []*resourceTree, idx int) string {
	if idx == len(trees)-1 {
		return "└ "
	}

	return "├ "
}

func countResourceTypes(tree *resourceTree, counts map[string]int, summary map[string]int, isRoot bool) {
	kind := strings.ToLower(tree.Kind)
	switch kind {
	case "gitrepo", "helmop":
		counts[kind]++
	case "bundle":
		if isRoot { // avoid counting owned bundles as separate bundles; still count them for the summary.
			counts[kind]++
		}
	}

	if kind != "" {
		summary[kind]++
	}

	for _, c := range tree.Children {
		if c == nil {
			continue
		}

		countResourceTypes(c, counts, summary, false)
	}
}

func summaryParts(types []string, summary map[string]int) []string {
	parts := make([]string, 0, len(summary))
	seen := make(map[string]bool, len(summary))

	appendKind := func(kind string) {
		if seen[kind] {
			return
		}

		seen[kind] = true
		parts = append(parts, fmt.Sprintf("%s (%d)", resourceKindTitle(kind), summary[kind]))
	}

	for _, workloadType := range types {
		appendKind(workloadType)
	}

	// Keep the summary in tree hierarchy order for the resource kinds Fleet
	// creates or references below workloads.
	for _, kind := range []string{"bundledeployment", "secret", "configmap", "content"} {
		if summary[kind] == 0 {
			continue
		}

		appendKind(kind)
	}

	var otherKinds []string
	for kind := range summary {
		if seen[kind] {
			continue
		}

		otherKinds = append(otherKinds, kind)
	}
	sort.Strings(otherKinds)
	for _, kind := range otherKinds {
		appendKind(kind)
	}

	return parts
}

func workloadTypeTitle(workloadType string) string {
	return resourceKindTitle(workloadType)
}

func resourceKindTitle(kind string) string {
	switch strings.ToLower(kind) {
	case "gitrepo":
		return "GitRepos"
	case "helmop":
		return "HelmOps"
	case "bundle":
		return "Bundles"
	case "bundledeployment":
		return "BundleDeployments"
	case "secret":
		return "Secrets"
	case "configmap":
		return "ConfigMaps"
	case "content":
		return "Contents"
	default:
		if kind == "" {
			return ""
		}

		return strings.ToUpper(kind[:1]) + kind[1:] + "s"
	}
}

// getTrees returns the dependency trees for the named workload, or for every
// workload of the given type when no name is provided. An empty namespace
// searches across all namespaces. In all-types mode, bundles owned by a GitRepo
// or HelmOp are skipped, as their owner already is listed as a root resource.
// When userBundlesOnly is set, Fleet's internal agent bundles are skipped unless
// they are owned by a GitRepo or HelmOp.
func getTrees(
	ctx context.Context,
	c client.Client,
	d dynamic.Interface,
	workloadType, namespace, name string,
	allTypes bool,
	userBundlesOnly bool,
) ([]*resourceTree, error) {
	rID := schema.GroupVersionResource{
		Group:    "fleet.cattle.io",
		Version:  "v1alpha1",
		Resource: workloadType + "s",
	}

	var resources []unstructured.Unstructured

	if namespace != "" && name != "" {
		obj, err := d.Resource(rID).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			if allTypes && apierrors.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("failed to get %s %s/%s: %w", workloadType, namespace, name, err)
		}

		resources = []unstructured.Unstructured{*obj}
	} else {
		var (
			list *unstructured.UnstructuredList
			err  error
		)

		if namespace != "" {
			list, err = d.Resource(rID).Namespace(namespace).List(ctx, metav1.ListOptions{})
		} else {
			list, err = d.Resource(rID).List(ctx, metav1.ListOptions{})
		}
		if err != nil {
			if namespace != "" {
				return nil, fmt.Errorf("failed to list %ss in namespace %s: %w", workloadType, namespace, err)
			}

			return nil, fmt.Errorf("failed to list %ss: %w", workloadType, err)
		}

		resources = list.Items
	}

	if name != "" {
		named := resources[:0]
		for i := range resources {
			if resources[i].GetName() == name {
				named = append(named, resources[i])
			}
		}
		resources = named

		if len(resources) == 0 && !allTypes {
			return nil, fmt.Errorf(
				"failed to get %s %s: %w",
				workloadType,
				name,
				apierrors.NewNotFound(rID.GroupResource(), name),
			)
		}
	}

	trees := make([]*resourceTree, 0, len(resources))

	for i := range resources {
		obj := &resources[i]

		if workloadType == "bundle" {
			if allTypes && isOwnedBundle(obj) {
				continue
			}

			if userBundlesOnly && !isUserBundle(obj) {
				continue
			}
		}

		tree, err := getDeps(ctx, c, d, obj)
		if err != nil {
			return nil, fmt.Errorf(
				"failed to build dependency tree for %s %s/%s: %w",
				workloadType,
				obj.GetNamespace(),
				obj.GetName(),
				err,
			)
		}

		trees = append(trees, &tree)
	}

	return trees, nil
}

// isOwnedBundle reports whether the bundle was created by a GitRepo or a
// HelmOp.
func isOwnedBundle(obj *unstructured.Unstructured) bool {
	labels := obj.GetLabels()

	return labels[fleet.RepoLabel] != "" || labels[fleet.HelmOpLabel] != ""
}

// isUserBundle reports whether the bundle derives from user content, as opposed
// to a Fleet-internal bundle such as the agent bundle.
func isUserBundle(obj *unstructured.Unstructured) bool {
	labels := obj.GetLabels()

	return labels[fleet.InternalBundleLabel] != "true"
}

func createClient(cfg *rest.Config, scheme *runtime.Scheme) (client.Client, error) {
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, err
	}

	return c, nil
}

func createDynamicClient(cfg *rest.Config) (dynamic.Interface, error) {
	di, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}

	return di, nil
}

func getBundleDeps(ctx context.Context, c client.Client, d dynamic.Interface, obj *unstructured.Unstructured) (resourceTree, error) {
	var bundle fleet.Bundle
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &bundle); err != nil {
		return resourceTree{}, fmt.Errorf(
			"resource %s/%s should be a bundle, but has the wrong structure",
			obj.GetNamespace(),
			obj.GetName(),
		)
	}

	manifestID := bundle.Spec.ContentsID
	builder := target.New(c, c) // XXX: might we need a direct reader?

	matchedTargets, _, err := builder.Targets(ctx, &bundle, manifestID)
	if err != nil {
		return resourceTree{}, fmt.Errorf(
			"failed to compute targets for bundle %s/%s: %w",
			bundle.Namespace,
			bundle.Name,
			err,
		)
	}

	res := resourceTree{
		Name:      bundle.Name,
		Namespace: bundle.Namespace,
		Kind:      "bundle",
	}

	for _, t := range matchedTargets {
		if t.Deployment == nil {
			continue
		}

		b := t.BundleDeployment()

		var bd fleet.BundleDeployment

		if err := c.Get(ctx, client.ObjectKeyFromObject(b), &bd); err != nil {
			return resourceTree{}, fmt.Errorf("failed to get bundle deployment %s/%s: %w", b.Namespace, b.Name, err)
		}

		rt := resourceTree{
			Name:      bd.Name,
			Namespace: bd.Namespace,
			Kind:      "bundledeployment",
		}

		clusterLabel, hasClusterLabel := bd.Labels[fleet.ClusterAnnotation]
		if hasClusterLabel {
			rt.Cluster = clusterLabel
		}

		res.Children = append(res.Children, &rt)

		// Check secrets owned by the BundleDeployment (e.g. Helm access secrets copied to the cluster
		// namespace)
		var secrets corev1.SecretList
		if err := c.List(ctx, &secrets, client.InNamespace(bd.Namespace)); err != nil {
			return resourceTree{}, fmt.Errorf(
				"failed to get secrets for bundledeployment %s/%s: %w",
				bd.Namespace,
				bd.Name,
				err,
			)
		}

		for _, s := range secrets.Items {
			ownerRefs := s.ObjectMeta.GetOwnerReferences()
			for _, ref := range ownerRefs {
				if ref.Kind != "BundleDeployment" {
					continue
				}
				/*
					// FIXME does not work: TypeMeta not populated
						if ref.APIVersion != bd.TypeMeta.APIVersion {
							continue
						}
				*/
				if ref.Name != bd.Name {
					continue
				}

				res.Children = append(
					res.Children,
					&resourceTree{
						Name:      s.Name,
						Namespace: s.Namespace,
						Kind:      "secret",
						Type:      string(s.Type),
					},
				)
				break
			}
		}

		for _, dr := range bundle.Spec.DownstreamResources {
			lowerKind := strings.ToLower(dr.Kind)
			alreadyAdded := false

			if lowerKind == "secret" {
				//already handled through secrets above; add downstream resources marker if applicable.
				for _, c := range res.Children {
					if c.Kind != "secret" {
						continue
					}

					if c.Namespace != bd.Namespace {
						continue
					}

					if c.Name == dr.Name {
						c.Source = "DownstreamResources"
						alreadyAdded = true

						break
					}
				}
			}

			if alreadyAdded {
				continue
			}

			rID := schema.GroupVersionResource{
				// Group and version are expected to match core resources.
				Version:  "v1",
				Resource: lowerKind + "s",
			}

			_, err := d.Resource(rID).Namespace(bd.Namespace).Get(ctx, dr.Name, metav1.GetOptions{})
			if err != nil {
				return resourceTree{}, fmt.Errorf("failed to get %s %s/%s: %w", dr.Kind, bd.Namespace, dr.Name, err)
			}

			res.Children = append(
				res.Children,
				&resourceTree{
					Name:      dr.Name,
					Namespace: bd.Namespace,
					Kind:      lowerKind,
					Source:    "DownstreamResources",
				})
		}
	}

	if manifestID == "" && bundle.Spec.HelmOpOptions == nil {
		resourcesManifest := manifest.FromBundle(&bundle)
		manifestID, _ = resourcesManifest.ID()

		var content fleet.Content
		if err := c.Get(ctx, types.NamespacedName{Name: manifestID}, &content); err != nil {
			return resourceTree{}, fmt.Errorf("failed to get content resource for bundle %s/%s: %w", bundle.Namespace, bundle.Name, err)
		}

		res.Children = append(res.Children, &resourceTree{Name: content.Name, Namespace: "", Kind: "content"})
	}
	// TODO add secrets

	return res, nil
}

func getDeps(ctx context.Context, c client.Client, d dynamic.Interface, obj *unstructured.Unstructured) (resourceTree, error) {
	workloadName := obj.GetName()
	ns := obj.GetNamespace()
	workloadKind := obj.GetKind()
	lowerKind := strings.ToLower(workloadKind)

	if lowerKind == "bundle" {
		return getBundleDeps(ctx, c, d, obj)
	}

	bundleLabel := fleet.RepoLabel
	if lowerKind == "helmop" {
		bundleLabel = fleet.HelmOpLabel
	}

	var bundles fleet.BundleList
	err := c.List(
		ctx,
		&bundles,
		client.InNamespace(ns),
		client.MatchingLabels{bundleLabel: workloadName},
	)
	if err != nil {
		return resourceTree{}, fmt.Errorf(
			"failed to get bundles for %s %s/%s: %w",
			workloadKind,
			ns,
			workloadName,
			err,
		)
	}

	deps := resourceTree{
		Name:      workloadName,
		Namespace: ns,
		Kind:      workloadKind,
	}

	for _, b := range bundles.Items {
		ub, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&b)
		if err != nil {
			return resourceTree{}, fmt.Errorf(
				"failed to convert bundle %s/%s into unstructured object: %w",
				b.Namespace,
				b.Name,
				err,
			)
		}

		bundleDeps, err := getBundleDeps(ctx, c, d, &unstructured.Unstructured{Object: ub})
		if err != nil {
			return resourceTree{}, fmt.Errorf("failed to get deps for bundle %s/%s: %w", b.Namespace, b.Name, err)
		}
		deps.Children = append(deps.Children, &bundleDeps)
	}

	return deps, nil
}

func formatTreeLabel(tree resourceTree) string {
	if tree.Namespace != "" {
		typeStr := ""
		if tree.Type != "" {
			typeStr = fmt.Sprintf("[%s]", tree.Type)
		}

		sourceStr := ""
		if tree.Source != "" {
			sourceStr = fmt.Sprintf(" (from: %s)", tree.Source)
		}

		return fmt.Sprintf("%s%s %s / %s%s", tree.Kind, typeStr, tree.Namespace, tree.Name, sourceStr)
	}

	return fmt.Sprintf("%s %s", tree.Kind, tree.Name)
}

func output(w io.Writer, tree resourceTree, prefix string) {
	fmt.Fprintf(w, "%s%s", prefix, formatTreeLabel(tree))

	for _, c := range tree.Children {
		if c == nil {
			continue // should not happen
		}

		fmt.Fprintln(w)
		output(w, *c, "\t"+prefix)
	}

	if prefix == "" {
		fmt.Fprintln(w)
	}
}

func outputAll(w io.Writer, trees []*resourceTree, prefix string) {
	for _, tree := range trees {
		if tree == nil {
			continue // should not happen
		}

		output(w, *tree, prefix)
	}
}

func outputPretty(w io.Writer, tree resourceTree, prefix, marker string) {
	fmt.Fprintf(w, "%s%s%s", prefix, marker, formatTreeLabel(tree))

	for i, c := range tree.Children {
		if c == nil {
			continue // should not happen
		}

		fmt.Fprintln(w)

		if c.Kind == "bundledeployment" {
			fmt.Fprintln(w, prefix, "→ For cluster", c.Cluster)
		}

		childMarker := getPrettyMarker(tree.Children, i)

		outputPretty(w, *c, "\t"+prefix, childMarker)
	}
}
