package drive

import "testing"

func TestSettingsFillMissingTypesWithDefaults(t *testing.T) {
	s, err := Settings{PrivateByDefault: map[string]bool{"images": true, "documents": false}}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"images": true, "videos": false, "audio": true, "documents": false, "archives": true, "other": true}
	for c, private := range want {
		if s.PrivateByDefault[c] != private {
			t.Errorf("%s: private = %v, want %v", c, s.PrivateByDefault[c], private)
		}
	}
	if _, err := (Settings{PrivateByDefault: map[string]bool{"pictures": true}}).normalized(); err == nil {
		t.Error("unknown types should be rejected")
	}
}
