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
			name:    "missing workload kind",
			args:    []string{"my-workload"},
			wantErr: `unsupported workload type ""; choose one of gitrepo,helmop,bundle`,
		},
		{
			name:    "unsupported workload kind",
			args:    []string{"--type", "configmap", "my-workload"},
			wantErr: `unsupported workload type "configmap"; choose one of gitrepo,helmop,bundle`,
		},
		{
			name:    "missing workload name for bundle",
			args:    []string{"--type", "bundle"},
			wantErr: "missing argument: workload name",
		},
		{
			name:    "missing workload name for gitrepo",
			args:    []string{"--type", "gitrepo"},
			wantErr: "missing argument: workload name",
		},
		{
			name:    "missing workload name for helmop",
			args:    []string{"--type", "helmop"},
			wantErr: "missing argument: workload name",
		},
		{
			name:    "missing workload namespace",
			args:    []string{"--type", "gitrepo", "--namespace", "", "my-workload"},
			wantErr: "missing argument: workload namespace",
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

func TestTree_NamespaceFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "defaults to fleet-local",
			want: "fleet-local",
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
