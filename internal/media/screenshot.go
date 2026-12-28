package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Screenshot tools and targets accepted by the CLI.
const (
	ToolAuto   = "auto"
	ToolScrot  = "scrot"
	ToolMaim   = "maim"
	ToolGrim   = "grim"
	ToolPortal = "portal"

	TargetActive = "active"
	TargetScreen = "screen"
)

// ScreenshotCapturer captures the active window or full screen using
// scrot/maim on X11, grim on wlroots Wayland, or the XDG desktop portal on
// GNOME/KDE Wayland (where grim is rejected).
type ScreenshotCapturer struct {
	// Tool is auto, scrot, maim, grim, or portal.
	Tool string
	// Target is screen (default) or active.
	Target string
}

// NewScreenshotCapturer creates a capturer for the given tool and target.
func NewScreenshotCapturer(tool, target string) *ScreenshotCapturer {
	return &ScreenshotCapturer{Tool: tool, Target: target}
}

// NormalizeScreenshotTool canonicalizes and validates a tool name.
func NormalizeScreenshotTool(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return ToolAuto, nil
	}
	switch v {
	case ToolAuto, ToolScrot, ToolMaim, ToolGrim, ToolPortal:
		return v, nil
	default:
		return "", fmt.Errorf("invalid screenshot tool %q (use auto, scrot, maim, grim, or portal)", v)
	}
}

// NormalizeScreenshotTarget canonicalizes and validates a capture target.
func NormalizeScreenshotTarget(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "", TargetScreen, "full", "fullscreen", "full-screen", "desktop":
		return TargetScreen, nil
	case TargetActive, "window", "focused", "focused-window":
		return TargetActive, nil
	default:
		return "", fmt.Errorf("invalid screenshot target %q (use active or screen)", v)
	}
}

// Capture grabs a screenshot into outputPath (normally ending in .png). In
// auto mode it tries the best available tools for the session in order, so a
// Wayland compositor that rejects grim can still fall back to the desktop
// portal (or vice versa).
func (c *ScreenshotCapturer) captureLinux(ctx context.Context, outputPath string) (CaptureResult, error) {
	tool, err := NormalizeScreenshotTool(c.Tool)
	if err != nil {
		return CaptureResult{}, err
	}
	target, err := NormalizeScreenshotTarget(c.Target)
	if err != nil {
		return CaptureResult{}, err
	}

	var candidates []string
	if tool == ToolAuto {
		candidates = autoScreenshotTools()
		if len(candidates) == 0 {
			return CaptureResult{}, fmt.Errorf("no screenshot tool available (install scrot, maim, or grim for X11/wlroots, or enable xdg-desktop-portal for GNOME/KDE Wayland)")
		}
	} else {
		if !screenshotToolAvailable(tool) {
			if tool == ToolPortal {
				return CaptureResult{}, fmt.Errorf("screenshot tool %q requires a D-Bus session (DBUS_SESSION_BUS_ADDRESS is not set)", tool)
			}
			return CaptureResult{}, fmt.Errorf("screenshot tool %q not found in PATH", tool)
		}
		candidates = []string{tool}
	}

	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var failures []string
	for _, candidate := range candidates {
		result, err := captureWithTool(runCtx, candidate, target, outputPath)
		if err == nil {
			info, statErr := os.Stat(outputPath)
			switch {
			case statErr != nil:
				err = fmt.Errorf("%s did not produce a screenshot: %w", candidate, statErr)
			case info.Size() == 0:
				err = fmt.Errorf("%s produced an empty screenshot", candidate)
			default:
				return result, nil
			}
		}
		_ = os.Remove(outputPath)
		failures = append(failures, fmt.Sprintf("%s: %v", candidate, err))
	}
	return CaptureResult{}, fmt.Errorf("screenshot failed (%s)", strings.Join(failures, "; "))
}

func captureWithTool(ctx context.Context, tool, target, outputPath string) (CaptureResult, error) {
	switch tool {
	case ToolScrot:
		return CaptureResult{}, captureScrot(ctx, target, outputPath)
	case ToolMaim:
		return captureMaim(ctx, target, outputPath)
	case ToolGrim:
		return captureGrim(ctx, target, outputPath)
	case ToolPortal:
		return capturePortalWithTarget(ctx, target, outputPath)
	default:
		return CaptureResult{}, fmt.Errorf("unsupported screenshot tool %q", tool)
	}
}

func isWayland() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
}

// autoScreenshotTools returns available tools in preference order. GNOME and
// KDE reject grim's wlroots protocol, so their Wayland sessions use the XDG
// desktop portal first. wlroots compositors (Hyprland, Sway) keep grim first.
func autoScreenshotTools() []string {
	if isWayland() {
		desktop := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP") + " " + os.Getenv("DESKTOP_SESSION"))
		portalDesktop := strings.Contains(desktop, "gnome") ||
			strings.Contains(desktop, "kde") ||
			strings.Contains(desktop, "plasma") ||
			strings.Contains(desktop, "unity")
		if portalDesktop {
			// grim and scrot cannot capture native Wayland windows on
			// GNOME/KDE; falling back to them would either fail or return a
			// blank XWayland root image. The portal is the only valid path.
			return availableScreenshotTools([]string{ToolPortal})
		}
		return availableScreenshotTools([]string{ToolGrim, ToolPortal, ToolScrot, ToolMaim})
	}
	return availableScreenshotTools([]string{ToolScrot, ToolMaim, ToolGrim})
}

