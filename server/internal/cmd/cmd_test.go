package cmd

import (
	"strings"
	"testing"
)

func TestLoadJWTSecret(t *testing.T) {
	fromEnv := strings.Repeat("e", 32)
	fromConfig := strings.Repeat("c", 32)
	cases := []struct {
		name, env, config, want string
	}{
		{name: "missing"},
		{name: "blank", env: "  ", config: " "},
		{name: "legacy in env", env: legacyJWTSecret, config: fromConfig},
		{name: "legacy in config", config: legacyJWTSecret},
		{name: "too short", config: "short"},
		{name: "config", config: fromConfig, want: fromConfig},
		{name: "env wins", env: fromEnv, config: fromConfig, want: fromEnv},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(jwtSecretEnv, c.env)
			got, err := loadJWTSecret(c.config)
			if c.want == "" {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil || string(got) != c.want {
				t.Fatalf("got %q, err %v", got, err)
			}
		})
	}
}
