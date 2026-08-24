package main

import "testing"

func TestCommandMatchesTarget(t *testing.T) {
	cases := []struct {
		name    string
		command string
		target  string
		want    bool
	}{
		{
			name:    "binary run directly",
			command: "/tmp/project/app-v1",
			target:  "/tmp/project/app-v1",
			want:    true,
		},
		{
			name:    "binary with args",
			command: "/tmp/project/app-v1 --port 3000",
			target:  "/tmp/project/app-v1",
			want:    true,
		},
		{
			name:    "shell script via interpreter",
			command: "/bin/zsh /tmp/project/run.sh",
			target:  "/tmp/project/run.sh",
			want:    true,
		},
		{
			name:    "node script with args",
			command: "node /tmp/project/server.js --port 3000",
			target:  "/tmp/project/server.js",
			want:    true,
		},
		{
			name:    "unrelated process referencing similar file",
			command: "tail -f /tmp/project/app-v1.log",
			target:  "/tmp/project/app-v1",
			want:    false,
		},
		{
			name:    "unrelated binary with same basename elsewhere",
			command: "/other/path/app-v1 --port 3000",
			target:  "/tmp/project/app-v1",
			want:    false,
		},
		{
			name:    "empty command",
			command: "",
			target:  "/tmp/project/app-v1",
			want:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := commandMatchesTarget(tc.command, tc.target); got != tc.want {
				t.Errorf("commandMatchesTarget(%q, %q) = %v, want %v", tc.command, tc.target, got, tc.want)
			}
		})
	}
}
