package social

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsPrismManagedJava(t *testing.T) {
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	bin := filepath.Join(base, "PrismLauncher", "java", "java-runtime-epsilon", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"java.exe", "javaw.exe", "other.exe"} {
		file := filepath.Join(bin, name)
		if err := os.WriteFile(file, []byte("test data"), 0600); err != nil {
			t.Fatal(err)
		}
		if managedPackJava(filepath.ToSlash(file)) != (name != "other.exe") {
			t.Fatal("unexpected runtime decision", name)
		}
	}
}
