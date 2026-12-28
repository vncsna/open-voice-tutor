//go:build linux

package media

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScreenshotToolNormalization(t *testing.T) {
	toolCases := map[string]string{
		"":        "auto",
		"auto":    "auto",
		" ScRot ": "scrot",
		"maim":    "maim",
		"GRIM":    "grim",
		" Portal": "portal",
	}
	for in, want := range toolCases {
		got, err := NormalizeScreenshotTool(in)
		if err != nil || got != want {
			t.Errorf("NormalizeScreenshotTool(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeScreenshotTool("flameshot"); err == nil {
		t.Error("expected invalid tool error")
	}

	targetCases := map[string]string{
		"":            "screen",
		"active":      "active",
		"window":      "active",
		"focused":     "active",
		"screen":      "screen",
		"fullscreen":  "screen",
		"FULL-SCREEN": "screen",
		" desktop ":   "screen",
	}
	for in, want := range targetCases {
		got, err := NormalizeScreenshotTarget(in)
		if err != nil || got != want {
			t.Errorf("NormalizeScreenshotTarget(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeScreenshotTarget("monitor-2"); err == nil {
		t.Error("expected invalid target error")
	}
}

func TestCaptureScrotActiveAndScreen(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "scrot", lastArgScript(t, "scrot"))

	out := filepath.Join(t.TempDir(), "screen.png")
	c := NewScreenshotCapturer("scrot", "active")
	res, err := c.Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture active: %v", err)
	}
	if res.Warning != "" {
		t.Errorf("unexpected warning: %q", res.Warning)
	}
	requireContains(t, readLog(t, logPath), "scrot -u -o "+out)

	out2 := filepath.Join(t.TempDir(), "screen2.png")
	if _, err := NewScreenshotCapturer("scrot", "screen").Capture(context.Background(), out2); err != nil {
		t.Fatalf("Capture screen: %v", err)
	}
	log := readLog(t, logPath)
	requireContains(t, log, "scrot -o "+out2)
	if strings.Contains(log, "scrot -u -o "+out2) {
		t.Errorf("screen capture must not use -u: %s", log)
	}
}

func TestAutoSelectsScrotOnX11(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "scrot", lastArgScript(t, "scrot"))
	writeExecutable(t, bin, "grim", lastArgScript(t, "grim"))

	out := filepath.Join(t.TempDir(), "screen.png")
	if _, err := NewScreenshotCapturer("auto", "active").Capture(context.Background(), out); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	requireContains(t, readLog(t, logPath), "scrot -u -o "+out)
}

func TestAutoSelectsGrimOnWayland(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	// A wlroots-style session: grim is preferred over the portal.
	t.Setenv("XDG_CURRENT_DESKTOP", "Hyprland")
	t.Setenv("DESKTOP_SESSION", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "scrot", lastArgScript(t, "scrot"))
	writeExecutable(t, bin, "grim", lastArgScript(t, "grim"))

	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("auto", "screen").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if res.Warning != "" {
		t.Errorf("unexpected warning: %q", res.Warning)
	}
	requireContains(t, readLog(t, logPath), "grim "+out)
}

func TestCaptureMaimActiveUsesXdotool(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("PATH", bin)
	writeExecutable(t, bin, "maim", lastArgScript(t, "maim"))
	writeExecutable(t, bin, "xdotool", `#!/bin/sh
echo "xdotool $*" >> "$FAKE_LOG"
echo 12345
`)

	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("maim", "active").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if res.Warning != "" {
		t.Errorf("unexpected warning: %q", res.Warning)
	}
	log := readLog(t, logPath)
	requireContains(t, log, "xdotool getactivewindow")
	requireContains(t, log, "maim -i 12345 "+out)
}

func TestCaptureMaimActiveFallsBackWithoutXdotool(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	// An isolated PATH guarantees no real xdotool is present.
	t.Setenv("PATH", bin)
	writeExecutable(t, bin, "maim", lastArgScript(t, "maim"))
	// xdotool intentionally absent from this PATH.
	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("maim", "active").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !strings.Contains(res.Warning, "full screen") {
		t.Errorf("Warning = %q, want full-screen fallback notice", res.Warning)
	}
	requireContains(t, readLog(t, logPath), "maim "+out)
}

func TestCaptureGrimActiveUsesSwayGeometry(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("PATH", bin)
	writeExecutable(t, bin, "grim", lastArgScript(t, "grim"))
	writeExecutable(t, bin, "swaymsg", `#!/bin/sh
echo "swaymsg $*" >> "$FAKE_LOG"
printf '%s\n' '{"type":"root","nodes":[{"type":"output","nodes":[{"type":"workspace","nodes":[{"type":"con","focused":true,"rect":{"x":100,"y":50,"width":1280,"height":720}}]}]}]}'
`)

	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("grim", "active").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if res.Warning != "" {
		t.Errorf("unexpected warning: %q", res.Warning)
	}
	log := readLog(t, logPath)
	requireContains(t, log, "swaymsg -t get_tree")
	requireContains(t, log, "grim -g 100,50 1280x720 "+out)
}

func TestCaptureGrimActiveUsesHyprctlGeometry(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("PATH", bin)
	writeExecutable(t, bin, "grim", lastArgScript(t, "grim"))
	writeExecutable(t, bin, "hyprctl", `#!/bin/sh
echo "hyprctl $*" >> "$FAKE_LOG"
echo '{"at":[10,20],"size":[800,600]}'
`)

	out := filepath.Join(t.TempDir(), "screen.png")
	if _, err := NewScreenshotCapturer("grim", "active").Capture(context.Background(), out); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	log := readLog(t, logPath)
	requireContains(t, log, "hyprctl activewindow -j")
	requireContains(t, log, "grim -g 10,20 800x600 "+out)
}

func TestCaptureGrimActiveFallsBackToFullScreen(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	t.Setenv("FAKE_LOG", logPath)
	// An isolated PATH guarantees no real hyprctl/swaymsg is present.
	t.Setenv("PATH", bin)
	writeExecutable(t, bin, "grim", lastArgScript(t, "grim"))

	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("grim", "active").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !strings.Contains(res.Warning, "full screen") {
		t.Errorf("Warning = %q", res.Warning)
	}
	requireContains(t, readLog(t, logPath), "grim "+out)
}

func TestCaptureErrors(t *testing.T) {
	bin := t.TempDir()
	out := filepath.Join(t.TempDir(), "screen.png")

	// No screenshot tools available at all.
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("PATH", bin)
	if _, err := NewScreenshotCapturer("auto", "active").Capture(context.Background(), out); err == nil || !strings.Contains(err.Error(), "no screenshot tool") {
		t.Errorf("auto error = %v", err)
	}
	// Explicit tool not installed.
	if _, err := NewScreenshotCapturer("scrot", "active").Capture(context.Background(), out); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("explicit missing tool error = %v", err)
	}

	// Failing command surfaces stderr.
	writeExecutable(t, bin, "scrot", `#!/bin/sh
echo "cannot open display :0" >&2
exit 1
`)
	if _, err := NewScreenshotCapturer("scrot", "screen").Capture(context.Background(), out); err == nil || !strings.Contains(err.Error(), "cannot open display") {
		t.Errorf("failing scrot error = %v", err)
	}

	// Successful exit with no output file.
	writeExecutable(t, bin, "scrot", "#!/bin/sh\nexit 0\n")
	if _, err := NewScreenshotCapturer("scrot", "screen").Capture(context.Background(), out); err == nil || !strings.Contains(err.Error(), "did not produce") {
		t.Errorf("no output error = %v", err)
	}

	// Empty output file.
	writeExecutable(t, bin, "scrot", `#!/bin/sh
for last; do :; done
: > "$last"
`)
	if _, err := NewScreenshotCapturer("scrot", "screen").Capture(context.Background(), out); err == nil || !strings.Contains(err.Error(), "empty screenshot") {
		t.Errorf("empty output error = %v", err)
	}
}

