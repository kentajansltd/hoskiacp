package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/kentajansltd/hoskiacp/internal/agent/jobs"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/auth"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/templates"
	"github.com/kentajansltd/hoskiacp/internal/validate"
)

// UserCreateArgs is the input for user.create.
type UserCreateArgs struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Package  string `json:"package"`
}

// AdminCreateArgs is the input for admin.create (root CLI only).
type AdminCreateArgs struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type setPasswordArgs struct {
	Name            string `json:"name"`
	Password        string `json:"password"`
	CurrentPassword string `json:"current_password"`
}

type setPackageArgs struct {
	Name    string `json:"name"`
	Package string `json:"package"`
}

type loginArgs struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func init() {
	register("auth.login", opSpec{public: true, h: opLogin})
	register("admin.create", opSpec{rootOnly: true, h: opAdminCreate})
	register("user.list", opSpec{h: func(ctx context.Context, s *Service, c *Call, _ json.RawMessage) (any, int64, error) {
		if err := requireAdmin(c); err != nil {
			return nil, 0, err
		}
		u, err := s.State.ListUsers(ctx)
		return u, 0, err
	}})
	register("user.get", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		a, err := decode[nameArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		if err := requireSelfOrAdmin(c, a.Name); err != nil {
			return nil, 0, err
		}
		u, err := s.State.GetUser(ctx, a.Name)
		return u, 0, notFoundOr(err, "kullanıcı")
	}})
	register("user.create", opSpec{h: opUserCreate})
	register("user.delete", opSpec{h: opUserDelete})
	register("user.set_password", opSpec{h: opSetPassword})
	register("user.set_package", opSpec{h: opSetPackage})
}

