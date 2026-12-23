package redact

import (
	"strings"
	"testing"
)

func TestRedactsKnownKeyShapes(t *testing.T) {
	cases := map[string]string{
		"AIzaSyDUMMYTESTKEY000000000000000000000":             "google-api-key",
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz123456":       "anthropic-api-key",
		"sk-proj-abcdefghijklmnopqrstuvwxyz123456":            "openai-api-key",
		"AKIAIOSFODNN7EXAMPLE":                                "aws-access-key",
		"ghp_abcdefghijklmnopqrstuvwxyz0123456789":            "github-token",
		"xoxb-123456789012-abcdef":                            "slack-token",
		"Bearer abcdefghijklmnopqrstuvwxyz123456":             "bearer-token",
	}
	for in, kind := range cases {
		out := Text("key=" + in + " end")
		if strings.Contains(out, in) {
			t.Fatalf("%s not redacted: %s", kind, out)
		}
		if !strings.Contains(out, "[REDACTED:"+kind+"]") {
			t.Fatalf("missing marker for %s: %s", kind, out)
		}
	}
}

func TestRedactsPEMBlock(t *testing.T) {
	pem := "-----BEGIN RSA PRIVATE KEY-----\nMIIEow\nsecret\n-----END RSA PRIVATE KEY-----"
	out := Text("before\n" + pem + "\nafter")
	if strings.Contains(out, "MIIEow") || !strings.Contains(out, "[REDACTED:pem-private-key]") {
		t.Fatalf("pem not redacted: %s", out)
	}
	if !strings.Contains(out, "before") || !strings.Contains(out, "after") {
		t.Fatal("surrounding text must survive")
	}
}

func TestLeavesNormalTextAlone(t *testing.T) {
	in := "func main() { fmt.Println(\"sk-short\") } // token discussion, no secrets"
	if Text(in) != in || Changed(in) {
		t.Fatal("normal code must not be redacted")
	}
}

func TestDeterministic(t *testing.T) {
	in := "AIzaSyDUMMYTESTKEY000000000000000000000 and AKIAIOSFODNN7EXAMPLE"
	a, b := Text(in), Text(in)
	if a != b {
		t.Fatal("redaction must be deterministic")
	}
}