package selfupdate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"aead.dev/minisign"
	"github.com/vivaui/viva/tools/appbundle"
	"octays/internal/update"
	"octays/internal/updatesign"
)

// Exercise the same ZIP writer and native signature checks used in a release.
func TestAdHocMacRequiresAnAuthenticatedFullBundle(t *testing.T) {
	const version = "99.0.0"
	bundle := func(version string) string {
		t.Helper()
		app := filepath.Join(t.TempDir(), "Octays.app")
		_, err := appbundle.Assemble(appbundle.Options{Dest: app, Executable: "/usr/bin/true",
			Info: appbundle.Info{Name: "Octays", ID: update.AppID, Version: version, Executable: "octays"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", app).CombinedOutput(); err != nil {
			t.Fatalf("codesign: %s: %v", out, err)
		}
		return app
	}
	root, next := bundle(update.Current), bundle(version)
	name := "octays-" + version + "-darwin-" + runtime.GOARCH + ".zip"
	archive := filepath.Join(t.TempDir(), name)
	if err := appbundle.Zip(next, archive); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := minisign.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	saved := releaseKey
	releaseKey = func() minisign.PublicKey { return public }
	t.Cleanup(func() { releaseKey = saved })
	server := serve(t, body)
	asset := assetFor(server, body)
	asset.Name = name
	asset.Signature, err = updatesign.Sign(private, bytes.NewReader(body), version, name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	updater := Updater{Dir: t.TempDir(), Client: server.Client(), install: Install{Kind: KindMacApp, Root: root}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prepare := func(version string, asset update.Asset) (Staged, error) {
		return updater.Prepare(ctx, nil, update.Release{Version: version, Asset: asset}, nil, nil)
	}
	staged, err := prepare(version, asset)
	if err != nil || staged.Payload || !isDir(staged.Path) {
		t.Fatalf("full package: %+v, %v", staged, err)
	}
	if _, err := prepare(version, asset); !errors.Is(err, ErrUpdateInProgress) {
		t.Fatalf("overlapping update: %v", err)
	}
	cancel()
	deadline := time.Now().Add(time.Second)
	for {
		lock, err := lockMacBundle(root)
		if err == nil {
			lock.Close()
			break
		}
		if !errors.Is(err, ErrUpdateInProgress) || time.Now().After(deadline) {
			t.Fatalf("cancelled update kept the lock: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	ctx = context.Background()
	if err := VerifyMacBundle(context.Background(), staged.Path, version, Identity{Team: "TEAM123"}); err == nil {
		t.Fatal("Developer ID installation accepted an ad-hoc replacement")
	}
	if err := VerifyMacBundle(context.Background(), staged.Path, "99.0.1", Identity{}); err == nil {
		t.Fatal("accepted a different bundle version")
	}
	if err := os.WriteFile(filepath.Join(staged.Path, "Contents", "Info.plist"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := verifyMacSeal(context.Background(), staged.Path); err == nil {
		t.Fatal("accepted a broken bundle seal")
	}
	if _, err := prepare("99.0.1", asset); !errors.Is(err, updatesign.ErrSignature) {
		t.Fatalf("signature for a different version: %v", err)
	}
	asset.Signature = ""
	asset.FeedVerified = true
	if _, err := prepare(version, asset); !errors.Is(err, updatesign.ErrUnsigned) {
		t.Fatalf("ad-hoc copy accepted a release without a package signature: %v", err)
	}
	if _, err := prepare(update.Current, asset); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("accepted the same version: %v", err)
	}
}
