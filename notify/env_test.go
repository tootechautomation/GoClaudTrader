package notify

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "\ufeff# comment\r\nexport GTT_A=\"one\"\r\nGTT_B = 123:ab=c\r\nGTT_C=file\r\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"GTT_A", "GTT_B"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("GTT_C", "shell")
	if err := LoadEnv(path); err != nil {
		t.Fatal(err)
	}
	if a, b, c := os.Getenv("GTT_A"), os.Getenv("GTT_B"), os.Getenv("GTT_C"); a != "one" || b != "123:ab=c" || c != "shell" {
		t.Fatalf("got %q %q %q", a, b, c)
	}
	if err := LoadEnv(path + ".missing"); err != nil {
		t.Fatal(err)
	}
}
