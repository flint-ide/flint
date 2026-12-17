package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"flint/internal/feature"
	"flint/internal/update"
)

// Set by the macOS release build. Only the separately configured CI signing
// step has the corresponding private key.
var macosUpdatePublicKey string

const maxMacZIPBytes = 256 << 20

var errNoInAppUpdate = errors.New("in-app update unavailable for this release")

type restartHost interface {
	RestartForUpdate(func() error) error
}

type macInstaller struct {
	host   restartHost
	key    []byte
	ctx    context.Context
	cancel context.CancelFunc

	mu         sync.Mutex
	provider   macReleaseProvider
	engine     *updater.Updater
	staged     string // release tag of the verified bundle
	restarting bool
}

func newMacInstaller(h feature.Host) *macInstaller {
	if runtime.GOOS != "darwin" || !update.IsRelease(h.Version()) || len(macosUpdatePublicKey) == 0 {
		return nil
	}
	key, err := base64.StdEncoding.DecodeString(macosUpdatePublicKey)
	host, ok := h.(restartHost)
	if err != nil || len(key) != ed25519.PublicKeySize || !ok {
		return nil
	}
	// Wails otherwise replaces the binary itself, which would invalidate the
	// signature of an app bundle. Only offer updates for packaged installs.
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if filepath.Ext(bundle) != ".app" || filepath.Join(bundle, "Contents", "MacOS", "flint") != exe {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &macInstaller{host: host, key: key, ctx: ctx, cancel: cancel, provider: macReleaseProvider{
		version: h.Version(),
		client: &http.Client{
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil ||
					(req.URL.Host != "github.com" && req.URL.Host != "release-assets.githubusercontent.com") {
					return errors.New("unexpected release asset redirect")
				}
				return nil
			},
		},
	}}
}

// Stage downloads and verifies the update without replacing the running app.
func (u *API) Stage(tag string) error {
	m := u.installer
	pending := u.Pending()
	if m == nil || pending == nil || !pending.InApp || pending.Latest.Tag != tag {
		return errNoInAppUpdate
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || m.restarting {
		return errNoInAppUpdate
	}
	if m.staged == tag {
		return nil
	}
	if m.engine == nil {
		app := application.Get()
		if app == nil {
			return errNoInAppUpdate
		}
		if err := app.Updater.Init(updater.Config{
			CurrentVersion: u.host.Version(), PublicKey: m.key,
			Providers: []updater.Provider{&m.provider}, Window: updater.WindowNone,
		}); err != nil {
			return err
		}
		m.engine = app.Updater
	}
	m.provider.tag = tag
	ctx, cancel := context.WithTimeout(m.ctx, 5*time.Minute)
	defer cancel()
	release, err := m.engine.Check(ctx)
	if err != nil {
		return err
	}
	if release == nil {
		return errNoInAppUpdate
	}
	m.staged = ""
	if err := m.engine.DownloadAndInstall(ctx); err != nil {
		return err
	}
	if err := validateMacBundle(ctx, m.engine.DownloadedPath(), tag); err != nil {
		m.removeStaging()
		return err
	}
	m.staged = tag
	return nil
}

// Restart applies the staged version after the frontend has prepared to quit.
func (u *API) Restart(tag string) error {
	m := u.installer
	pending := u.Pending()
	if m == nil || pending == nil || !pending.InApp || pending.Latest.Tag != tag {
		return errNoInAppUpdate
	}
	m.mu.Lock()
	if m.staged == "" || m.staged != tag || m.restarting || m.ctx.Err() != nil {
		m.mu.Unlock()
		return errNoInAppUpdate
	}
	m.restarting = true
	m.mu.Unlock() // Restart can call the application shutdown hooks synchronously.
	err := m.host.RestartForUpdate(func() error { return m.engine.Restart(m.ctx) })
	if err != nil {
		m.mu.Lock()
		m.restarting = false
		if m.ctx.Err() != nil {
			m.removeStaging()
		}
		m.mu.Unlock()
	}
	return err
}

func (m *macInstaller) close() {
	if m == nil {
		return
	}
	m.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.restarting {
		m.removeStaging()
	}
}

func (m *macInstaller) removeStaging() {
	if m.engine != nil {
		dir := filepath.Dir(m.engine.DownloadedPath())
		if strings.HasPrefix(filepath.Base(dir), "wails-update-") {
			_ = os.RemoveAll(dir)
		}
	}
}

// A ZIP signature authenticates its bytes. Check the version inside those
// bytes as well, so a previously signed ZIP cannot be served as a newer tag.
func validateMacBundle(ctx context.Context, bundle, tag string) error {
	if filepath.Base(bundle) != "flint.app" {
		return errors.New("update archive does not contain flint.app")
	}
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	version, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", plist).Output()
	if err != nil || strings.TrimSpace(string(version)) != strings.TrimPrefix(tag, "v") {
		return errors.New("update bundle version does not match the release tag")
	}
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", bundle).Run(); err != nil {
		return fmt.Errorf("verify macOS update bundle: %w", err)
	}
	return nil
}

// The daily GitHub check already selected the release. Build asset URLs from
// its tag and our filenames, without trusting URLs from the release response.
type macReleaseProvider struct {
	version string
	tag     string // used only while the installer mutex is held
	client  *http.Client
}

func (*macReleaseProvider) Name() string { return "flint-macos" }

func (p *macReleaseProvider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	if order, valid := update.Compare(p.tag, req.CurrentVersion); !valid || order <= 0 {
		return nil, nil
	}
	filename := update.MacZIP(p.tag)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, err := p.openAsset(ctx, filename+".sig")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	signature, err := io.ReadAll(io.LimitReader(body, 256))
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil || len(raw) != ed25519.SignatureSize || len(signature) == 256 {
		return nil, errors.New("invalid macOS update signature")
	}
	return &updater.Release{
		Version:      strings.TrimPrefix(p.tag, "v"),
		Artifact:     updater.Artifact{Filename: filename, Filetype: "zip"},
		Verification: &updater.Verification{DigestAlgo: "sha256", SignatureAlgo: "ed25519", Signature: raw},
	}, nil
}

func (p *macReleaseProvider) Download(ctx context.Context, rel *updater.Release, dst io.Writer, _ func(int64, int64)) error {
	body, err := p.openAsset(ctx, rel.Artifact.Filename)
	if err != nil {
		return err
	}
	defer body.Close()
	n, err := io.Copy(dst, io.LimitReader(body, maxMacZIPBytes+1))
	if err != nil {
		return err
	}
	if n > maxMacZIPBytes {
		return errors.New("macOS update archive exceeds the download limit")
	}
	return nil
}

func (p *macReleaseProvider) openAsset(ctx context.Context, name string) (io.ReadCloser, error) {
	url := "https://github.com/flint-ide/flint/releases/download/" + p.tag + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Flint/"+p.version)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("GitHub release asset returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}