func opLogin(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	a, err := decode[loginArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	c.ActorName = a.Username
	fail := proto.Errf(proto.CodeAuthFailed, "kullanıcı adı veya şifre hatalı")
	u, err := s.State.GetUser(ctx, a.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, 0, err
	}
	hash := auth.DummyHash
	if u != nil {
		hash = u.PasswordHash
	}
	ok, verr := auth.VerifyPassword(a.Password, hash)
	if verr != nil || !ok || u == nil {
		if u != nil {
			s.audit(ctx, c, "auth.login", a.Username, errors.New("hatalı şifre"))
		}
		return nil, 0, fail
	}
	if u.Status != "active" || u.Suspended {
		s.audit(ctx, c, "auth.login", a.Username, errors.New("hesap etkin değil"))
		return nil, 0, proto.Errf(proto.CodeAuthFailed, "hesap etkin değil")
	}
	s.audit(ctx, c, "auth.login", a.Username, nil)
	return u, 0, nil
}

func opAdminCreate(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	a, err := decode[AdminCreateArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	// Admin names follow the same rules, except that "admin" itself is a
	// natural first choice and has no Linux user behind it.
	if a.Name != "admin" {
		if err := validate.UserName(a.Name); err != nil {
			return nil, 0, invalid(err)
		}
	}
	if err := validate.Email(a.Email); err != nil {
		return nil, 0, invalid(err)
	}
	if err := validate.Password(a.Password); err != nil {
		return nil, 0, invalid(err)
	}
	hash, err := auth.HashPassword(a.Password)
	if err != nil {
		return nil, 0, err
	}
	u := &store.User{Name: a.Name, Email: a.Email, Role: "admin", PasswordHash: hash, PHPVersion: s.Cfg.PHPVersion, Status: "active"}
	if err := s.State.InsertUser(ctx, u); err != nil {
		s.audit(ctx, c, "admin.create", a.Name, err)
		return nil, 0, proto.Errf(proto.CodeConflict, "%s", err.Error())
	}
	s.audit(ctx, c, "admin.create", a.Name, nil)
	return u, 0, nil
}

func opUserCreate(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	if err := requireAdmin(c); err != nil {
		return nil, 0, err
	}
	a, err := decode[UserCreateArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	if a.Package == "" {
		a.Package = "default"
	}
	if err := validate.UserName(a.Name); err != nil {
		return nil, 0, invalid(err)
	}
	if err := validate.Email(a.Email); err != nil {
		return nil, 0, invalid(err)
	}
	if err := validate.Password(a.Password); err != nil {
		return nil, 0, invalid(err)
	}
	pkg, err := s.State.GetPackage(ctx, a.Package)
	if err != nil {
		return nil, 0, notFoundOr(err, "paket")
	}
	shell, err := validate.Shell(pkg.Shell)
	if err != nil {
		return nil, 0, invalid(err)
	}
	if _, err := s.State.GetUser(ctx, a.Name); err == nil {
		return nil, 0, proto.Errf(proto.CodeConflict, "%q adında bir panel kullanıcısı zaten var", a.Name)
	}
	if _, exists, err := s.Sys.LookupUser(a.Name); err != nil {
		return nil, 0, err
	} else if exists {
		return nil, 0, proto.Errf(proto.CodeConflict, "%q adında bir Linux kullanıcısı zaten var", a.Name)
	}
	if _, exists, err := s.Sys.LookupGroup(a.Name); err != nil {
		return nil, 0, err
	} else if exists {
		return nil, 0, proto.Errf(proto.CodeConflict, "%q adında bir Linux grubu zaten var", a.Name)
	}
	home := s.Cfg.home(a.Name)
	if ex, err := s.Sys.Exists(home); err != nil {
		return nil, 0, err
	} else if ex {
		return nil, 0, proto.Errf(proto.CodeConflict, "%s zaten var", home)
	}
	hash, err := auth.HashPassword(a.Password)
	if err != nil {
		return nil, 0, err
	}

	u := &store.User{Name: a.Name, Email: a.Email, Role: "user", PackageID: &pkg.ID, PasswordHash: hash,
		PHPVersion: s.Cfg.PHPVersion, Status: "provisioning"}
	var uid int

	steps := []jobs.Step{
		{
			Name:  "panel kaydını ekle",
			Apply: func(ctx context.Context) error { return s.State.InsertUser(ctx, u) },
			Undo:  func(ctx context.Context) error { return s.State.DeleteUserRow(ctx, u.Name) },
		},
		{
			Name: "Linux kullanıcısını aç",
			Apply: func(ctx context.Context) error {
				var err error
				uid, err = s.Sys.CreateUser(ctx, u.Name, shell, home)
				if err != nil {
					return err
				}
				return s.State.SetUserLinuxUID(ctx, u.Name, &uid)
			},
			Undo: func(ctx context.Context) error { return s.Sys.DeleteUser(ctx, u.Name) },
		},
		{
			Name: "ev dizinini hazırla",
			Apply: func(ctx context.Context) error {
				gid, ok, err := s.Sys.LookupGroup(u.Name)
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("grup %s bulunamadı", u.Name)
				}
				dirs := []struct {
					path     string
					mode     os.FileMode
					uid, gid int
				}{
					{home, 0o710, uid, gid},
					{home + "/web", 0o751, 0, gid},
					{home + "/tmp", 0o700, uid, gid},
				}
				for _, d := range dirs {
					if err := s.Sys.Mkdir(d.path, d.mode, d.uid, d.gid); err != nil {
						return err
					}
				}
				return nil
			},
			Undo: func(ctx context.Context) error { return s.Sys.RemoveTree(home) },
		},
		{
			Name: s.Cfg.UsersGroup + " grubuna ekle",
			Apply: func(ctx context.Context) error {
				if err := s.Sys.EnsureGroup(ctx, s.Cfg.UsersGroup); err != nil {
					return err
				}
				return s.Sys.AddToGroup(ctx, u.Name, s.Cfg.UsersGroup)
			},
			// userdel in the earlier undo drops the membership.
		},
	}
	steps = append(steps, s.poolSteps(u.Name, 0, s.Cfg.PHPVersion, pkg.PHPMaxChildren, 0, true)...)
	steps = append(steps, s.fpmTestReloadStep(s.Cfg.PHPVersion))
	steps = append(steps, jobs.Step{
		Name:  "kullanıcıyı etkinleştir",
		Apply: func(ctx context.Context) error { return s.State.SetUserStatus(ctx, u.Name, "active") },
		Undo:  func(ctx context.Context) error { return s.State.SetUserStatus(ctx, u.Name, "provisioning") },
	})

	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "user.create", Target: a.Name, LockKey: "user:" + a.Name, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	out, err := s.State.GetUser(ctx, a.Name)
	return out, jobID, err
}

func opUserDelete(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	if err := requireAdmin(c); err != nil {
		return nil, 0, err
	}
	a, err := decode[nameArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	if c.Actor != nil && c.Actor.Name == a.Name {
		return nil, 0, proto.Errf(proto.CodeInvalid, "kendi hesabınızı silemezsiniz")
	}
	u, err := s.State.GetUser(ctx, a.Name)
	if err != nil {
		return nil, 0, notFoundOr(err, "kullanıcı")
	}

	if u.Role == "admin" {
		n, err := s.State.CountAdmins(ctx)
		if err != nil {
			return nil, 0, err
		}
		if n <= 1 {
			return nil, 0, proto.Errf(proto.CodeInvalid, "son yönetici silinemez")
		}
		jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "user.delete", Target: a.Name, LockKey: "user:" + a.Name, Steps: []jobs.Step{{
			Name:  "panel kaydını sil",
			Apply: func(ctx context.Context) error { return s.State.DeleteUserRow(ctx, a.Name) },
		}}})
		if err != nil {
			return nil, jobID, err
		}
		return map[string]bool{"deleted": true}, jobID, nil
	}

	sites, err := s.State.ListSites(ctx, u.Name)
	if err != nil {
		return nil, 0, err
	}
	prevStatus := u.Status
	home := s.Cfg.home(u.Name)
	steps := []jobs.Step{{
		Name:  "silinecek olarak işaretle",
		Apply: func(ctx context.Context) error { return s.State.SetUserStatus(ctx, u.Name, "deleting") },
		Undo:  func(ctx context.Context) error { return s.State.SetUserStatus(ctx, u.Name, prevStatus) },
	}}
	// The user's sites go first: their vhosts point at the pool socket.
	var locks []string
	if len(sites) > 0 {
		locks = []string{nginxLock}
		for _, site := range sites {
			steps = append(steps, s.vhostRemoveStep(site.Domain))
		}
		steps = append(steps, s.nginxTestStep())
	}
	steps = append(steps, s.poolRemoveSteps(u)...)
	steps = append(steps, s.fpmTestReloadStep(u.PHPVersion))
	// Everything below is irreversible, so it runs last.
	steps = append(steps,
		jobs.Step{
			Name: "Linux kullanıcısını sil",
			Apply: func(ctx context.Context) error {
				if _, ok, err := s.Sys.LookupUser(u.Name); err != nil || !ok {
					return err // already gone is fine
				}
				return s.Sys.DeleteUser(ctx, u.Name)
			},
		},
	)
	// userdel is the step most likely to fail, so the site cleanup (nginx
	// reload, log files) waits until it has worked. Site directories go
	// with the home directory, site rows with the user row.
	if len(sites) > 0 {
		steps = append(steps, s.siteCleanupSteps(u.Name, sites, false)...)
	}
	steps = append(steps,
		jobs.Step{
			Name:  "ev dizinini sil",
			Apply: func(ctx context.Context) error { return s.Sys.RemoveTree(home) },
		},
		jobs.Step{
			Name:  "panel kaydını sil",
			Apply: func(ctx context.Context) error { return s.State.DeleteUserRow(ctx, u.Name) },
		},
	)
	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "user.delete", Target: a.Name, LockKey: "user:" + a.Name, Locks: locks, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	return map[string]bool{"deleted": true}, jobID, nil
}

func opSetPassword(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	a, err := decode[setPasswordArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	if err := requireSelfOrAdmin(c, a.Name); err != nil {
		return nil, 0, err
	}
	if err := validate.Password(a.Password); err != nil {
		return nil, 0, invalid(err)
	}
	u, err := s.State.GetUser(ctx, a.Name)
	if err != nil {
		return nil, 0, notFoundOr(err, "kullanıcı")
	}
	// Changing your own password always needs the current one, admins too.
	if c.Actor != nil && c.Actor.Name == a.Name {
		ok, verr := auth.VerifyPassword(a.CurrentPassword, u.PasswordHash)
		if verr != nil || !ok {
			s.audit(ctx, c, "user.set_password", a.Name, errors.New("mevcut şifre hatalı"))
			return nil, 0, proto.Errf(proto.CodeInvalid, "mevcut şifre hatalı")
		}
	}
	hash, err := auth.HashPassword(a.Password)
	if err != nil {
		return nil, 0, err
	}
	err = s.State.SetUserPassword(ctx, a.Name, hash)
	s.audit(ctx, c, "user.set_password", a.Name, err)
	if err != nil {
		return nil, 0, err
	}
	return map[string]bool{"changed": true}, 0, nil
}

func opSetPackage(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	if err := requireAdmin(c); err != nil {
		return nil, 0, err
	}
	a, err := decode[setPackageArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	u, err := s.State.GetUser(ctx, a.Name)
	if err != nil {
		return nil, 0, notFoundOr(err, "kullanıcı")
	}
	if u.Role != "user" || u.PackageID == nil {
		return nil, 0, proto.Errf(proto.CodeInvalid, "yöneticilere paket atanmaz")
	}
	if u.Status != "active" {
		return nil, 0, proto.Errf(proto.CodeConflict, "kullanıcı etkin değil (%s)", u.Status)
	}
	next, err := s.State.GetPackage(ctx, a.Package)
	if err != nil {
		return nil, 0, notFoundOr(err, "paket")
	}
	old, err := s.State.GetPackageByID(ctx, *u.PackageID)
	if err != nil {
		return nil, 0, err
	}
	newShell, err := validate.Shell(next.Shell)
	if err != nil {
		return nil, 0, invalid(err)
	}
	oldShell, _ := validate.Shell(old.Shell)

	steps := []jobs.Step{{
		Name:  "paketi değiştir",
		Apply: func(ctx context.Context) error { return s.State.SetUserPackage(ctx, u.Name, next.ID) },
		Undo:  func(ctx context.Context) error { return s.State.SetUserPackage(ctx, u.Name, old.ID) },
	}}
	steps = append(steps, s.poolSteps(u.Name, u.ID, u.PHPVersion, next.PHPMaxChildren, old.PHPMaxChildren, false)...)
	steps = append(steps, s.fpmTestReloadStep(u.PHPVersion))
	if newShell != oldShell {
		steps = append(steps, jobs.Step{
			Name:  "kabuğu ayarla",
			Apply: func(ctx context.Context) error { return s.Sys.SetShell(ctx, u.Name, newShell) },
			Undo:  func(ctx context.Context) error { return s.Sys.SetShell(ctx, u.Name, oldShell) },
		})
	}
	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "user.set_package", Target: a.Name, LockKey: "user:" + a.Name, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	out, err := s.State.GetUser(ctx, a.Name)
	return out, jobID, err
}

// ---- PHP-FPM pool steps ----

// poolSteps writes (or rewrites) the user's pool file and its php_pools row.
// userID 0 means "look it up when the step runs" (the row is inserted by an
// earlier step of the same job). The undo restores the previous file, or
// removes it, and reloads PHP-FPM so the running config matches again.
func (s *Service) poolSteps(name string, userID int64, version string, maxChildren, oldMax int, create bool) []jobs.Step {
	path := s.Cfg.poolPath(version, name)
	sock := s.Cfg.socketPath(name)
	var prev []byte
	var hadPrev bool
	return []jobs.Step{{
		Name: "PHP-FPM havuzunu yaz: " + name,
		Apply: func(ctx context.Context) error {
			if userID == 0 {
				u, err := s.State.GetUser(ctx, name)
				if err != nil {
					return err
				}
				userID = u.ID
			}
			if b, err := s.Sys.ReadFile(path); err == nil {
				prev, hadPrev = b, true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if create && hadPrev {
				return fmt.Errorf("%s zaten var", path)
			}
			body, err := templates.RenderPHPPool(templates.PHPPool{
				User: name, Home: s.Cfg.home(name), Socket: sock, MaxChildren: maxChildren,
			})
			if err != nil {
				return err
			}
			if err := s.Sys.WriteFileAtomic(path, body, 0o644); err != nil {
				return err
			}
			return s.State.UpsertPHPPool(ctx, userID, version, sock, maxChildren)
		},
		Undo: func(ctx context.Context) error {
			if hadPrev {
				if err := s.Sys.WriteFileAtomic(path, prev, 0o644); err != nil {
					return err
				}
				if err := s.State.UpsertPHPPool(ctx, userID, version, sock, oldMax); err != nil {
					return err
				}
			} else {
				if err := s.Sys.RemoveFile(path); err != nil {
					return err
				}
				if err := s.State.DeletePHPPool(ctx, userID); err != nil {
					return err
				}
			}
			return s.Sys.PHPFPMReload(ctx, version)
		},
	}}
}

// poolRemoveSteps removes the pool file (undo puts it back and reloads).
func (s *Service) poolRemoveSteps(u *store.User) []jobs.Step {
	path := s.Cfg.poolPath(u.PHPVersion, u.Name)
	sock := s.Cfg.socketPath(u.Name)
	var prev []byte
	var hadPrev bool
	var maxChildren int
	return []jobs.Step{{
		Name: "PHP-FPM havuzunu kaldır",
		Apply: func(ctx context.Context) error {
			if u.PackageID != nil {
				if p, err := s.State.GetPackageByID(ctx, *u.PackageID); err == nil {
					maxChildren = p.PHPMaxChildren
				}
			}
			if b, err := s.Sys.ReadFile(path); err == nil {
				prev, hadPrev = b, true
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := s.Sys.RemoveFile(path); err != nil {
				return err
			}
			return s.State.DeletePHPPool(ctx, u.ID)
		},
		Undo: func(ctx context.Context) error {
			if !hadPrev {
				return nil
			}
			if err := s.Sys.WriteFileAtomic(path, prev, 0o644); err != nil {
				return err
			}
			if err := s.State.UpsertPHPPool(ctx, u.ID, u.PHPVersion, sock, maxChildren); err != nil {
				return err
			}
			return s.Sys.PHPFPMReload(ctx, u.PHPVersion)
		},
	}}
}

// fpmTestReloadStep refuses to reload a config that does not pass
// "php-fpm -t"; the failing step triggers rollback of the pool file.
func (s *Service) fpmTestReloadStep(version string) jobs.Step {
	return jobs.Step{
		Name: "php-fpm" + version + " -t ve reload",
		Apply: func(ctx context.Context) error {
			if err := s.Sys.PHPFPMTest(ctx, version); err != nil {
				return fmt.Errorf("yapılandırma testi başarısız: %w", err)
			}
			return s.Sys.PHPFPMReload(ctx, version)
		},
	}
}
