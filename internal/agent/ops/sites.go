package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/kentajansltd/hoskiacp/internal/agent/jobs"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/templates"
	"github.com/kentajansltd/hoskiacp/internal/validate"
)

// SiteCreateArgs is the input for site.create.
type SiteCreateArgs struct {
	// User owns the site. Admins must set it; a user may leave it empty
	// (or give their own name).
	User    string   `json:"user"`
	Domain  string   `json:"domain"`
	Aliases []string `json:"aliases"`
	// NoWWW skips the automatic "www.<domain>" alias.
	NoWWW bool `json:"no_www"`
}

type siteListArgs struct {
	User string `json:"user"`
}

type domainArgs struct {
	Domain string `json:"domain"`
}

type aliasArgs struct {
	Domain string `json:"domain"`
	Alias  string `json:"alias"`
}

// nginxLock serialises every job that writes nginx config and runs
// "nginx -t", so one job's test never sees another job's half-written file.
const nginxLock = "nginx"

func init() {
	register("site.list", opSpec{h: opSiteList})
	register("site.get", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		a, err := decode[domainArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		site, err := s.siteFor(ctx, c, a.Domain)
		return site, 0, err
	}})
	register("site.create", opSpec{h: opSiteCreate})
	register("site.delete", opSpec{h: opSiteDelete})
	register("site.alias_add", opSpec{h: opAliasAdd})
	register("site.alias_remove", opSpec{h: opAliasRemove})
}

