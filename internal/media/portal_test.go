//go:build linux

package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func portalSignal(response uint32, results map[string]dbus.Variant) *dbus.Signal {
	return &dbus.Signal{
		Name: "org.freedesktop.portal.Request.Response",
		Path: "/org/freedesktop/portal/desktop/request/1_42/voice_tutor_1",
		Body: []any{response, results},
	}
}

func TestHandlePortalResponseCopiesAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "Screenshot from Portal.png")
	if err := os.WriteFile(src, []byte("PORTAL-PNG-BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	uri := "file://" + strings.ReplaceAll(src, " ", "%20")
	out := filepath.Join(t.TempDir(), "screen.png")
	sig := portalSignal(0, map[string]dbus.Variant{"uri": dbus.MakeVariant(uri)})
	if err := handlePortalResponse(sig, out); err != nil {
		t.Fatalf("handlePortalResponse: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil || string(data) != "PORTAL-PNG-BYTES" {
		t.Errorf("output = %q, %v", data, err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Errorf("portal source copy should be removed, stat err = %v", err)
	}
	info, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("output permissions = %o, want 600", perm)
	}
}

func TestHandlePortalResponseErrors(t *testing.T) {
	out := filepath.Join(t.TempDir(), "screen.png")
	cases := []struct {
		name string
		sig  *dbus.Signal
		want string
	}{
		{"malformed body", &dbus.Signal{Name: "org.freedesktop.portal.Request.Response", Body: []any{uint32(0)}}, "malformed response"},
		{"cancelled", portalSignal(1, nil), "cancelled"},
		{"other error", portalSignal(2, nil), "response 2"},
		{"missing results", portalSignal(0, nil), "no results"},
		{"missing uri", portalSignal(0, map[string]dbus.Variant{}), "no uri"},
		{"empty uri", portalSignal(0, map[string]dbus.Variant{"uri": dbus.MakeVariant("")}), "empty uri"},
		{"unsupported uri", portalSignal(0, map[string]dbus.Variant{"uri": dbus.MakeVariant("https://example.com/x.png")}), "unsupported URI"},
		{"missing file", portalSignal(0, map[string]dbus.Variant{"uri": dbus.MakeVariant("file:///definitely/not/here.png")}), "read"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := handlePortalResponse(tc.sig, out)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want substring %q", err, tc.want)
			}
			if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
				_ = os.Remove(out)
			}
		})
	}
}

func TestPortalURIPath(t *testing.T) {
	if got, err := portalURIPath("file:///tmp/a%20b.png"); err != nil || got != "/tmp/a b.png" {
		t.Errorf("file URI = %q, %v", got, err)
	}
	if got, err := portalURIPath("/tmp/plain.png"); err != nil || got != "/tmp/plain.png" {
		t.Errorf("plain path = %q, %v", got, err)
	}
	if _, err := portalURIPath("https://example.com/x.png"); err == nil {
		t.Error("expected unsupported URI error")
	}
}

func TestHandlePortalResponseSamePath(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "same.png")
	if err := os.WriteFile(src, []byte("SAME"), 0o600); err != nil {
		t.Fatal(err)
	}
	sig := portalSignal(0, map[string]dbus.Variant{"uri": dbus.MakeVariant("file://" + src)})
	if err := handlePortalResponse(sig, src); err != nil {
		t.Fatalf("handlePortalResponse: %v", err)
	}
	// Same-path case should not delete the output file.
	if _, err := os.Stat(src); err != nil {
		t.Errorf("same-path output was removed: %v", err)
	}
}
