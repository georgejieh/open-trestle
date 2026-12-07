package pathrole

import "testing"

func TestClassify(t *testing.T) {
	for path, want := range map[string]Role{
		"README.md": Docs, "README": Docs, "LICENSE.txt": Docs, "docs/HISTORY.md": Docs, "SECURITY": Docs,
		"README.go": Source, "store/history.go": Source, "auth/security.go": Source, "pkg/license.py": Source,
		"internal/spec/validate.go": Test, "auth/security_test.go": Test, "vendor/x/readme.go": Vendored,
	} {
		if got := Classify(path); got != want {
			t.Errorf("Classify(%q) = %s, want %s", path, got, want)
		}
	}
}
