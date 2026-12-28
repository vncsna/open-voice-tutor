package media

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// portalCapture is replaceable in tests so auto-selection and fallback logic
// can be exercised without taking real screenshots.
var portalCapture = capturePortal

const (
	portalBusName    = "org.freedesktop.portal.Desktop"
	portalObjectPath = dbus.ObjectPath("/org/freedesktop/portal/desktop")
)

// capturePortalWithTarget uses the XDG desktop portal's Screenshot API. The
// non-interactive portal API always captures the full screen, so an active
// target gets a warning and a full-screen image (which still contains the
// active window).
func capturePortalWithTarget(ctx context.Context, target, outputPath string) (CaptureResult, error) {
	var result CaptureResult
	if target == TargetActive {
		result.Warning = "xdg-desktop-portal captures the full screen; using the full-screen screenshot"
	}
	if err := portalCapture(ctx, outputPath); err != nil {
		return result, err
	}
	return result, nil
}

// capturePortal asks xdg-desktop-portal for a non-interactive screenshot and
// copies the resulting image to outputPath. This is the portable Wayland path
// for GNOME/KDE, whose compositors reject grim's wlroots screen-capture
// protocol.
func capturePortal(ctx context.Context, outputPath string) error {
	conn, err := dbus.SessionBus()
	if err != nil {
		return fmt.Errorf("portal screenshot: connect to session bus: %w", err)
	}

	matchOptions := []dbus.MatchOption{
		dbus.WithMatchInterface("org.freedesktop.portal.Request"),
		dbus.WithMatchMember("Response"),
		dbus.WithMatchSender(portalBusName),
	}
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	if err := conn.AddMatchSignal(matchOptions...); err != nil {
		return fmt.Errorf("portal screenshot: subscribe to responses: %w", err)
	}
	defer func() {
		_ = conn.RemoveMatchSignal(matchOptions...)
	}()

	obj := conn.Object(portalBusName, portalObjectPath)
	token := fmt.Sprintf("voice_tutor_%d", time.Now().UnixNano())
	options := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token),
		"interactive":  dbus.MakeVariant(false),
	}
	// xdg-desktop-portal-gnome >= 46 rejects an empty parent_window outright
	// ("Failed to associate portal window with parent window"). The prefix-only
	// form is the documented no-real-parent fallback and is accepted there.
	parentWindow := ""
	if isWayland() {
		parentWindow = "wayland:"
	}
	call := obj.CallWithContext(ctx, "org.freedesktop.portal.Screenshot.Screenshot", 0, parentWindow, options)
	if call.Err != nil {
		return fmt.Errorf("portal screenshot request failed: %w", call.Err)
	}
	var handle dbus.ObjectPath
	if err := call.Store(&handle); err != nil {
		return fmt.Errorf("portal screenshot: unexpected response: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("portal screenshot: %w", ctx.Err())
		case sig, ok := <-signals:
			if !ok {
				return errors.New("portal screenshot: signal channel closed")
			}
			if sig == nil || sig.Name != "org.freedesktop.portal.Request.Response" {
				continue
			}
			if handle != "" && sig.Path != handle {
				continue
			}
			return handlePortalResponse(sig, outputPath)
		}
	}
}

func handlePortalResponse(sig *dbus.Signal, outputPath string) error {
	if len(sig.Body) < 2 {
		return errors.New("portal screenshot: malformed response")
	}
	response, _ := sig.Body[0].(uint32)
	switch response {
	case 0:
		// Success; the URI is in the results dictionary.
	case 1:
		return errors.New("portal screenshot was cancelled")
	default:
		return fmt.Errorf("portal screenshot failed (portal response %d; check xdg-desktop-portal and screenshot permissions)", response)
	}
	results, ok := sig.Body[1].(map[string]dbus.Variant)
	if !ok || results == nil {
		return errors.New("portal screenshot: response has no results")
	}
	uriVariant, ok := results["uri"]
	if !ok {
		return errors.New("portal screenshot: response has no uri")
	}
	uri, _ := uriVariant.Value().(string)
	if uri == "" {
		return errors.New("portal screenshot: response has an empty uri")
	}
	src, err := portalURIPath(uri)
	if err != nil {
		return err
	}
	if filepath.Clean(src) == filepath.Clean(outputPath) {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("portal screenshot: read %s: %w", src, err)
	}
	if err := os.WriteFile(outputPath, data, 0o600); err != nil {
		return fmt.Errorf("portal screenshot: save screenshot: %w", err)
	}
	// The portal saves its own copy (usually under ~/Pictures/Screenshots).
	// Remove it after copying so each turn leaves no screenshot files behind.
	_ = os.Remove(src)
	return nil
}

func portalURIPath(raw string) (string, error) {
	if strings.HasPrefix(raw, "/") {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return "", fmt.Errorf("portal screenshot returned unsupported URI %q", raw)
	}
	return filepath.FromSlash(u.Path), nil
}