func availableScreenshotTools(order []string) []string {
	out := make([]string, 0, len(order))
	for _, tool := range order {
		if screenshotToolAvailable(tool) {
			out = append(out, tool)
		}
	}
	return out
}

func screenshotToolAvailable(tool string) bool {
	if tool == ToolPortal {
		return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != ""
	}
	_, err := exec.LookPath(tool)
	return err == nil
}

func captureScrot(ctx context.Context, target, outputPath string) error {
	args := []string{"-o", outputPath}
	if target == TargetActive {
		// -u captures the focused window.
		args = []string{"-u", "-o", outputPath}
	}
	out, err := exec.CommandContext(ctx, ToolScrot, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("scrot failed: %w%s", err, commandOutputSuffix(out))
	}
	return nil
}

func captureMaim(ctx context.Context, target, outputPath string) (CaptureResult, error) {
	var result CaptureResult
	args := []string{outputPath}
	if target == TargetActive {
		out, err := exec.CommandContext(ctx, "xdotool", "getactivewindow").Output()
		id := strings.TrimSpace(string(out))
		if err == nil && id != "" {
			args = []string{"-i", id, outputPath}
		} else {
			// maim itself can only capture a window by ID; without xdotool
			// fall back to a full-screen capture rather than failing the turn.
			result.Warning = "could not determine the active window with xdotool; capturing the full screen"
		}
	}
	out, err := exec.CommandContext(ctx, ToolMaim, args...).CombinedOutput()
	if err != nil {
		return result, fmt.Errorf("maim failed: %w%s", err, commandOutputSuffix(out))
	}
	return result, nil
}

func captureGrim(ctx context.Context, target, outputPath string) (CaptureResult, error) {
	var result CaptureResult
	args := []string{outputPath}
	if target == TargetActive {
		if geometry, ok := waylandActiveGeometry(ctx); ok {
			args = []string{"-g", geometry, outputPath}
		} else {
			// grim has no native "active window" mode. When Hyprland or Sway
			// can tell us the focused window geometry we crop to it; otherwise
			// capture the whole screen so the diagram is still visible.
			result.Warning = "could not determine the active window on Wayland; capturing the full screen"
		}
	}
	out, err := exec.CommandContext(ctx, ToolGrim, args...).CombinedOutput()
	if err != nil {
		return result, fmt.Errorf("grim failed: %w%s", err, commandOutputSuffix(out))
	}
	return result, nil
}

// waylandActiveGeometry asks Hyprland or Sway for the focused window bounds and
// returns a geometry string accepted by `grim -g`.
func waylandActiveGeometry(ctx context.Context) (string, bool) {
	if _, err := exec.LookPath("hyprctl"); err == nil {
		out, err := exec.CommandContext(ctx, "hyprctl", "activewindow", "-j").Output()
		if err == nil && len(out) > 0 {
			var win struct {
				At   []int `json:"at"`
				Size []int `json:"size"`
			}
			if json.Unmarshal(out, &win) == nil && len(win.At) >= 2 && len(win.Size) >= 2 && win.Size[0] > 0 && win.Size[1] > 0 {
				return fmt.Sprintf("%d,%d %dx%d", win.At[0], win.At[1], win.Size[0], win.Size[1]), true
			}
		}
	}
	if _, err := exec.LookPath("swaymsg"); err == nil {
		out, err := exec.CommandContext(ctx, "swaymsg", "-t", "get_tree").Output()
		if err == nil && len(out) > 0 {
			if geometry, ok := swayFocusedGeometry(out); ok {
				return geometry, true
			}
		}
	}
	return "", false
}

type swayRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type swayNode struct {
	Type          string     `json:"type"`
	Name          string     `json:"name"`
	Focused       bool       `json:"focused"`
	Rect          swayRect   `json:"rect"`
	Nodes         []swayNode `json:"nodes"`
	FloatingNodes []swayNode `json:"floating_nodes"`
}

func swayFocusedGeometry(raw []byte) (string, bool) {
	var root swayNode
	if err := json.Unmarshal(raw, &root); err != nil {
		return "", false
	}
	var find func(n *swayNode) (swayRect, bool)
	find = func(n *swayNode) (swayRect, bool) {
		if n.Focused && n.Rect.Width > 0 && n.Rect.Height > 0 && n.Type != "output" && n.Type != "workspace" {
			return n.Rect, true
		}
		for i := range n.Nodes {
			if rect, ok := find(&n.Nodes[i]); ok {
				return rect, true
			}
		}
		for i := range n.FloatingNodes {
			if rect, ok := find(&n.FloatingNodes[i]); ok {
				return rect, true
			}
		}
		return swayRect{}, false
	}
	rect, ok := find(&root)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("%d,%d %dx%d", rect.X, rect.Y, rect.Width, rect.Height), true
}

func commandOutputSuffix(out []byte) string {
	msg := strings.Join(strings.Fields(string(out)), " ")
	if msg == "" {
		return ""
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return ": " + msg
}
