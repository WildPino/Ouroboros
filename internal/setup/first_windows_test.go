package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/secret"
)

func TestFirstSetup(t *testing.T) {
	e := newEnv(t)
	needed := func() bool {
		t.Helper()
		n, err := FirstSetupNeeded(e.tgt)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if !needed() {
		t.Fatal("needed without a configuration")
	}

	in := e.installer("v0.2.0")
	repo := filepath.Join(e.root, "E", "Ouroboros")
	sources := []string{filepath.Join(e.root, "Documents"), filepath.Join(e.root, "Pictures")}
	if err := in.WriteFirstConfig(repo, sources); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(e.tgt.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if c.Repository.Path != repo || c.Repository.ResticPath != e.tgt.path(resticPath) {
		t.Errorf("repository %+v", c.Repository)
	}
	if len(c.Jobs) != 1 || c.Jobs[0].Name != FirstJobName || !slices.Equal(c.Jobs[0].Paths, sources) ||
		time.Duration(c.Jobs[0].Interval) != FirstJobInterval || !c.Jobs[0].UseVSS() {
		t.Errorf("jobs %+v", c.Jobs)
	}

	// A setup that stopped before the repository was created may run again.
	if !needed() {
		t.Fatal("not needed after a setup that stopped part way")
	}
	if err := in.WriteFirstConfig(repo, sources[:1]); err != nil {
		t.Fatalf("second attempt: %v", err)
	}

	if err := os.WriteFile(filepath.Join(e.tgt.DataDir, secret.FileName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if needed() {
		t.Error("needed with a stored password")
	}
	err = in.WriteFirstConfig(repo, sources)
	if err == nil || !strings.Contains(err.Error(), "already set up") {
		t.Errorf("configuration in use replaced: %v", err)
	}
}

func TestFirstSetupKeepsHandWrittenConfig(t *testing.T) {
	e := newEnv(t)
	p := e.writeConfig(nil)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, "# mine\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := FirstSetupNeeded(e.tgt); err != nil || n {
		t.Errorf("needed = %v, %v with a hand-written configuration", n, err)
	}
	if err := e.installer("v0.2.0").WriteFirstConfig(filepath.Join(e.root, "repo2"), []string{filepath.Join(e.root, "docs")}); err == nil {
		t.Error("a hand-written configuration was replaced")
	}
	if got, _ := os.ReadFile(p); !strings.HasSuffix(string(got), "# mine\n") {
		t.Error("the hand-written configuration changed")
	}
}

func TestFirstConfigWithoutRestic(t *testing.T) {
	e := newEnv(t)
	in := e.installer("v0.2.0")
	in.Payload = nil
	if err := in.WriteFirstConfig(filepath.Join(e.root, "repo"), []string{filepath.Join(e.root, "docs")}); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(e.tgt.ConfigPath())
	if err != nil || c.Repository.ResticPath != "" {
		t.Errorf("restic_path %q, %v", c.Repository.ResticPath, err)
	}
}
