package extract

import (
	"strings"
	"testing"
)

// The tool that reads untrusted files must not inherit our secrets. If it were
// ever tricked into running something, it would find no database password and
// no storage keys in its environment.
func TestChildEnvKeepsNoSecrets(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://user:secret@host/db")
	t.Setenv("R2_SECRET_ACCESS_KEY", "super-secret")
	t.Setenv("PATH", "/usr/bin")

	env := childEnv()

	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "secret") || strings.Contains(joined, "DATABASE_URL") || strings.Contains(joined, "R2_") {
		t.Fatalf("the environment leaks secrets: %v", env)
	}
	if !strings.Contains(joined, "PATH=/usr/bin") {
		t.Fatalf("PATH must be passed on, got %v", env)
	}
}
