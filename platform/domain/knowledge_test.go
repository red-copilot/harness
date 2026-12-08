package domain

import (
	"strings"
	"testing"
)

func kbEntries() []KnowledgeEntry {
	return []KnowledgeEntry{
		{
			ID: "apache-traversal", CVE: "CVE-2021-41773", Service: "apache",
			VersionPrefix: "2.4.49", Description: "path traversal",
			Command: "curl -sS --path-as-is \"http://<target>/cgi-bin/.%2e/%2e%2e/etc/passwd\"",
		},
		{
			ID: "ftp-anon", Service: "ftp", Description: "anonymous login check",
			Command: "nmap -p21 --script=ftp-anon -Pn <target>",
		},
	}
}

func TestKnowledgeBaseDigestIsContentAddressed(t *testing.T) {
	first, err := NewKnowledgeBase(kbEntries())
	if err != nil {
		t.Fatal(err)
	}
	reversed := kbEntries()
	reversed[0], reversed[1] = reversed[1], reversed[0]
	second, err := NewKnowledgeBase(reversed)
	if err != nil {
		t.Fatal(err)
	}
	if first.Digest() != second.Digest() {
		t.Fatalf("digest depends on input order: %s vs %s", first.Digest(), second.Digest())
	}
	if !strings.HasPrefix(first.Digest(), "sha256:") {
		t.Fatalf("digest = %q", first.Digest())
	}

	edited := kbEntries()
	edited[0].Command = "curl -sS --path-as-is \"http://<target>/other\""
	changed, err := NewKnowledgeBase(edited)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Digest() == first.Digest() {
		t.Fatal("editing a command did not change the base digest")
	}
	if changed.Entries()[0].CommandDigest() == first.Entries()[0].CommandDigest() {
		t.Fatal("editing a command did not change the entry digest")
	}

	rangeEntry := KnowledgeEntry{
		ID: "range", Service: "s", VersionMin: "1.0", VersionMax: "2.0",
		Description: "d", Command: "c",
	}
	rangeBase, err := NewKnowledgeBase([]KnowledgeEntry{rangeEntry})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*KnowledgeEntry)
	}{
		{"minimum", func(entry *KnowledgeEntry) { entry.VersionMin = "1.1" }},
		{"maximum", func(entry *KnowledgeEntry) { entry.VersionMax = "2.1" }},
		{"maximum exclusivity", func(entry *KnowledgeEntry) { entry.VersionMaxExclusive = true }},
	} {
		t.Run("range "+tc.name, func(t *testing.T) {
			edited := rangeEntry
			tc.edit(&edited)
			changed, err := NewKnowledgeBase([]KnowledgeEntry{edited})
			if err != nil {
				t.Fatal(err)
			}
			if changed.Digest() == rangeBase.Digest() {
				t.Fatalf("editing range %s did not change the base digest", tc.name)
			}
		})
	}
}

