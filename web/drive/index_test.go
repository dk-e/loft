package drive

import "testing"

func TestPrivateKeyMapping(t *testing.T) {
	if got := toStorage("Docs/a.pdf", true); got != "_private/Docs/a.pdf" {
		t.Fatalf("toStorage private: %s", got)
	}
	if got := toStorage("Docs/a.pdf", false); got != "Docs/a.pdf" {
		t.Fatalf("toStorage public: %s", got)
	}
	if l, p := toLogical("_private/Docs/a.pdf"); l != "Docs/a.pdf" || !p {
		t.Fatalf("toLogical private: %s %v", l, p)
	}
	if l, p := toLogical("shot.png"); l != "shot.png" || p {
		t.Fatalf("toLogical public: %s %v", l, p)
	}
}

func TestPrivateAreaIsNotAddressable(t *testing.T) {
	for _, k := range []string{"_private", "_private/", "_private/x.txt", ".loft/settings.json"} {
		if validKey(k) {
			t.Errorf("%q should be rejected", k)
		}
	}
	if !validKey("_privateish/x.txt") {
		t.Error("only the exact prefix is reserved")
	}
}
