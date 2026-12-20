package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLookupSecretVariables(t *testing.T) {
	variables := []string{
		"JWT_SECRET",
		"JOIN_TOKEN_SECRET",
		"JOIN_TOKEN_SECRET_CUVARA",
		"JOIN_TOKEN_SECRET_EMBER",
		"REDIS_PASSWORD",
		"NAKAMA_HTTP_KEY",
	}

	for _, variable := range variables {
		variable := variable
		t.Run(variable, func(t *testing.T) {
			fileVariable := variable + "_FILE"
			t.Setenv(variable, "")
			t.Setenv(fileVariable, "")

			t.Run("env only", func(t *testing.T) {
				t.Setenv(variable, "env-value")
				t.Setenv(fileVariable, "")
				got, err := LookupSecret(variable)
				if err != nil || got != "env-value" {
					t.Fatalf("LookupSecret() = %q, %v; want env-value", got, err)
				}
			})

			t.Run("file only", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "secret")
				if err := os.WriteFile(path, []byte("file-value"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv(variable, "")
				t.Setenv(fileVariable, path)
				got, err := LookupSecret(variable)
				if err != nil || got != "file-value" {
					t.Fatalf("LookupSecret() = %q, %v; want file-value", got, err)
				}
			})

			t.Run("both set", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "secret")
				if err := os.WriteFile(path, []byte("file-value"), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv(variable, "env-value")
				t.Setenv(fileVariable, path)
				_, err := LookupSecret(variable)
				if err == nil || !strings.Contains(err.Error(), variable) || !strings.Contains(err.Error(), fileVariable) {
					t.Fatalf("LookupSecret() error = %v; want both variable names", err)
				}
				if strings.Contains(err.Error(), "env-value") || strings.Contains(err.Error(), "file-value") {
					t.Fatalf("LookupSecret() error reveals a secret: %v", err)
				}
			})

			t.Run("missing file", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "missing")
				t.Setenv(variable, "")
				t.Setenv(fileVariable, path)
				_, err := LookupSecret(variable)
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Fatalf("LookupSecret() error = %v; want missing path %q", err, path)
				}
			})

			t.Run("empty file", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "empty")
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv(variable, "")
				t.Setenv(fileVariable, path)
				_, err := LookupSecret(variable)
				if err == nil || !strings.Contains(err.Error(), path) {
					t.Fatalf("LookupSecret() error = %v; want empty path %q", err, path)
				}
			})

			t.Run("trailing newline trimmed", func(t *testing.T) {
				for _, tc := range []struct {
					name string
					body string
				}{
					{name: "LF", body: "file-value\n"},
					{name: "CRLF", body: "file-value\r\n"},
				} {
					t.Run(tc.name, func(t *testing.T) {
						path := filepath.Join(t.TempDir(), "newline")
						if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
							t.Fatal(err)
						}
						t.Setenv(variable, "")
						t.Setenv(fileVariable, path)
						got, err := LookupSecret(variable)
						if err != nil || got != "file-value" {
							t.Fatalf("LookupSecret() = %q, %v; want file-value", got, err)
						}
					})
				}
			})
		})
	}
}