func opSiteList(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	a, err := decode[siteListArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	user := a.User
	if !c.IsAdmin() {
		if user != "" && user != c.ActorName {
			return nil, 0, proto.Errf(proto.CodeForbidden, "bu kayda erişim yetkiniz yok")
		}
		user = c.ActorName
	}
	sites, err := s.State.ListSites(ctx, user)
	return sites, 0, err
}

// siteFor loads a site the actor may act on. A user who does not own the
// site gets "not found", so domain names of other users do not leak.
func (s *Service) siteFor(ctx context.Context, c *Call, domain string) (*store.Site, error) {
	d, err := validate.Domain(domain)
	if err != nil {
		return nil, invalid(err)
	}
	site, err := s.State.GetSite(ctx, d)
	if err != nil {
		return nil, notFoundOr(err, "site")
	}
	if !c.IsAdmin() && site.User != c.ActorName {
		return nil, proto.Errf(proto.CodeNotFound, "site bulunamadı")
	}
	return site, nil
}

// siteOwner resolves and checks the user a new site belongs to.
func (s *Service) siteOwner(ctx context.Context, c *Call, name string) (*store.User, *store.Package, error) {
	if !c.IsAdmin() {
		if name != "" && name != c.ActorName {
			return nil, nil, proto.Errf(proto.CodeForbidden, "yalnız kendi hesabınıza site ekleyebilirsiniz")
		}
		name = c.ActorName
	}
	if name == "" {
		return nil, nil, proto.Errf(proto.CodeInvalid, "sitenin sahibi olacak kullanıcıyı seçin")
	}
	u, err := s.State.GetUser(ctx, name)
	if err != nil {
		return nil, nil, notFoundOr(err, "kullanıcı")
	}
	if u.Role != "user" || u.PackageID == nil {
		return nil, nil, proto.Errf(proto.CodeInvalid, "yöneticilerin sitesi olmaz; siteyi bir kullanıcıya ekleyin")
	}
	if u.Status != "active" || u.Suspended {
		return nil, nil, proto.Errf(proto.CodeConflict, "kullanıcı etkin değil")
	}
	pkg, err := s.State.GetPackageByID(ctx, *u.PackageID)
	if err != nil {
		return nil, nil, err
	}
	return u, pkg, nil
}

// normalizeAliases validates, lowercases and de-duplicates aliases.
func normalizeAliases(domain string, in []string) ([]string, error) {
	seen := map[string]bool{domain: true}
	var out []string
	for _, a := range in {
		if strings.TrimSpace(a) == "" {
			continue
		}
		n, err := validate.Domain(a)
		if err != nil {
			return nil, err
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func limitOrTaken(err error) error {
	var le *store.LimitError
	var te *store.TakenError
	switch {
	case errors.As(err, &le):
		return proto.Errf(proto.CodeConflict, "%s", le.Msg)
	case errors.As(err, &te):
		return proto.Errf(proto.CodeConflict, "%s", te.Msg)
	}
	return err
}

func opSiteCreate(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	a, err := decode[SiteCreateArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	u, pkg, err := s.siteOwner(ctx, c, a.User)
	if err != nil {
		return nil, 0, err
	}
	domain, err := validate.Domain(a.Domain)
	if err != nil {
		return nil, 0, invalid(err)
	}
	aliases, err := normalizeAliases(domain, a.Aliases)
	if err != nil {
		return nil, 0, invalid(err)
	}
	// "www." is added unless asked not to, the domain already is a www
	// name, or the package has no room left for it.
	if www := "www." + domain; !a.NoWWW && !strings.HasPrefix(domain, "www.") && len(aliases) < pkg.MaxAliases {
		if _, err := validate.Domain(www); err == nil && !contains(aliases, www) {
			aliases = append([]string{www}, aliases...)
		}
	}

	site := &store.Site{UserID: u.ID, User: u.Name, Domain: domain, Aliases: aliases, IP: "*", Status: "provisioning"}
	if err := s.State.CheckNewSite(ctx, site, pkg.MaxSites, pkg.MaxAliases, validate.ParentDomains); err != nil {
		return nil, 0, limitOrTaken(err)
	}

	uid, ok, err := s.Sys.LookupUser(u.Name)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return nil, 0, proto.Errf(proto.CodeConflict, "%s için Linux kullanıcısı yok", u.Name)
	}
	gid, ok, err := s.Sys.LookupGroup(u.Name)
	if err != nil || !ok {
		return nil, 0, fmt.Errorf("grup %s bulunamadı: %v", u.Name, err)
	}
	webGID, ok, err := s.Sys.LookupGroup(s.Cfg.WebServerUser)
	if err != nil || !ok {
		return nil, 0, fmt.Errorf("grup %s bulunamadı: %v", s.Cfg.WebServerUser, err)
	}
	if ex, err := s.Sys.Exists(s.Cfg.poolPath(u.PHPVersion, u.Name)); err != nil {
		return nil, 0, err
	} else if !ex {
		return nil, 0, proto.Errf(proto.CodeConflict, "%s için PHP-FPM havuzu yok; kullanıcıyı yeniden oluşturun", u.Name)
	}
	dir := s.Cfg.siteDir(u.Name, domain)
	vhost := s.Cfg.vhostPath(domain)
	accessLog, errorLog := s.Cfg.accessLog(domain), s.Cfg.errorLog(domain)
	for _, p := range []string{dir, vhost, accessLog, errorLog} {
		if ex, err := s.Sys.Exists(p); err != nil {
			return nil, 0, err
		} else if ex {
			return nil, 0, proto.Errf(proto.CodeConflict, "%s zaten var; önce elle kaldırın", p)
		}
	}
	vhostBody, err := s.renderVhost(u, domain, aliases, site.IP)
	if err != nil {
		return nil, 0, err
	}
	welcome, err := templates.RenderWelcome(domain)
	if err != nil {
		return nil, 0, err
	}

	steps := []jobs.Step{
		{
			Name: "panel kaydını ekle",
			Apply: func(ctx context.Context) error {
				return s.State.InsertSite(ctx, site, pkg.MaxSites, pkg.MaxAliases, validate.ParentDomains)
			},
			Undo: func(ctx context.Context) error { return s.State.DeleteSiteRow(ctx, domain) },
		},
		{
			Name: "log dosyalarını aç",
			Apply: func(ctx context.Context) error {
				for _, p := range []string{accessLog, errorLog} {
					if err := s.Sys.CreateFile(p, nil, 0o640, 0, gid); err != nil {
						return err
					}
				}
				return nil
			},
			Undo: func(ctx context.Context) error {
				return errors.Join(s.Sys.RemoveFile(accessLog), s.Sys.RemoveFile(errorLog))
			},
		},
		{
			Name: "site dizinlerini aç",
			Apply: func(ctx context.Context) error {
				// nginx may pass through the 710 home, nothing more.
				if err := s.Sys.GrantTraverse(ctx, s.Cfg.home(u.Name), s.Cfg.WebServerUser); err != nil {
					return err
				}
				// The site directory stays root-owned so the user cannot
				// swap public_html or logs for something else.
				if err := s.Sys.Mkdir(dir, 0o751, 0, gid); err != nil {
					return err
				}
				// public_html is created as root, filled, and only then
				// handed to the user: root never writes into a directory
				// the user already controls.
				pub := dir + "/public_html"
				if err := s.Sys.Mkdir(pub, 0o755, 0, 0); err != nil {
					return err
				}
				if err := s.Sys.CreateFile(pub+"/index.html", welcome, 0o644, uid, gid); err != nil {
					return err
				}
				if err := s.Sys.Chown(pub, 0o750, uid, webGID); err != nil {
					return err
				}
				if err := s.Sys.Mkdir(dir+"/private", 0o700, uid, gid); err != nil {
					return err
				}
				logs := dir + "/logs"
				if err := s.Sys.Mkdir(logs, 0o750, 0, gid); err != nil {
					return err
				}
				if err := s.Sys.Symlink(accessLog, logs+"/access.log"); err != nil {
					return err
				}
				return s.Sys.Symlink(errorLog, logs+"/error.log")
			},
			Undo: func(ctx context.Context) error { return s.Sys.RemoveTree(dir) },
		},
		{
			Name:  "nginx yapılandırmasını yaz",
			Apply: func(ctx context.Context) error { return s.Sys.WriteFileAtomic(vhost, vhostBody, 0o644) },
			Undo:  func(ctx context.Context) error { return s.Sys.RemoveFile(vhost) },
		},
		s.nginxTestStep(),
		{
			Name:  "siteyi etkinleştir",
			Apply: func(ctx context.Context) error { return s.State.SetSiteStatus(ctx, domain, "active") },
			Undo:  func(ctx context.Context) error { return s.State.SetSiteStatus(ctx, domain, "provisioning") },
		},
		s.nginxReloadStep(),
	}
	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "site.create", Target: domain, LockKey: "user:" + u.Name, Locks: []string{nginxLock}, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	out, err := s.State.GetSite(ctx, domain)
	return out, jobID, err
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Service) renderVhost(u *store.User, domain string, aliases []string, ip string) ([]byte, error) {
	return templates.RenderNginxSite(templates.NginxSite{
		User: u.Name, Domain: domain, Aliases: aliases, Listen: ip, IPv6: !s.Cfg.NoIPv6,
		Root:      s.Cfg.siteDir(u.Name, domain) + "/public_html",
		AccessLog: s.Cfg.accessLog(domain), ErrorLog: s.Cfg.errorLog(domain),
		PHPSocket: s.Cfg.socketPath(u.Name),
	})
}

// nginxTestStep fails the job when the whole nginx config no longer passes
// "nginx -t": a broken vhost is rolled back before any reload.
func (s *Service) nginxTestStep() jobs.Step {
	return jobs.Step{
		Name: "nginx -t",
		Apply: func(ctx context.Context) error {
			if err := s.Sys.NginxTest(ctx); err != nil {
				return fmt.Errorf("nginx yapılandırma testi başarısız, reload yapılmadı: %w", err)
			}
			return nil
		},
	}
}

// nginxReloadStep queues a reload. It must be the last reversible point of
// a job: the config it reloads has already passed nginx -t.
func (s *Service) nginxReloadStep() jobs.Step {
	return jobs.Step{
		Name:  "nginx reload (kuyruğa)",
		Apply: func(ctx context.Context) error { s.reload.Request(); return nil },
	}
}

// vhostRemoveStep deletes a vhost file; undo puts the old content back.
func (s *Service) vhostRemoveStep(domain string) jobs.Step {
	path := s.Cfg.vhostPath(domain)
	var prev []byte
	var had bool
	return jobs.Step{
		Name: "nginx yapılandırmasını kaldır: " + domain,
		Apply: func(ctx context.Context) error {
			b, err := s.Sys.ReadFile(path)
			if err == nil {
				prev, had = b, true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return s.Sys.RemoveFile(path)
		},
		Undo: func(ctx context.Context) error {
			if !had {
				return nil
			}
			return s.Sys.WriteFileAtomic(path, prev, 0o644)
		},
	}
}

// vhostRewriteStep renders the vhost from the site's current aliases (read
// when the step runs, after an earlier step changed them).
func (s *Service) vhostRewriteStep(u *store.User, domain string) jobs.Step {
	path := s.Cfg.vhostPath(domain)
	var prev []byte
	var had bool
	return jobs.Step{
		Name: "nginx yapılandırmasını yeniden yaz",
		Apply: func(ctx context.Context) error {
			site, err := s.State.GetSite(ctx, domain)
			if err != nil {
				return err
			}
			body, err := s.renderVhost(u, domain, site.Aliases, site.IP)
			if err != nil {
				return err
			}
			if b, err := s.Sys.ReadFile(path); err == nil {
				prev, had = b, true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return s.Sys.WriteFileAtomic(path, body, 0o644)
		},
		Undo: func(ctx context.Context) error {
			if had {
				return s.Sys.WriteFileAtomic(path, prev, 0o644)
			}
			return s.Sys.RemoveFile(path)
		},
	}
}

// siteCleanupSteps are the irreversible tail of removing sites: queue the
// reload, then delete log files (and the site tree unless the whole home
// goes anyway).
func (s *Service) siteCleanupSteps(user string, sites []store.Site, removeDirs bool) []jobs.Step {
	steps := []jobs.Step{s.nginxReloadStep()}
	for _, site := range sites {
		domain := site.Domain
		if removeDirs {
			dir := s.Cfg.siteDir(user, domain)
			steps = append(steps, jobs.Step{
				Name:  "site dizinini sil: " + domain,
				Apply: func(ctx context.Context) error { return s.Sys.RemoveTree(dir) },
			})
		}
		steps = append(steps, jobs.Step{
			Name: "log dosyalarını sil: " + domain,
			Apply: func(ctx context.Context) error {
				return errors.Join(s.Sys.RemoveFile(s.Cfg.accessLog(domain)), s.Sys.RemoveFile(s.Cfg.errorLog(domain)))
			},
		})
	}
	return steps
}

func opSiteDelete(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	a, err := decode[domainArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	site, err := s.siteFor(ctx, c, a.Domain)
	if err != nil {
		return nil, 0, err
	}
	domain, prevStatus := site.Domain, site.Status
	steps := []jobs.Step{
		{
			Name:  "silinecek olarak işaretle",
			Apply: func(ctx context.Context) error { return s.State.SetSiteStatus(ctx, domain, "deleting") },
			Undo:  func(ctx context.Context) error { return s.State.SetSiteStatus(ctx, domain, prevStatus) },
		},
		s.vhostRemoveStep(domain),
		s.nginxTestStep(),
	}
	// Everything below is irreversible, so it runs last.
	steps = append(steps, s.siteCleanupSteps(site.User, []store.Site{*site}, true)...)
	steps = append(steps, jobs.Step{
		Name:  "panel kaydını sil",
		Apply: func(ctx context.Context) error { return s.State.DeleteSiteRow(ctx, domain) },
	})
	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "site.delete", Target: domain, LockKey: "user:" + site.User, Locks: []string{nginxLock}, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	return map[string]bool{"deleted": true}, jobID, nil
}

func (s *Service) aliasPrep(ctx context.Context, c *Call, raw json.RawMessage) (*store.Site, *store.User, string, error) {
	a, err := decode[aliasArgs](raw)
	if err != nil {
		return nil, nil, "", err
	}
	site, err := s.siteFor(ctx, c, a.Domain)
	if err != nil {
		return nil, nil, "", err
	}
	if site.Status != "active" {
		return nil, nil, "", proto.Errf(proto.CodeConflict, "site etkin değil (%s)", site.Status)
	}
	alias, err := validate.Domain(a.Alias)
	if err != nil {
		return nil, nil, "", invalid(err)
	}
	u, err := s.State.GetUser(ctx, site.User)
	if err != nil {
		return nil, nil, "", err
	}
	return site, u, alias, nil
}

func opAliasAdd(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	site, u, alias, err := s.aliasPrep(ctx, c, raw)
	if err != nil {
		return nil, 0, err
	}
	if u.PackageID == nil {
		return nil, 0, proto.Errf(proto.CodeInvalid, "kullanıcının paketi yok")
	}
	pkg, err := s.State.GetPackageByID(ctx, *u.PackageID)
	if err != nil {
		return nil, 0, err
	}
	if alias == site.Domain || contains(site.Aliases, alias) {
		return nil, 0, proto.Errf(proto.CodeConflict, "%s bu sitede zaten var", alias)
	}
	if len(site.Aliases) >= pkg.MaxAliases {
		return nil, 0, proto.Errf(proto.CodeConflict, "paket sınırı: site başına en çok %d takma ad", pkg.MaxAliases)
	}
	if err := s.State.CheckAlias(ctx, site, alias, validate.ParentDomains); err != nil {
		return nil, 0, limitOrTaken(err)
	}
	steps := []jobs.Step{
		{
			Name: "takma adı kaydet: " + alias,
			Apply: func(ctx context.Context) error {
				return limitOrTaken(s.State.InsertAlias(ctx, site, alias, pkg.MaxAliases, validate.ParentDomains))
			},
			Undo: func(ctx context.Context) error { return s.State.DeleteAlias(ctx, site.ID, alias) },
		},
		s.vhostRewriteStep(u, site.Domain),
		s.nginxTestStep(),
		s.nginxReloadStep(),
	}
	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "site.alias_add", Target: site.Domain + " +" + alias, LockKey: "user:" + u.Name, Locks: []string{nginxLock}, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	out, err := s.State.GetSite(ctx, site.Domain)
	return out, jobID, err
}

func opAliasRemove(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	site, u, alias, err := s.aliasPrep(ctx, c, raw)
	if err != nil {
		return nil, 0, err
	}
	if !contains(site.Aliases, alias) {
		return nil, 0, proto.Errf(proto.CodeNotFound, "%s bu sitenin takma adı değil", alias)
	}
	steps := []jobs.Step{
		{
			Name:  "takma adı sil: " + alias,
			Apply: func(ctx context.Context) error { return s.State.DeleteAlias(ctx, site.ID, alias) },
			Undo:  func(ctx context.Context) error { return s.State.RestoreAlias(ctx, site.ID, alias) },
		},
		s.vhostRewriteStep(u, site.Domain),
		s.nginxTestStep(),
		s.nginxReloadStep(),
	}
	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "site.alias_remove", Target: site.Domain + " -" + alias, LockKey: "user:" + u.Name, Locks: []string{nginxLock}, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	out, err := s.State.GetSite(ctx, site.Domain)
	return out, jobID, err
}
