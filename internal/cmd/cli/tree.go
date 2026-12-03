package cli

import (
	"fmt"
	"os"
	"slices"
	"strings"

	command "github.com/rancher/fleet/internal/cmd"
	"github.com/spf13/cobra"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	"github.com/rancher/fleet/internal/cmd/cli/tree"
)

func NewTree() *cobra.Command {
	cmd := command.Command(&WorkloadResourceTree{}, cobra.Command{
		Use:   "tree [name] [flags]",
		Short: "Display resource tree from workload",
		Long: `Display a resource tree from a workload.

This command extracts and displays the tree of resources stemming from a GitRepo, a
HelmOp or a Bundle resource.

If no name is provided, the tree of every workload of the given type in the
namespace is displayed. If no type is provided either, workloads of all types
are displayed; bundles owned by a GitRepo or a HelmOp are only shown as part of
their owner's tree.

If no namespace is provided, workloads are looked up across all namespaces.

Examples:
  # Show tree from a GitRepo
  fleet tree my_gitrepo -n my-namespace

  # Show trees from all GitRepos in a namespace
  fleet tree --type gitrepo -n my-namespace

  # Show trees from all workloads in a namespace
  fleet tree -n my-namespace

  # Show trees from all workloads in all namespaces
  fleet tree

  # Show trees from user bundles only, skipping Fleet's internal agent bundles
  fleet tree --type bundle --user-bundles-only -n my-namespace`,
	})
	cmd.SetOut(os.Stdout)

	registerLoggingAndKubeconfigFlags(cmd)
	return cmd
}

type WorkloadResourceTree struct {
	FleetClient
	Type            string `usage:"Type of the workload to look for. Possible values: bundle,gitrepo,helmop. If omitted, all types are listed." short:"t"`
	Pretty          bool   `usage:"Display the tree with box-drawing characters, per-type counts and a summary." short:"p"`
	JSON            bool   `usage:"Output resource trees as JSON. This is also enabled when FLEET_JSON_OUTPUT is set." short:"j"`
	UserBundlesOnly bool   `usage:"Skip Fleet's internal agent bundles, which are not owned by any GitRepo or HelmOp." short:"u"`
	// Namespace is inherited from root flags
}

// Customize makes the namespace optional for this command: when -n is not
// specified, resources are looked up across all namespaces instead of the
// FleetClient default namespace.
func (*WorkloadResourceTree) Customize(cmd *cobra.Command) {
	if f := cmd.PersistentFlags().Lookup("namespace"); f != nil {
		f.DefValue = ""
		_ = f.Value.Set("")
	}

	if jsonOutputFromEnv() {
		if f := cmd.PersistentFlags().Lookup("json"); f != nil {
			_ = f.Value.Set("true")
		}
	}
}

func jsonOutputFromEnv() bool {
	value := strings.TrimSpace(os.Getenv(JSONOutputEnvVar))
	return value != "" && !strings.EqualFold(value, "false") && value != "0"
}

func (t *WorkloadResourceTree) PersistentPre(_ *cobra.Command, _ []string) error {
	if err := t.SetupDebug(); err != nil {
		return fmt.Errorf("failed to set up debug logging: %w", err)
	}

	return nil
}

func (t *WorkloadResourceTree) Run(cmd *cobra.Command, args []string) error {
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&zopts)))
	ctx := log.IntoContext(cmd.Context(), ctrl.Log)

	t.Type = strings.ToLower(t.Type)

	if t.Type != "" && !slices.Contains(tree.SupportedWorkloadTypes, t.Type) {
		return fmt.Errorf(
			"unsupported workload type %q; choose one of %s",
			t.Type,
			strings.Join(tree.SupportedWorkloadTypes, ","),
		)
	}

	cfg, err := getKubeconfig()
	if err != nil {
		return err
	}

	name := ""
	if len(args) > 0 {
		name = args[0]
	}

	options := tree.Options{
		Name:            name,
		Namespace:       t.Namespace,
		WorkloadType:    t.Type,
		Pretty:          t.Pretty,
		JSON:            t.JSON || jsonOutputFromEnv(),
		UserBundlesOnly: t.UserBundlesOnly,
		Out:             cmd.OutOrStdout(),
	}

	return tree.Create(ctx, cfg, options)
}
