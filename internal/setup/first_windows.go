package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/WildPino/ouroboros/internal/config"
	"github.com/WildPino/ouroboros/internal/secret"
)

// FirstJobName and FirstJobInterval describe the one job the first setup
// creates (docs/WIREFRAMES.md 1.2).
const (
	FirstJobName     = "Documents"
	FirstJobInterval = 6 * time.Hour
)

// FirstSetupNeeded reports whether the window's first setup may run: there
// is no configuration, or there is one that Ouroboros wrote, not a person,
// and no stored repository password, which a first setup that stopped
// before creating the repository leaves behind. Once a repository password
// is stored the machine is set up, and changes go through the screens that
// edit the configuration (docs/DESIGN.md §12.3).
func FirstSetupNeeded(t Target) (bool, error) {
	cfg := t.configPath()
	if _, err := os.Stat(cfg); errors.Is(err, os.ErrNotExist) {
		return true, nil
	} else if err != nil {
		return false, err
	}
	if _, err := os.Stat(filepath.Join(t.DataDir, secret.FileName)); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	hand, err := config.HandEdited(cfg)
	if err != nil {
		return false, err
	}
	return !hand, nil
}

// WriteFirstConfig writes the configuration of the first setup: the
// defaults, the repository folder, the installed restic when this build
// embeds it, and one job with the sources, every FirstJobInterval with
// open-file support. It refuses when FirstSetupNeeded does not hold, so a
// configuration in use is never replaced.
func (in *Installer) WriteFirstConfig(repository string, sources []string) error {
	needed, err := FirstSetupNeeded(in.Target)
	if err != nil {
		return err
	}
	if !needed {
		return errors.New("this computer is already set up")
	}
	c := config.Default()
	c.Repository.Path = repository
	if in.Payload != nil {
		if _, ok := in.Payload.Find(resticPath); ok {
			c.Repository.ResticPath = in.path(resticPath)
		}
	}
	c.Jobs = []config.Job{{
		Name:     FirstJobName,
		Paths:    append([]string(nil), sources...),
		Interval: config.Duration(FirstJobInterval),
	}}
	if err := restrictDir(in.DataDir, in.DataDirSDDL); err != nil {
		return err
	}
	if err := config.Save(in.configPath(), &c); err != nil {
		return fmt.Errorf("write the configuration: %w", err)
	}
	return nil
}

// ConfigPath is the configuration file of the target.
func (t Target) ConfigPath() string { return t.configPath() }

// CLIPath is the installed command line of the target.
func (t Target) CLIPath() string { return t.path(cliPath) }

// AppPath is the installed Ouroboros.exe of the target.
func (t Target) AppPath() string { return t.path(appPath) }
