package v6

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSealedTextAndJSONRedactRegisteredSecrets(t *testing.T) {
	redactor := NewRedactor("supersecret")
	text := SealText(redactor, "token=supersecret")
	if text.String() != "token="+RedactedValue {
		t.Fatalf("sealed text = %q", text.String())
	}
	payload, err := SealJSON(redactor, []byte(`{"supersecret":"value","flag":"flag{keep}","nested":["supersecret"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload.Bytes()), "supersecret") {
		t.Fatalf("sealed payload leaked secret: %s", payload.Bytes())
	}
	if !strings.Contains(string(payload.Bytes()), "flag{keep}") {
		t.Fatalf("flag-shaped deliverable was incorrectly removed: %s", payload.Bytes())
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded[RedactedValue]; !ok {
		t.Fatalf("redacted key missing: %#v", decoded)
	}
}

func TestSealedValuesRejectZeroAndMalformedInput(t *testing.T) {
	var zero SealedText
	if _, err := zero.MarshalJSON(); err == nil {
		t.Fatal("zero SealedText marshaled")
	}
	var zeroJSON SealedJSON
	if _, err := zeroJSON.MarshalJSON(); err == nil {
		t.Fatal("zero SealedJSON marshaled")
	}
	if _, err := SealJSON(NewRedactor(), []byte(`{`)); err == nil {
		t.Fatal("malformed JSON was sealed")
	}
}

func TestSealedJSONRoundTrip(t *testing.T) {
	sealed, err := SealJSON(NewRedactor("secret"), []byte(`{"b":2,"a":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(sealed)
	if err != nil {
		t.Fatal(err)
	}
	var restored SealedJSON
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if string(restored.Bytes()) != string(sealed.Bytes()) {
		t.Fatalf("round trip = %s, want %s", restored.Bytes(), sealed.Bytes())
	}
}
