package process

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Bigsy/mcpmu/internal/config"
)

// ServerEnv resolves an HTTP bearer or header variable. An explicit empty
// override suppresses the inherited value, just as it does for stdio children.
func ServerEnv(srv config.ServerConfig, name string) string {
	if value, ok := srv.Env[name]; ok {
		return value
	}
	return os.Getenv(name)
}

// ResolveExecutable performs the same lookup for doctor and stdio startup.
// exec.Command searches the parent PATH before cmd.Env can take effect.
func ResolveExecutable(srv config.ServerConfig) (string, error) {
	name := srv.Command
	if filepath.Base(name) != name || filepath.VolumeName(name) != "" {
		// Check relative paths from the child's working directory. Keep the
		// original spelling for exec.Command, which applies cmd.Dir itself.
		path := name
		if srv.Cwd != "" && !filepath.IsAbs(name) {
			path = srv.Cwd + string(os.PathSeparator) + name
		}
		_, err := exec.LookPath(path)
		return name, err
	}

	searchPath, overridden := srv.Env["PATH"]
	if !overridden {
		return exec.LookPath(name)
	}
	// Never implicitly execute a file from the working directory. Use
	// ./command for that, as with Go's default executable lookup.
	for _, dir := range filepath.SplitList(searchPath) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}
