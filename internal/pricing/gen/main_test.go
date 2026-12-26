package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/manasseh-fikadu/bield/internal/pricing"
)

func TestRun(t *testing.T) {
	const list = `{"new-model": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 0.000002, "output_cost_per_token": 0.000008}}`
	tests := []struct {
		name string
		held string
		want []string
	}{
		{name: "a new file", want: []string{"new-model"}},
		{
			name: "a model that LiteLLM dropped",
			held: `{"asOf": "2026-01-01", "models": {"old-model": {"input": 1, "output": 2}}}`,
			want: []string{"new-model", "old-model"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			in, out := filepath.Join(dir, "in.json"), filepath.Join(dir, "out.json")
			if err := os.WriteFile(in, []byte(list), 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.held != "" {
				if err := os.WriteFile(out, []byte(tt.held), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := run(in, out); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(out) //nolint:gosec // G304: a file this test wrote.
			if err != nil {
				t.Fatal(err)
			}
			table, err := pricing.Parse(body)
			if err != nil {
				t.Fatal(err)
			}
			if len(table.Models) != len(tt.want) {
				t.Errorf("got %d models, want %d", len(table.Models), len(tt.want))
			}
			for _, name := range tt.want {
				if _, ok := table.Models[name]; !ok {
					t.Errorf("%s is missing", name)
				}
			}
		})
	}
}