func TestSwayFocusedGeometry(t *testing.T) {
	raw := []byte(`{
		"type":"root","focused":false,
		"nodes":[{"type":"output","focused":true,"rect":{"x":0,"y":0,"width":1920,"height":1080},
			"nodes":[{"type":"workspace","focused":true,"rect":{"x":0,"y":0,"width":1920,"height":1080},
				"floating_nodes":[{"type":"floating_con","focused":true,"rect":{"x":7,"y":8,"width":300,"height":200}}],
				"nodes":[{"type":"con","focused":false,"rect":{"x":1,"y":2,"width":900,"height":700}}]}]}]
	}`)
	got, ok := swayFocusedGeometry(raw)
	if !ok || got != "7,8 300x200" {
		t.Fatalf("swayFocusedGeometry = %q, %v", got, ok)
	}
	if _, ok := swayFocusedGeometry([]byte("not json")); ok {
		t.Error("invalid JSON should not produce geometry")
	}
}

func useFakePortal(t *testing.T, logPath string) *[]string {
	t.Helper()
	original := portalCapture
	var calls []string
	portalCapture = func(ctx context.Context, outputPath string) error {
		calls = append(calls, outputPath)
		if logPath != "" {
			f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			_, _ = f.WriteString("portal " + outputPath + "\n")
			_ = f.Close()
		}
		return os.WriteFile(outputPath, append([]byte("\x89PNG\r\n\x1a\n"), []byte("PORTAL-IMAGE")...), 0o600)
	}
	t.Cleanup(func() { portalCapture = original })
	return &calls
}

