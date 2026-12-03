package upgrade

import (
	"encoding/hex"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/update"
)

type managerProgram struct {
	Path           string `json:"path"`
	SHA256         string `json:"sha256"`
	Commit         string `json:"commit"`
	FromVersion    string `json:"from_version"`
	ToVersion      string `json:"to_version"`
	PreviousTarget string `json:"previous_target,omitempty"`
}

func (m managerProgram) valid() bool {
	digest, err := hex.DecodeString(m.SHA256)
	return filepath.IsAbs(m.Path) && err == nil && len(digest) == 32 && m.FromVersion != "" && m.ToVersion != "" && m.Commit != "" &&
		(m.PreviousTarget == "" || filepath.IsAbs(m.PreviousTarget))
}

// WithStandaloneManager binds the verified Manager executable and the versions needed by its backup manifest.
func (i SwitchIntent) WithStandaloneManager(fromVersion string, build update.Build, path, sha, previousTarget string) SwitchIntent {
	i.material.Manager = &managerProgram{path, sha, build.Commit, fromVersion, build.Version, previousTarget}
	return i
}

// ManagerPreviousTarget is where the previous program belongs when restoring a standalone snapshot.
func (i SwitchIntent) ManagerPreviousTarget() string {
	return i.material.Manager.PreviousTarget
}

func (i SwitchIntent) ManagerProgramPath() string {
	if i.material.Manager == nil {
		return ""
	}
	return i.material.Manager.Path
}

func (i SwitchIntent) MatchesManagerProgram(build update.Build, path, sha string) bool {
	m := i.material.Manager
	return m != nil && m.Path == path && m.Commit == build.Commit && m.ToVersion == build.Version &&
		i.IsCutoverBuild(build.Number) && m.SHA256 == sha
}

func (i SwitchIntent) ManagerVersions() (from, to string) {
	return i.material.Manager.FromVersion, i.material.Manager.ToVersion
}
