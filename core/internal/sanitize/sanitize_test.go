package sanitize

import "testing"

func TestHashSessionID(t *testing.T) {
	h1 := HashSessionID("salt-1", "session-abc")
	h2 := HashSessionID("salt-1", "session-abc")
	h3 := HashSessionID("salt-2", "session-abc")

	if h1 != h2 {
		t.Fatalf("expected deterministic hash, got %q != %q", h1, h2)
	}
	if len(h1) != 16 {
		t.Fatalf("expected 16-char hash, got %d (%q)", len(h1), h1)
	}
	if h1 == h3 {
		t.Fatalf("expected different hash for different salts")
	}
	if got := HashSessionID("salt-1", ""); got != "unknown" {
		t.Fatalf("expected unknown for empty session id, got %q", got)
	}
}

func TestSanitizeProjectTag(t *testing.T) {
	cases := []struct {
		raw  string
		mode string
		want string
	}{
		{`C:\Users\alice\work\unianx-usagesc-system\`, "basename", "unianx-usagesc-system"},
		{`/Users/alice/projects/secret-app`, "basename", "secret-app"},
		{`-Users-alice-projects-myproj`, "basename", "myproj"},
		{`/Users/alice/projects/secret-app`, "none", ""},
		{"", "basename", ""},
	}
	for _, tc := range cases {
		if got := SanitizeProjectTag(tc.raw, tc.mode); got != tc.want {
			t.Errorf("SanitizeProjectTag(%q, %q) = %q, want %q", tc.raw, tc.mode, got, tc.want)
		}
	}

	hashed := SanitizeProjectTag(`/Users/alice/projects/secret-app`, "hash")
	if len(hashed) != 15 || hashed[:5] != "proj-" {
		t.Fatalf("unexpected hashed project tag: %q", hashed)
	}
}

func TestEstimateTokens(t *testing.T) {
	if got := EstimateTokens(""); got != 0 {
		t.Fatalf("expected 0 for empty text, got %d", got)
	}
	if got := EstimateTokens("abcdefgh"); got != 2 {
		t.Fatalf("expected 2 tokens for 8 ascii chars, got %d", got)
	}
	// 3 CJK chars -> ceil(3 / 1.5) = 2
	if got := EstimateTokens("你好啊"); got != 2 {
		t.Fatalf("expected 2 tokens for 3 CJK chars, got %d", got)
	}
}
