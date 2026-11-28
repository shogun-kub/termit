package complete

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Flag declarations in this repository's commands, and the two shapes they take: `flags.String("name", …)`
// on a command's own set, and `flags.Var(value, "name", …)` for the shared verbose pair.
var (
	declaredFlag = regexp.MustCompile(`\bflags\.(?:String|Bool|Int|Duration|Float64)\("([A-Za-z0-9-]+)"`)
	declaredVar  = regexp.MustCompile(`\b(?:flags|fs)\.Var\([^,]+,\s*"([A-Za-z0-9-]+)"`)
)

// DeclaredFlags names the flags declared in the Go files under dirs, read out of the source.
//
// It is for the completion tests in the two binaries, and it reads text rather than running anything on
// purpose: a command's flag set can only be asked what it holds by running the command, and printing a
// completion script must never be able to act on a host. A name the completion offers that no command
// declares is a suggestion the binary would reject, which is worse than offering none.
func DeclaredFlags(dirs ...string) (map[string]bool, error) {
	out := make(map[string]bool, 64)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("completion: %w", err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			// #nosec G304 -- the path is a directory the caller named, in this repository.
			body, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return nil, fmt.Errorf("completion: %w", err)
			}
			for _, match := range declaredFlag.FindAllStringSubmatch(string(body), -1) {
				out[match[1]] = true
			}
			for _, match := range declaredVar.FindAllStringSubmatch(string(body), -1) {
				out[match[1]] = true
			}
		}
	}
	return out, nil
}