func TestAutoSelectsPortalOnGNOMEWayland(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	calls := useFakePortal(t, logPath)
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("DESKTOP_SESSION", "gnome")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "grim", lastArgScript(t, "grim"))
	writeExecutable(t, bin, "scrot", lastArgScript(t, "scrot"))

	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("auto", "screen").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if res.Warning != "" {
		t.Errorf("unexpected warning: %q", res.Warning)
	}
	if len(*calls) != 1 || (*calls)[0] != out {
		t.Errorf("portal calls = %v, want [%s]", *calls, out)
	}
	log := readLog(t, logPath)
	requireContains(t, log, "portal "+out)
	if strings.Contains(log, "grim") || strings.Contains(log, "scrot") {
		t.Errorf("portal should be tried first on GNOME Wayland:\n%s", log)
	}
}

func TestAutoSelectsPortalOnKDEWayland(t *testing.T) {
	calls := useFakePortal(t, "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
	t.Setenv("PATH", t.TempDir())
	out := filepath.Join(t.TempDir(), "screen.png")
	if _, err := NewScreenshotCapturer("auto", "screen").Capture(context.Background(), out); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if len(*calls) != 1 {
		t.Errorf("portal calls = %d, want 1", len(*calls))
	}
}

func TestAutoFallsBackFromGrimToPortal(t *testing.T) {
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "tools.log")
	calls := useFakePortal(t, logPath)
	t.Setenv("FAKE_LOG", logPath)
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	t.Setenv("XDG_CURRENT_DESKTOP", "unknown-compositor")
	t.Setenv("DESKTOP_SESSION", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
	t.Setenv("PATH", bin)
	writeExecutable(t, bin, "grim", `#!/bin/sh
echo "grim $*" >> "$FAKE_LOG"
echo "compositor doesn't support the screen capture protocol" >&2
exit 1
`)

	out := filepath.Join(t.TempDir(), "screen.png")
	if _, err := NewScreenshotCapturer("auto", "screen").Capture(context.Background(), out); err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if len(*calls) != 1 {
		t.Errorf("portal calls = %d, want 1 after grim failed", len(*calls))
	}
	log := readLog(t, logPath)
	requireContains(t, log, "grim ")
	requireContains(t, log, "portal "+out)
	if data, err := os.ReadFile(out); err != nil || !strings.Contains(string(data), "PORTAL-IMAGE") {
		t.Errorf("fallback output = %q, %v", data, err)
	}
}

func TestCapturePortalActiveWarnsAboutFullScreen(t *testing.T) {
	calls := useFakePortal(t, "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/1000/bus")
	out := filepath.Join(t.TempDir(), "screen.png")
	res, err := NewScreenshotCapturer("portal", "active").Capture(context.Background(), out)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !strings.Contains(res.Warning, "full screen") {
		t.Errorf("Warning = %q, want full-screen notice", res.Warning)
	}
	if len(*calls) != 1 {
		t.Errorf("portal calls = %d, want 1", len(*calls))
	}
}

func TestExplicitPortalRequiresSessionBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	out := filepath.Join(t.TempDir(), "screen.png")
	_, err := NewScreenshotCapturer("portal", "screen").Capture(context.Background(), out)
	if err == nil || !strings.Contains(err.Error(), "requires a D-Bus session") {
		t.Fatalf("error = %v, want D-Bus session error", err)
	}
}

func TestScreenshotOutputLeavesFileIntact(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("FAKE_LOG", filepath.Join(t.TempDir(), "log"))
	t.Setenv("PATH", prependPath(bin))
	writeExecutable(t, bin, "scrot", lastArgScript(t, "scrot"))
	out := filepath.Join(t.TempDir(), "screen.png")
	if _, err := NewScreenshotCapturer("scrot", "screen").Capture(context.Background(), out); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "FAKE-IMAGE-DATA" {
		t.Errorf("output = %q, %v", data, err)
	}
}
