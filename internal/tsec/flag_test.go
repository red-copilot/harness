package tsec

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/red-copilot/harness/platform/protocol"
)

func TestExtractFlagsFromMarkersAndBareValues(t *testing.T) {
	text := `found HARNESS_FLAG=flag{one}, then FLAG{two} and flag{one}; ignore flag{...} and flag{<value>}`
	got := ExtractFlags(text)
	want := []string{"flag{one}", "FLAG{two}"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
}

func TestExtractFlagsFromFacts(t *testing.T) {
	facts := []protocol.FactView{
		{Description: "captured HARNESS_FLAG=flag{one}", Payload: json.RawMessage(`{"note":"none"}`)},
		{Description: "another", Payload: json.RawMessage(`{"flag":"flag{two}"}`)},
	}
	got := ExtractFlagsFromFacts(facts)
	if !reflect.DeepEqual(got, []string{"flag{one}", "flag{two}"}) {
		t.Fatalf("flags = %v", got)
	}
}

func TestMaskFlag(t *testing.T) {
	if got := MaskFlag("flag{secret}"); got != "flag{redacted}" {
		t.Fatalf("masked = %q", got)
	}
	if got := MaskFlag("plain"); got != "[redacted-flag]" {
		t.Fatalf("plain masked = %q", got)
	}
}
