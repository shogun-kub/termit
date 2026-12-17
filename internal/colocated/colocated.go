// Package colocated holds the facts the two roles share when one machine runs the
// management server and a node (docs/QUESTIONS.md §0d, docs/IMPLEMENTATION_PLAN.md §5.2.3):
// the two names, nginx's single ownership of :80/:443, and the paths each role owns.
//
// The package deliberately knows nothing about either configuration type. Each binary loads its own
// file and uses these constants and helpers to recognise the other role, so neither installer can
// become a dependency of the other.
package colocated

import (
	"os"
	"path/filepath"

	"github.com/shogun-kub/termit/internal/decoy"
)

const (
	// MNConfigPath is the management server's configuration file.
	MNConfigPath = "/etc/termit/mn/config.yaml"
	// UVConfigPath is the node's configuration file.
	UVConfigPath = "/etc/termit/uv/config.yaml"

	// DefaultMNListen is the loopback address the management server listens on when nginx owns
	// the public ports.
	DefaultMNListen = "127.0.0.1:9443"

	// MNServiceName is the management server's systemd unit.
	MNServiceName = "termit-mn.service"

	// MNWebroot is where the management server's ACME HTTP-01 tokens live. It is separate from the
	// node's webroot, and nginx chooses between them by Host.
	MNWebroot = "/var/www/termit/mn-acme"

	// MN site files. The node's are termit.conf, where the node installer has always put them.
	MNNginxSite    = "/etc/nginx/sites-available/termit-mn.conf"
	MNNginxEnabled = "/etc/nginx/sites-enabled/termit-mn.conf"
	UVNginxSite    = "/etc/nginx/sites-available/termit.conf"
	UVNginxEnabled = "/etc/nginx/sites-enabled/termit.conf"

	// Default state paths, used when the two roles share the firewall's ban sets. A custom path in
	// the role's configuration wins; these are the defaults the generated units spell.
	UVStateDir = "/var/lib/termit/uv"
	MNStateDir = "/var/lib/termit/mn"
	UVBansPath = UVStateDir + "/bans.json"
	MNBansPath = MNStateDir + "/bans.json"
)

// Installed reports whether the file at path exists.
func Installed(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// UVInstalled reports whether this host already has a Termit node.
func UVInstalled() bool { return Installed(UVConfigPath) }

// MNInstalled reports whether this host already has a Termit management server.
func MNInstalled() bool { return Installed(MNConfigPath) }

// OtherDecoyTemplate returns an archetype different from the one the first role uses. A combined
// default picks the other template for the second role, so the two names on one address do not show
// the same site. If the other role's template is unknown or there is only one template, the default
// template is returned.
func OtherDecoyTemplate(first string) string {
	templates := decoy.Templates()
	for _, candidate := range templates {
		if candidate != first {
			return candidate
		}
	}
	return decoy.TemplatePortal
}

// SamePath reports whether two paths name the same clean location.
func SamePath(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }
