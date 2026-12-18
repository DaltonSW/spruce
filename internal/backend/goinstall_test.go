package backend

import (
	"reflect"
	"runtime/debug"
	"testing"
)

func TestParseBuildInfo(t *testing.T) {
	bi := &debug.BuildInfo{
		Path: "golang.org/x/tools/gopls",
		Main: debug.Module{Path: "golang.org/x/tools/gopls", Version: "v0.14.2"},
	}
	b, ok := parseBuildInfo("gopls", bi)
	if !ok {
		t.Fatal("parseBuildInfo: ok = false, want true")
	}
	if b.name != "gopls" || b.pkg != "golang.org/x/tools/gopls" ||
		b.module != "golang.org/x/tools/gopls" || b.version != "v0.14.2" {
		t.Errorf("parseBuildInfo = %+v, want name=gopls pkg=mod=golang.org/x/tools/gopls version=v0.14.2", b)
	}
}

// The package path can differ from the module path (a /cmd/... subpackage).
func TestParseBuildInfoSubpackage(t *testing.T) {
	bi := &debug.BuildInfo{
		Path: "golang.org/x/tools/cmd/callgraph",
		Main: debug.Module{Path: "golang.org/x/tools", Version: "v0.42.0"},
	}
	b, ok := parseBuildInfo("callgraph", bi)
	if !ok {
		t.Fatal("parseBuildInfo: ok = false, want true")
	}
	if b.module != "golang.org/x/tools" || b.pkg != "golang.org/x/tools/cmd/callgraph" {
		t.Errorf("parseBuildInfo = %+v, want module=golang.org/x/tools pkg=.../cmd/callgraph", b)
	}
}

// Binaries built from local source, and nil/missing module info, have no
// upstream version and must be skipped.
func TestParseBuildInfoSkips(t *testing.T) {
	cases := map[string]*debug.BuildInfo{
		"nil":    nil,
		"devel":  {Path: "example.com/x", Main: debug.Module{Path: "example.com/x", Version: "(devel)"}},
		"no mod": {Path: "example.com/x"},
		"no ver": {Path: "example.com/x", Main: debug.Module{Path: "example.com/x"}},
	}
	for name, bi := range cases {
		if _, ok := parseBuildInfo("x", bi); ok {
			t.Errorf("%s: parseBuildInfo ok = true, want false", name)
		}
	}
	// Missing Path still works — pkg falls back to the module path.
	bi := &debug.BuildInfo{Main: debug.Module{Path: "example.com/x", Version: "v1.0.0"}}
	if b, ok := parseBuildInfo("x", bi); !ok || b.pkg != "example.com/x" {
		t.Errorf("no path: got %+v ok=%v, want pkg falls back to module", b, ok)
	}
}

func TestParseGoLatestList(t *testing.T) {
	const out = "golang.org/x/tools/gopls\tv0.16.0\t\n" +
		"example.com/private/mod\t\tmodule example.com/private/mod: not found\n" +
		"github.com/junegunn/fzf\tv0.54.0\t\n"

	got := parseGoLatestList(out)
	want := map[string]string{
		"golang.org/x/tools/gopls": "v0.16.0",
		"github.com/junegunn/fzf":  "v0.54.0",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseGoLatestList:\n got %+v\nwant %+v", got, want)
	}
}
