// Package nginxconf holds the small facts about the host's nginx that both role vhost generators need
// to agree on. It is not a configuration builder: the node and the management server keep their own
// templates so neither role can rewrite the other's file.
package nginxconf

import (
	"strconv"
	"strings"
)

// SupportsHTTP2Directive reports whether the nginx that printed version is 1.25.1 or newer, the
// release that split HTTP/2 out of the `listen` parameter into a directive of its own.
//
// A version that cannot be parsed answers false: the listen parameter is understood by every nginx
// this project targets - 1.22 on Debian 12, 1.26 on Debian 13 - while the directive is a hard error
// everywhere older. Guessing wrong in that direction costs a warning on stderr; guessing the other
// way costs the web tier.
func SupportsHTTP2Directive(version string) bool {
	major, minor, patch, ok := parseVersion(version)
	if !ok {
		return false
	}
	switch {
	case major != 1:
		return major > 1
	case minor != 25:
		return minor > 25
	default:
		return patch >= 1
	}
}

// parseVersion reads "nginx/1.22.1" out of what `nginx -v` prints ("nginx version: nginx/1.26.3").
func parseVersion(version string) (major, minor, patch int, ok bool) {
	if i := strings.LastIndexByte(version, '/'); i >= 0 {
		version = version[i+1:]
	}
	end := 0
	for end < len(version) && (version[end] >= '0' && version[end] <= '9' || version[end] == '.') {
		end++
	}
	parts := strings.Split(strings.Trim(version[:end], "."), ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	numbers := [3]int{}
	for i, part := range parts {
		if i > 2 {
			break
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0, 0, 0, false
		}
		numbers[i] = n
	}
	return numbers[0], numbers[1], numbers[2], true
}
