package backend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/godbus/dbus/v5"

	"go.dalton.dog/spruce/internal/core"
)

func TestParseSourceRPM(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"sssd-2.13.2-2.fc45.src.rpm", "sssd"},
		{"kde-settings-44.1-1.fc45.src.rpm", "kde-settings"},
		{"ntfs-3g-system-compression-1.1-7.fc45.src.rpm", "ntfs-3g-system-compression"},
		{"nvidia-kmod-620.85.02-1.fc45.nosrc.rpm", "nvidia-kmod"},
		{"(none)", ""},
		{"", ""},
		{"broken", ""},
	}
	for _, tc := range cases {
		if got := parseSourceRPM(tc.in); got != tc.want {
			t.Errorf("parseSourceRPM(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseRPMSources(t *testing.T) {
	raw := "sssd-common\tx86_64\tsssd-2.13.2-2.fc45.src.rpm\n" +
		"package missing-pkg is not installed\n" +
		"lame-libs\tx86_64\tlame-4.1-2.fc45.src.rpm\n" +
		"lame-libs\ti686\tlame-4.1-2.fc45.src.rpm\n"
	got := parseRPMSources(raw)
	for k, want := range map[string]string{
		"sssd-common;x86_64": "sssd",
		"sssd-common":        "sssd",
		"lame-libs;x86_64":   "lame",
		"lame-libs;i686":     "lame",
	} {
		if got[k] != want {
			t.Errorf("parseRPMSources[%q] = %q, want %q", k, got[k], want)
		}
	}
	if _, has := got["missing-pkg"]; has {
		t.Error("unexpected entry for uninstalled package")
	}
}

func TestParseDPKGSources(t *testing.T) {
	raw := "libssl3t64\tamd64\topenssl\n" +
		"openssl\tamd64\t\n" +
		"libssl3t64\ti386\topenssl\n"
	got := parseDPKGSources(raw)
	if got["libssl3t64;amd64"] != "openssl" || got["libssl3t64;i386"] != "openssl" || got["openssl;amd64"] != "openssl" {
		t.Errorf("unexpected dpkg sources: %+v", got)
	}
}

func TestResolvePacmanSources(t *testing.T) {
	dir := t.TempDir()
	writeDesc := func(pkgDir, body string) {
		t.Helper()
		p := filepath.Join(dir, pkgDir)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "desc"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeDesc("mesa-1:25.0-1", "%NAME%\nmesa\n\n%BASE%\nmesa\n\n%ARCH%\nx86_64\n")
	writeDesc("vulkan-radeon-1:25.0-1", "%NAME%\nvulkan-radeon\n\n%BASE%\nmesa\n\n%ARCH%\nx86_64\n")
	writeDesc("unrelated-1.0-1", "%NAME%\nunrelated\n\n%BASE%\nunrelated\n\n%ARCH%\nx86_64\n")

	got := resolvePacmanSources(dir, []string{"mesa", "vulkan-radeon"})
	if got["mesa;x86_64"] != "mesa" || got["vulkan-radeon;x86_64"] != "mesa" {
		t.Errorf("unexpected pacman sources: %+v", got)
	}
	if _, has := got["unrelated"]; has {
		t.Error("unrequested package should not be scanned")
	}
}

func TestCondenseBySourcePackage(t *testing.T) {
	raw := []core.Update{
		{Name: "sssd-common", CurrentVersion: "2.13.2-2.fc45", NewVersion: "2.13.3-1.fc45", Source: "system", Ref: "sssd-common;2.13.3-1.fc45;x86_64;updates", SizeBytes: 1_800_000, Kind: "package"},
		{Name: "libsss_certmap", CurrentVersion: "2.13.2-2.fc45", NewVersion: "2.13.3-1.fc45", Source: "system", Ref: "libsss_certmap;2.13.3-1.fc45;x86_64;updates", SizeBytes: 100_000, Kind: "package"},
		{Name: "sssd-kcm", CurrentVersion: "2.13.2-2.fc45", NewVersion: "2.13.3-1.fc45", Source: "system", Ref: "sssd-kcm;2.13.3-1.fc45;x86_64;updates", SizeBytes: 120_000, Kind: "package"},
		{Name: "ostree-libs", CurrentVersion: "2026.4-1.fc45", NewVersion: "2026.8-1.fc45", Source: "system", Ref: "ostree-libs;2026.8-1.fc45;x86_64;updates", SizeBytes: 500_000, Kind: "package"},
		{Name: "brlapi", CurrentVersion: "0.8.8-9.fc45", NewVersion: "0.8.8-10.fc45", Source: "system", Ref: "brlapi;0.8.8-10.fc45;x86_64;updates", SizeBytes: 50_000, Kind: "package"},
		{Name: "brltty", CurrentVersion: "6.9.1-9.fc45", NewVersion: "6.9.1-10.fc45", Source: "system", Ref: "brltty;6.9.1-10.fc45;x86_64;updates", SizeBytes: 300_000, Kind: "package"},
		// Multilib twins where only the library (not main "lame") is updating.
		{Name: "lame-libs", CurrentVersion: "4.1-1.fc45", NewVersion: "4.1-2.fc45", Source: "system", Ref: "lame-libs;4.1-2.fc45;x86_64;updates", SizeBytes: 200_000, Kind: "package"},
		{Name: "lame-libs", CurrentVersion: "4.1-1.fc45", NewVersion: "4.1-2.fc45", Source: "system", Ref: "lame-libs;4.1-2.fc45;i686;updates", SizeBytes: 180_000, Kind: "package"},
	}
	sources := map[string]string{
		"sssd-common;x86_64":    "sssd",
		"libsss_certmap;x86_64": "sssd",
		"sssd-kcm;x86_64":       "sssd",
		"ostree-libs;x86_64":    "ostree",
		"brlapi;x86_64":         "brltty",
		"brltty;x86_64":         "brltty",
		"lame-libs;x86_64":      "lame",
		"lame-libs;i686":        "lame",
	}

	got := condensePackageKitUpdates(raw, sources, nil)
	if len(got) != 4 {
		t.Fatalf("condensed len = %d, want 4: %+v", len(got), got)
	}
	// Alphabetical order: brltty, lame-libs, ostree-libs, sssd.
	wantOrder := []string{"brltty", "lame-libs", "ostree-libs", "sssd"}
	for i, w := range wantOrder {
		if got[i].Name != w {
			t.Errorf("got[%d].Name = %q, want %q", i, got[i].Name, w)
		}
	}

	// Exact-match member ("brltty") supplies canonical version over subpackage ("brlapi").
	if got[0].NewVersion != "6.9.1-10.fc45" || got[0].SizeBytes != 350_000 || len(got[0].Members) != 2 {
		t.Errorf("brltty group = %+v", got[0])
	}
	// Multilib twins keep their shared package name ("lame-libs"), not "lame".
	if got[1].DisplayName() != "lame-libs (+1)" || got[1].SizeBytes != 380_000 || len(got[1].Members) != 2 {
		t.Errorf("lame-libs multilib group = %+v", got[1])
	}
	// Standalone package keeps its real name ("ostree-libs") and nil Members.
	if got[2].Members != nil || got[2].PackageCount() != 1 {
		t.Errorf("standalone ostree-libs should not have Members: %+v", got[2])
	}
	// sssd sums all 3 members.
	if got[3].DisplayName() != "sssd (+2)" || got[3].SizeBytes != 2_020_000 || got[3].PackageCount() != 3 {
		t.Errorf("sssd group = %+v", got[3])
	}
	// Flattening recovers every underlying package_id.
	if flat := pkPlanMembers(got); len(flat) != len(raw) {
		t.Errorf("pkPlanMembers len = %d, want %d", len(flat), len(raw))
	}
}

func TestCondenseByDetailsURLFallback(t *testing.T) {
	raw := []core.Update{
		{Name: "sssd-common", NewVersion: "2.13.3-1.fc45", Source: "system", Ref: "sssd-common;2.13.3-1.fc45;x86_64;updates"},
		{Name: "sssd-client", NewVersion: "2.13.3-1.fc45", Source: "system", Ref: "sssd-client;2.13.3-1.fc45;x86_64;updates"},
		{Name: "libsss_certmap", NewVersion: "2.13.3-1.fc45", Source: "system", Ref: "libsss_certmap;2.13.3-1.fc45;x86_64;updates"},
		// Generic umbrella URL (x.org) must NOT merge unrelated packages.
		{Name: "libSM", NewVersion: "1.2.5-5.fc45", Source: "system", Ref: "libSM;1.2.5-5.fc45;x86_64;updates"},
		{Name: "libXtst", NewVersion: "1.2.5-5.fc45", Source: "system", Ref: "libXtst;1.2.5-5.fc45;x86_64;updates"},
		// Multi-segment common prefix: kde-settings.
		{Name: "kde-settings-plasma", NewVersion: "44.1-1.fc45", Source: "system", Ref: "kde-settings-plasma;44.1-1.fc45;noarch;updates"},
		{Name: "kde-settings-sddm", NewVersion: "44.1-1.fc45", Source: "system", Ref: "kde-settings-sddm;44.1-1.fc45;noarch;updates"},
	}
	details := map[string]pkDetails{
		raw[0].Ref: {size: 100, url: "https://github.com/SSSD/sssd/"},
		raw[1].Ref: {size: 200, url: "https://github.com/SSSD/sssd"},
		raw[2].Ref: {size: 300, url: "https://github.com/SSSD/sssd/"},
		raw[3].Ref: {size: 50, url: "http://www.x.org"},
		raw[4].Ref: {size: 60, url: "http://www.x.org"},
		raw[5].Ref: {size: 10, url: "https://forge.fedoraproject.org/kde/kde-settings"},
		raw[6].Ref: {size: 20, url: "https://forge.fedoraproject.org/kde/kde-settings"},
	}
	got := condensePackageKitUpdates(raw, nil, details)
	want := []string{"kde-settings", "libSM", "libXtst", "sssd"}
	if len(got) != len(want) {
		t.Fatalf("got %d groups (%+v), want %v", len(got), got, want)
	}
	for i, w := range want {
		if got[i].Name != w {
			t.Errorf("got[%d].Name = %q, want %q", i, got[i].Name, w)
		}
	}
	if got[3].PackageCount() != 3 {
		t.Errorf("sssd URL group count = %d, want 3", got[3].PackageCount())
	}
}

func TestParseDetailsExtractsSizeAndURL(t *testing.T) {
	// Dict (dnf5) form.
	id, d, ok := parseDetails([]any{map[string]dbus.Variant{
		"package-id":    dbus.MakeVariant("sssd-common;2.13.3-1.fc45;x86_64;updates"),
		"download-size": dbus.MakeVariant(uint64(1808356)),
		"url":           dbus.MakeVariant("https://github.com/SSSD/sssd/"),
	}})
	if !ok || id != "sssd-common;2.13.3-1.fc45;x86_64;updates" || d.size != 1808356 || d.url != "https://github.com/SSSD/sssd/" {
		t.Errorf("dict parseDetails = (%q, %+v, %v)", id, d, ok)
	}
	// Legacy positional form.
	id, d, ok = parseDetails([]any{"foo;1.0;amd64;main", "MIT", uint32(1), "desc", "https://example.com/foo", uint64(4096)})
	if !ok || id != "foo;1.0;amd64;main" || d.size != 4096 || d.url != "https://example.com/foo" {
		t.Errorf("positional parseDetails = (%q, %+v, %v)", id, d, ok)
	}
}
