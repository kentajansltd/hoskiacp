-- HoskiaCP panel state, version 2: web sites and their aliases.

CREATE TABLE sites (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    domain     TEXT    NOT NULL UNIQUE,           -- lowercase punycode
    ip         TEXT    NOT NULL DEFAULT '*',      -- '*' = every address
    ssl_status TEXT    NOT NULL DEFAULT 'none' CHECK (ssl_status IN ('none','letsencrypt','custom')),
    force_https INTEGER NOT NULL DEFAULT 0,
    hsts       INTEGER NOT NULL DEFAULT 0,
    suspended  INTEGER NOT NULL DEFAULT 0,
    status     TEXT    NOT NULL DEFAULT 'provisioning'
               CHECK (status IN ('provisioning','active','deleting')),
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX sites_user ON sites(user_id);

CREATE TABLE site_aliases (
    id      INTEGER PRIMARY KEY,
    site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    domain  TEXT    NOT NULL UNIQUE
);
CREATE INDEX site_aliases_site ON site_aliases(site_id);

-- A name is unique across the whole server, whether it is a site's main
-- domain or an alias of any site.
CREATE TRIGGER sites_domain_free BEFORE INSERT ON sites
WHEN EXISTS (SELECT 1 FROM site_aliases WHERE domain = NEW.domain)
BEGIN SELECT RAISE(ABORT, 'UNIQUE constraint failed: domain in use as alias'); END;

CREATE TRIGGER site_aliases_domain_free BEFORE INSERT ON site_aliases
WHEN EXISTS (SELECT 1 FROM sites WHERE domain = NEW.domain)
BEGIN SELECT RAISE(ABORT, 'UNIQUE constraint failed: domain in use as site'); END;
