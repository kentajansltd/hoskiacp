// Package config reads /etc/hoskia/hoskia.toml.
package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/BurntSushi/toml"

	"github.com/kentajansltd/hoskiacp/internal/validate"
)

const DefaultPath = "/etc/hoskia/hoskia.toml"

// Config is the whole panel configuration. Every field has a default, so an
// empty or missing file works.
type Config struct {
	// AgentSocket is the Unix socket the agent listens on.
	AgentSocket string `toml:"agent_socket"`
	// StateDB is the agent's SQLite file.
	StateDB string `toml:"state_db"`
	// WebUser is the Linux user hoskia-web runs as; only it (and root) may
	// talk to the agent.
	WebUser string `toml:"web_user"`
	// PHPVersion is the PHP-FPM version used for user pools.
	PHPVersion string `toml:"php_version"`
	// HomeBase is where user homes live.
	HomeBase string `toml:"home_base"`
	// ListenIPv6 adds "listen [::]:80" to site vhosts. Turn it off on
	// servers booted with IPv6 disabled, where nginx -t would fail.
	ListenIPv6 bool `toml:"listen_ipv6"`

	Web WebConfig `toml:"web"`
}

// WebConfig configures hoskia-web.
type WebConfig struct {
	// Listen is where hoskia-web listens; nginx terminates TLS on the panel
	// port (8443) and proxies here.
	Listen string `toml:"listen"`
	// PanelPort is the public HTTPS port nginx serves the panel on.
	PanelPort int `toml:"panel_port"`
	// SessionsDB is hoskia-web's own SQLite file.
	SessionsDB string `toml:"sessions_db"`
	// InsecureCookies drops the Secure flag. Only for local development
	// over plain HTTP.
	InsecureCookies bool `toml:"insecure_cookies"`
	// TrustProxy makes hoskia-web read the client IP from X-Real-IP, which
	// the bundled nginx config sets. Keep it on behind nginx only.
	TrustProxy bool `toml:"trust_proxy"`
}

func Default() Config {
	return Config{
		AgentSocket: "/run/hoskia/agent.sock",
		StateDB:     "/var/lib/hoskia/state.db",
		WebUser:     "hoskia",
		PHPVersion:  "8.3",
		HomeBase:    "/home",
		ListenIPv6:  true,
		Web: WebConfig{
			Listen:     "127.0.0.1:8083",
			PanelPort:  8443,
			SessionsDB: "/var/lib/hoskia/web/sessions.db",
			TrustProxy: true,
		},
	}
}

// Load reads path on top of the defaults. A missing file is not an error.
func Load(path string) (Config, error) {
	c := Default()
	if path != "" {
		if _, err := toml.DecodeFile(path, &c); err != nil && !errors.Is(err, os.ErrNotExist) {
			return c, fmt.Errorf("%s: %w", path, err)
		}
	}
	if err := validate.PHPVersion(c.PHPVersion); err != nil {
		return c, err
	}
	return c, nil
}
