package platform

import (
	"fmt"
	"net/url"
)

// OpenURL opens an http(s) link in the default browser: `open` on macOS
// and `xdg-open` elsewhere, as Wails v3.1.0's internal/browser (and
// Flint's gioHost.OpenURL); ShellExecuteW "open" on Windows (Wails ran
// rundll32 url.dll,FileProtocolHandler, which does the same through the
// shell; x/sys/windows has ShellExecute). Other schemes are refused, so a
// link can't run a program or open a local file.
func OpenURL(link string) error {
	u, err := httpURL(link)
	if err != nil {
		return err
	}
	return openURL(u.String())
}

func httpURL(link string) (*url.URL, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("not an http(s) link: %q", link)
	}
	return u, nil
}
