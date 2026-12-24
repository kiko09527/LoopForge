package httpapi

import (
	"os"
	"strings"
	"testing"
)

func TestProjectRepositoryCatalog(t *testing.T) {
	path := t.TempDir() + "/catalog.json"
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", path)
	a := `{"name":"one","url":"http://git.internal.test/team/one.git"}`
	b := `{"name":"two","url":"http://git.internal.test/team/two.git","defaultBranch":"main"}`
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("[" + a + "," + b + "]")
	rows, err := repositoryCatalog()
	if err != nil || len(rows) != 2 || rows[0].DefaultBranch != "master" || rows[1].DefaultBranch != "main" {
		t.Fatal(rows, err)
	}
	for _, bad := range []string{"[" + a + "," + a + "]", "[" + strings.Replace(a, "http://", "http://user:secret@", 1) + "]", "[" + strings.Repeat(a+",", 20) + b + "]", "null"} {
		write(bad)
		if _, err := repositoryCatalog(); err == nil {
			t.Fatal("accepted invalid catalog")
		}
	}
}
