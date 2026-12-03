package cli_test

import (
	"bytes"
	"strings"
	"testing"

	cli "github.com/rancher/fleet/internal/cmd/cli"
)

func TestTree_InvalidParameters(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "unsupported workload kind",
			args:    []string{"--type", "configmap", "my-workload"},
			wantErr: `unsupported workload type "configmap"; choose one of gitrepo,helmop,bundle`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := cli.NewTree()
			cmd.SetArgs(tt.args)
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
			}
		})
	}
}

func TestTree_PrettyFlag(t *testing.T) {
	cmd := cli.NewTree()
	if err := cmd.ParseFlags([]string{"--pretty"}); err != nil {
		t.Fatalf("failed to parse flags: %v", err)
	}

	got := cmd.Flag("pretty").Value.String()
	if got != "true" {
		t.Errorf("expected pretty %q, got %q", "true", got)
	}
}

func TestTree_JSONFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  string
		want string
	}{
		{name: "uses long flag", args: []string{"--json"}, want: "true"},
		{name: "uses shorthand flag", args: []string{"-j"}, want: "true"},
		{name: "uses environment variable", env: "true", want: "true"},
		{name: "ignores false environment variable", env: "false", want: "false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.env != "" {
				t.Setenv(cli.JSONOutputEnvVar, tt.env)
			}

			cmd := cli.NewTree()
			if len(tt.args) > 0 {
				if err := cmd.ParseFlags(tt.args); err != nil {
					t.Fatalf("failed to parse flags: %v", err)
				}
			}

			got := cmd.Flag("json").Value.String()
			if got != tt.want {
				t.Errorf("expected json %q, got %q", tt.want, got)
			}
		})
	}
}

func TestTree_UserBundlesOnlyFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "uses long flag", args: []string{"--user-bundles-only"}, want: "true"},
		{name: "uses shorthand flag", args: []string{"-u"}, want: "true"},
		{name: "defaults to false", want: "false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := cli.NewTree()
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatalf("failed to parse flags: %v", err)
			}

			got := cmd.Flag("user-bundles-only").Value.String()
			if got != tt.want {
				t.Errorf("expected user-bundles-only %q, got %q", tt.want, got)
			}
		})
	}
}

func TestTree_NamespaceFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "defaults to all namespaces",
			want: "",
		},
		{
			name: "uses explicit namespace",
			args: []string{"--namespace", "my-namespace"},
			want: "my-namespace",
		},
		{
			name: "uses namespace shorthand",
			args: []string{"-n", "my-namespace"},
			want: "my-namespace",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := cli.NewTree()
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatalf("failed to parse flags: %v", err)
			}

			got := cmd.Flag("namespace").Value.String()
			if got != tt.want {
				t.Errorf("expected namespace %q, got %q", tt.want, got)
			}
		})
	}
}
