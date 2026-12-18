package backend

import (
	"testing"
)

func TestParseFlatpakUpdates(t *testing.T) {
	installed := map[string]flatpakInstall{
		"org.mozilla.firefox":      {version: "128.0", commit: "aaaaaaa1111"},
		"org.freedesktop.Platform": {version: "24.08", commit: "1111111abcd"},
		"com.spotify.Client":       {version: "", commit: "deadbeef1234"},
	}
	outputs := [][]byte{
		[]byte("org.mozilla.firefox\t129.0\tflathub\tbbbbbbb2222\t95.0 MB\n" +
			"org.freedesktop.Platform\t24.08\tflathub\t2222222efgh\t12 MB\n"),
		// Duplicate from a second output must be deduplicated by app@repo.
		[]byte("org.mozilla.firefox\t129.0\tflathub\tbbbbbbb2222\t95.0 MB\n" +
			"com.spotify.Client\t\tflathub\tcafebabe5678\t40 MB\n"),
	}

	got := parseFlatpakUpdates(outputs, installed)
	if len(got) != 3 {
		t.Fatalf("got %d updates, want 3: %+v", len(got), got)
	}
	if got[0].Name != "org.mozilla.firefox" || got[0].CurrentVersion != "128.0" || got[0].NewVersion != "129.0" || got[0].SizeBytes != 95_000_000 {
		t.Errorf("firefox update = %+v", got[0])
	}
	if got[1].CurrentVersion != "24.08 (1111111)" || got[1].NewVersion != "2222222" {
		t.Errorf("same-version fallback = %+v, want commit disambiguation", got[1])
	}
	if got[2].CurrentVersion != "deadbee" || got[2].NewVersion != "cafebab" {
		t.Errorf("empty-version fallback = %+v, want bare short commits", got[2])
	}
}
