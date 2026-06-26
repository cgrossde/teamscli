package trouter

import (
	"encoding/json"
	"testing"
)

func TestDecodeBody_PlainJSON(t *testing.T) {
	input := []byte(`{"type":"EventMessage","id":"123"}`)
	got, err := DecodeBody(input)
	if err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	if string(got) != string(input) {
		t.Errorf("got %q want %q", got, input)
	}
}

func TestDecodeBody_GzipBase64(t *testing.T) {
	original := `{"type":"EventMessage","id":"456","content":"hello"}`
	encoded, err := GzipBase64Encode([]byte(original))
	if err != nil {
		t.Fatalf("GzipBase64Encode: %v", err)
	}

	got, err := DecodeBody([]byte(encoded))
	if err != nil {
		t.Fatalf("DecodeBody: %v", err)
	}
	if string(got) != original {
		t.Errorf("got %q want %q", got, original)
	}
}

func TestDecodeBody_QuotedGzipBase64(t *testing.T) {
	original := `{"type":"text","value":42}`
	encoded, err := GzipBase64Encode([]byte(original))
	if err != nil {
		t.Fatalf("GzipBase64Encode: %v", err)
	}
	// Wrap in JSON string quotes as the wire format sometimes does.
	quoted := `"` + encoded + `"`

	got, err := DecodeBody([]byte(quoted))
	if err != nil {
		t.Fatalf("DecodeBody quoted: %v", err)
	}
	if string(got) != original {
		t.Errorf("got %q want %q", got, original)
	}
}

func TestUnwrapCP(t *testing.T) {
	inner := `{"type":"EventMessage","imdisplayname":"Alice"}`
	encoded, err := GzipBase64Encode([]byte(inner))
	if err != nil {
		t.Fatalf("GzipBase64Encode: %v", err)
	}
	outer := map[string]string{"cp": encoded}
	outerBytes, _ := json.Marshal(outer)

	got, err := UnwrapCP(outerBytes)
	if err != nil {
		t.Fatalf("UnwrapCP: %v", err)
	}
	if string(got) != inner {
		t.Errorf("got %q want %q", got, inner)
	}
}

func TestUnwrapGP(t *testing.T) {
	inner := `{"type":"presence","mri":"8:orgid:abc"}`
	encoded, err := GzipBase64Encode([]byte(inner))
	if err != nil {
		t.Fatalf("GzipBase64Encode: %v", err)
	}
	outer := map[string]string{"gp": encoded}
	outerBytes, _ := json.Marshal(outer)

	got, err := UnwrapCP(outerBytes)
	if err != nil {
		t.Fatalf("UnwrapCP (gp): %v", err)
	}
	if string(got) != inner {
		t.Errorf("got %q want %q", got, inner)
	}
}

func TestUnwrapCP_NoField(t *testing.T) {
	// When neither cp nor gp is present, body is returned as-is.
	plain := `{"url":"/messaging","body":{}}`
	got, err := UnwrapCP([]byte(plain))
	if err != nil {
		t.Fatalf("UnwrapCP: %v", err)
	}
	if string(got) != plain {
		t.Errorf("got %q want %q", got, plain)
	}
}

func TestDecodeBody_Empty(t *testing.T) {
	got, err := DecodeBody(nil)
	if err != nil {
		t.Fatalf("DecodeBody(nil): %v", err)
	}
	if len(got) != 0 {
		t.Errorf("expected empty, got %q", got)
	}
}

func TestGzipRoundtrip(t *testing.T) {
	original := []byte(`{"key":"value with unicode: ☺ and special: \n\t"}`)
	encoded, err := GzipBase64Encode(original)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeBody([]byte(encoded))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(decoded) != string(original) {
		t.Errorf("roundtrip failed: got %q want %q", decoded, original)
	}
}
