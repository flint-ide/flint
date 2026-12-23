package codenav

import (
	"os"
	"path/filepath"
	"strings"

	"flint/internal/lsp"
	"flint/internal/workspace"
)

// maxLooked bounds the folder entries Available looks at.
const maxLooked = 20000

// Available reports whether a language server could answer questions about
// the folder now: one of its files has a language whose server runs or may be
// started. It starts nothing, follows no links and gives up in a huge folder
// whose first levels have no such file.
func (n *Nav) Available() bool {
	asked := map[string]bool{}
	looked := 0
	for dirs := []string{n.folder.Root}; len(dirs) > 0; dirs = dirs[1:] {
		entries, _ := os.ReadDir(dirs[0])
		for _, e := range entries {
			if looked++; looked > maxLooked {
				return false
			}
			path := filepath.Join(dirs[0], e.Name())
			if e.IsDir() {
				if !strings.HasPrefix(e.Name(), ".") && !workspace.SkipDir(e.Name()) {
					dirs = append(dirs, path)
				}
				continue
			}
			language, _, ok := lsp.LanguageOf(path)
			if !ok || asked[language] || !e.Type().IsRegular() {
				continue
			}
			asked[language] = true
			if n.reader.CanAnswer(path) == nil {
				return true
			}
		}
	}
	return false
}