func TestKnowledgeBaseRejectsMalformedEntries(t *testing.T) {
	valid := func() KnowledgeEntry {
		return KnowledgeEntry{ID: "i", Service: "s", Description: "d", Command: "c"}
	}
	cases := []struct {
		name  string
		entry KnowledgeEntry
		want  string
	}{
		{"missing id", KnowledgeEntry{Service: "s", Description: "d", Command: "c"}, "id is required"},
		{"missing service", KnowledgeEntry{ID: "i", Description: "d", Command: "c"}, "service is required"},
		{"missing command", KnowledgeEntry{ID: "i", Service: "s", Description: "d"}, "command is required"},
		{"multiline command", KnowledgeEntry{ID: "i", Service: "s", Description: "d", Command: "a\nb"}, "single line"},
		{"nul byte", KnowledgeEntry{ID: "i", Service: "s", Description: "d", Command: "a\x00b"}, "NUL"},
		{"prefix and minimum", func() KnowledgeEntry {
			entry := valid()
			entry.VersionPrefix = "2.4"
			entry.VersionMin = "2.4.0"
			return entry
		}(), "ambiguous"},
		{"prefix and maximum", func() KnowledgeEntry {
			entry := valid()
			entry.VersionPrefix = "2.4"
			entry.VersionMax = "2.5"
			return entry
		}(), "ambiguous"},
		{"malformed minimum", func() KnowledgeEntry {
			entry := valid()
			entry.VersionMin = "2.x"
			return entry
		}(), "version minimum"},
		{"malformed maximum", func() KnowledgeEntry {
			entry := valid()
			entry.VersionMax = "3.0.0-rcx"
			return entry
		}(), "version maximum"},
		{"exclusive maximum without maximum", func() KnowledgeEntry {
			entry := valid()
			entry.VersionMaxExclusive = true
			return entry
		}(), "exclusive"},
		{"inverted range", func() KnowledgeEntry {
			entry := valid()
			entry.VersionMin = "2.0"
			entry.VersionMax = "1.9"
			return entry
		}(), "range"},
		{"empty exclusive range", func() KnowledgeEntry {
			entry := valid()
			entry.VersionMin = "2.0"
			entry.VersionMax = "2.0"
			entry.VersionMaxExclusive = true
			return entry
		}(), "empty"},
		{"minimum whitespace", func() KnowledgeEntry {
			entry := valid()
			entry.VersionMin = " 2.0"
			return entry
		}(), "version minimum"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewKnowledgeBase([]KnowledgeEntry{tc.entry}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}

	duplicated := kbEntries()
	duplicated = append(duplicated, duplicated[0])
	if _, err := NewKnowledgeBase(duplicated); err == nil || !strings.Contains(err.Error(), "duplicated") {
		t.Fatalf("duplicate id error = %v", err)
	}
	if _, err := NewKnowledgeBase(nil); err == nil {
		t.Fatal("empty base accepted")
	}
}

func TestKnowledgeBaseCandidatesMatchServiceAndVersionPrefix(t *testing.T) {
	base, err := NewKnowledgeBase(kbEntries())
	if err != nil {
		t.Fatal(err)
	}

	exact := base.Candidates([]string{"Apache/2.4.49 (Ubuntu) Server at lab"}, 3)
	if len(exact) != 1 || exact[0].ID != "apache-traversal" {
		t.Fatalf("candidates = %+v, want apache-traversal", exact)
	}

	// Same service, different version: the prefix is a real constraint, not a
	// suggestion.
	other := base.Candidates([]string{"Apache/2.4.51 (Ubuntu)"}, 3)
	if len(other) != 0 {
		t.Fatalf("version-prefixed entry matched the wrong version: %+v", other)
	}

	// No version prefix means service alone is enough.
	anon := base.Candidates([]string{"220 (vsFTPd not-a-version)", "ftp ready"}, 3)
	if len(anon) != 1 || anon[0].ID != "ftp-anon" {
		t.Fatalf("candidates = %+v, want ftp-anon", anon)
	}

	if got := base.Candidates([]string{"nothing relevant"}, 3); len(got) != 0 {
		t.Fatalf("unexpected candidates: %+v", got)
	}
	if got := base.Candidates([]string{"Apache/2.4.49"}, 0); got != nil {
		t.Fatalf("zero limit returned %+v", got)
	}
}

func TestKnowledgeBaseCandidatesMatchVersionRanges(t *testing.T) {
	base, err := NewKnowledgeBase([]KnowledgeEntry{
		{ID: "exact", Service: "apache", VersionMin: "2.4.49", VersionMax: "2.4.49", Description: "d", Command: "c"},
		{ID: "bounded", Service: "nginx", VersionMin: "1.2", VersionMax: "2.0", VersionMaxExclusive: true, Description: "d", Command: "c"},
		{ID: "minimum", Service: "minimum-service", VersionMin: "2.0", Description: "d", Command: "c"},
		{ID: "maximum", Service: "maximum-service", VersionMax: "2.0", Description: "d", Command: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		banner string
		want   []string
	}{
		{"exact version", "Apache/2.4.49 (Ubuntu)", []string{"exact"}},
		{"exact version with v prefix", "Apache/v2.4.49", []string{"exact"}},
		{"exact version with build suffix", "Apache/2.4.49-1ubuntu1", []string{"exact"}},
		{"below exact", "Apache/2.4.48 (Ubuntu)", nil},
		{"above exact", "Apache/2.4.50 (Ubuntu)", nil},
		{"inclusive minimum", "nginx/1.2", []string{"bounded"}},
		{"inside range", "nginx/1.9.9", []string{"bounded"}},
		{"exclusive maximum boundary", "nginx/2.0", nil},
		{"above exclusive maximum", "nginx/2.0.1", nil},
		{"minimum only", "minimum-service/2.1", []string{"minimum"}},
		{"below minimum only", "minimum-service/1.9", nil},
		{"maximum only", "maximum-service/2.0", []string{"maximum"}},
		{"above maximum only", "maximum-service/2.1", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := base.Candidates([]string{tc.banner}, 10)
			if len(got) != len(tc.want) {
				t.Fatalf("candidates = %+v, want IDs %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i].ID != tc.want[i] {
					t.Fatalf("candidates = %+v, want IDs %v", got, tc.want)
				}
			}
		})
	}
}

func TestKnowledgeBaseCandidatesMatchSuffixesAndPrereleases(t *testing.T) {
	base, err := NewKnowledgeBase([]KnowledgeEntry{
		{ID: "openssl", Service: "openssl", VersionMin: "1.0.2a", VersionMax: "1.0.2m", VersionMaxExclusive: true, Description: "d", Command: "c"},
		{ID: "node", Service: "node", VersionMin: "3.0.0-alpha", VersionMax: "3.0.0", VersionMaxExclusive: true, Description: "d", Command: "c"},
		{ID: "openssh", Service: "openssh", VersionMin: "8.2p1", VersionMax: "8.2p2", VersionMaxExclusive: true, Description: "d", Command: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		banner string
		wantID string
	}{
		{"OpenSSL/1.0.2k", "openssl"},
		{"Node.js/3.0.0-rc1", "node"},
		{"OpenSSH_8.2p1", "openssh"},
	}
	for _, tc := range cases {
		t.Run(tc.wantID, func(t *testing.T) {
			got := base.Candidates([]string{tc.banner}, 10)
			if len(got) != 1 || got[0].ID != tc.wantID {
				t.Fatalf("candidates = %+v, want %s", got, tc.wantID)
			}
		})
	}

	for _, banner := range []string{"OpenSSL/1.0.2m", "Node.js/3.0.0", "OpenSSH_8.2p2"} {
		if got := base.Candidates([]string{banner}, 10); len(got) != 0 {
			t.Fatalf("boundary banner %q matched: %+v", banner, got)
		}
	}
}

func TestKnowledgeBaseCandidatesFailClosedOnMalformedVersions(t *testing.T) {
	base, err := NewKnowledgeBase([]KnowledgeEntry{{
		ID: "range", Service: "apache", VersionMin: "2.0", VersionMax: "3.0",
		Description: "d", Command: "c",
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, banner := range []string{"Apache/2.x.49", "Apache/build2.x.49", "Apache/not-a-version", "Apache/2.4.49-rcx"} {
		if got := base.Candidates([]string{banner}, 10); len(got) != 0 {
			t.Fatalf("malformed banner %q matched: %+v", banner, got)
		}
	}
}

func TestKnowledgeBaseCandidatesAreDeterministicAndLimited(t *testing.T) {
	base, err := NewKnowledgeBase([]KnowledgeEntry{
		{ID: "charlie", Service: "widget", Description: "d", Command: "c"},
		{ID: "alpha", Service: "widget", Description: "d", Command: "c"},
		{ID: "bravo", Service: "widget", Description: "d", Command: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		got := base.Candidates([]string{"widget/9.9.9"}, 2)
		if len(got) != 2 || got[0].ID != "alpha" || got[1].ID != "bravo" {
			t.Fatalf("candidates = %+v, want deterministic alpha/bravo prefix", got)
		}
	}
}

func TestParseVersionOrdering(t *testing.T) {
	for _, raw := range []string{
		"2.4.49", "2.4", "2", "v2.4.49", "1.2.3p1", "8.2p1", "7.4.33",
		"1.0.2k", "3.0.0-rc1", "2.4.49-1ubuntu1",
	} {
		if _, ok := parseVersion(raw); !ok {
			t.Fatalf("parseVersion(%q) failed", raw)
		}
	}

	ordered := [][2]string{
		{"2", "2.4"},
		{"2.4", "2.4.49"},
		{"1.0.2a", "1.0.2k"},
		{"3.0.0-alpha1", "3.0.0-beta1"},
		{"3.0.0-beta1", "3.0.0-rc1"},
		{"3.0.0-rc1", "3.0.0"},
		{"1.2.3", "1.2.3p1"},
		{"1.2.3p1", "1.2.3p2"},
		{"8.2", "8.2p1"},
	}
	for _, pair := range ordered {
		left, ok := parseVersion(pair[0])
		if !ok {
			t.Fatalf("parseVersion(%q) failed", pair[0])
		}
		right, ok := parseVersion(pair[1])
		if !ok {
			t.Fatalf("parseVersion(%q) failed", pair[1])
		}
		if got := compareVersions(left, right); got >= 0 {
			t.Fatalf("compareVersions(%q, %q) = %d, want < 0", pair[0], pair[1], got)
		}
	}

	for _, pair := range [][2]string{
		{"2.4", "2.4.0"},
		{"v2.4.49", "2.4.49"},
		{"2.4.49-1ubuntu1", "2.4.49"},
	} {
		left, _ := parseVersion(pair[0])
		right, _ := parseVersion(pair[1])
		if got := compareVersions(left, right); got != 0 {
			t.Fatalf("compareVersions(%q, %q) = %d, want 0", pair[0], pair[1], got)
		}
	}

	for _, raw := range []string{"", "v", "2.", "2..4", "2.x", "3.0.0-rcx", "3.0.0-", "1.0.2k!"} {
		if parsed, ok := parseVersion(raw); ok {
			t.Fatalf("parseVersion(%q) = %+v, want failure", raw, parsed)
		}
	}
}

func TestKnowledgeRetrieverIsOptional(t *testing.T) {
	if KnowledgeOf(nil) != nil {
		t.Fatal("nil pack reported a knowledge base")
	}
}
