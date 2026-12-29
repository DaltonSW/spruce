# spruce demo

Output demo.gif

Set Theme "Catppuccin Mocha"
Set FontFamily "MartianMono NFM"
Set FontSize 14
Set Width 2000
Set Height 1000
Set Framerate 30
Set Margin 0
Set Padding 0

# Build a temporary binary off-camera so the recording shows `spruce --demo`
# with no `go run` compile delay.
Hide
Type `mkdir -p /tmp/spruce-demo-bin && go build -o /tmp/spruce-demo-bin/spruce .. && export PATH="/tmp/spruce-demo-bin:$PATH"`
Enter
Sleep 4s
Type "clear"
Enter
Show

# Launch spruce in demo mode (covers system, brew, flatpak, snap, go, npm, pipx, uv).
Type "spruce --demo"
Enter
# Let all 8 backends stream in (including progressive PackageKit enrichment).
Sleep 4.5s

# Briefly jump to brew, toggle one package off and back on to show selection.
Type "2"
Sleep 400ms
Space
Sleep 500ms
Space
Sleep 500ms

# Briefly show the searchable keybindings overlay.
Type "?"
Sleep 1.8s
Escape
Sleep 500ms

# Open the Review modal (shows per-backend summary and brew dependent note).
Enter
Sleep 2.5s

# Confirm and watch all backends apply concurrently with the tiled Activity Log.
Enter
Sleep 18s

# Briefly toggle the failures-only log filter to highlight the failed flatpak item.
Type "f"
Sleep 1.5s
Type "f"
Sleep 1.5s

# Clean up the temporary demo binary off-camera.
Hide
Type "q"
Sleep 300ms
Type "rm -rf /tmp/spruce-demo-bin"
Enter
Show
