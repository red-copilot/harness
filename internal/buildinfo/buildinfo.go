// Package buildinfo exposes stable version and revision information shared by
// the v6 binaries and operational surfaces.
package buildinfo

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"
)

// Version and Revision may be overridden at link time with -ldflags -X.
// Runtime build metadata fills them when they retain these development defaults.
var (
	Version  = "devel"
	Revision = "unknown"
)

// Info is the build identity reported by executables and metrics.
type Info struct {
	Version   string
	Revision  string
	GoVersion string
}

// Current returns the best available build identity.
func Current() Info {
	info := Info{
		Version:   strings.TrimSpace(Version),
		Revision:  strings.TrimSpace(Revision),
		GoVersion: runtime.Version(),
	}
	if info.Version == "" {
		info.Version = "devel"
	}
	if info.Revision == "" {
		info.Revision = "unknown"
	}

	build, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	if info.Version == "devel" {
		if version := strings.TrimSpace(build.Main.Version); version != "" && version != "(devel)" {
			info.Version = version
		}
	}
	if info.Revision == "unknown" {
		for _, setting := range build.Settings {
			if setting.Key == "vcs.revision" && strings.TrimSpace(setting.Value) != "" {
				info.Revision = strings.TrimSpace(setting.Value)
				break
			}
		}
	}
	return info
}

// VersionRequested reports whether args request version output without running
// the command itself.
func VersionRequested(args []string) bool {
	return len(args) == 1 && (args[0] == "--version" || args[0] == "-version")
}

// WriteVersion writes one stable version line for a binary.
func WriteVersion(writer io.Writer, program string) error {
	if writer == nil {
		return errors.New("version output writer is nil")
	}
	info := Current()
	_, err := fmt.Fprintf(writer, "%s version=%s revision=%s go_version=%s\n",
		program, info.Version, info.Revision, info.GoVersion)
	return err
}
