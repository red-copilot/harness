package buildinfo

import (
	"bytes"
	"strings"
	"testing"
)

func TestCurrentAndWriteVersionExposeVersionAndRevision(t *testing.T) {
	oldVersion, oldRevision := Version, Revision
	Version = "v9.8.7-test"
	Revision = "revision-test"
	t.Cleanup(func() {
		Version = oldVersion
		Revision = oldRevision
	})

	info := Current()
	if info.Version != Version || info.Revision != Revision || info.GoVersion == "" {
		t.Fatalf("Current() = %+v", info)
	}
	var output bytes.Buffer
	if err := WriteVersion(&output, "test-binary"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"test-binary", "version=v9.8.7-test", "revision=revision-test", "go_version="} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("version output %q missing %q", output.String(), want)
		}
	}
}

func TestVersionRequestedRequiresSingleExactFlag(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"-version"}} {
		if !VersionRequested(args) {
			t.Fatalf("VersionRequested(%v) = false", args)
		}
	}
	for _, args := range [][]string{nil, {"--version", "extra"}, {"project", "--version"}, {"-v"}} {
		if VersionRequested(args) {
			t.Fatalf("VersionRequested(%v) = true", args)
		}
	}
}
