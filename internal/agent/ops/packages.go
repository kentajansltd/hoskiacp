package ops

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/kentajansltd/hoskiacp/internal/agent/jobs"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/store"
	"github.com/kentajansltd/hoskiacp/internal/validate"
)

// PackageArgs is the input for package.create and package.update.
type PackageArgs struct {
	Name           string `json:"name"`
	MaxSites       int    `json:"max_sites"`
	MaxAliases     int    `json:"max_aliases"`
	MaxDBs         int    `json:"max_dbs"`
	DiskMB         int    `json:"disk_mb"`
	PHPMaxChildren int    `json:"php_max_children"`
	Shell          string `json:"shell"`
}

func (a PackageArgs) validate() error {
	if err := validate.PackageName(a.Name); err != nil {
		return err
	}
	if _, err := validate.Shell(a.Shell); err != nil {
		return err
	}
	checks := []struct {
		v        int
		min, max int
		name     string
	}{
		{a.MaxSites, 0, 10000, "site sayısı"},
		{a.MaxAliases, 0, 10000, "takma ad sayısı"},
		{a.MaxDBs, 0, 10000, "veritabanı sayısı"},
		{a.DiskMB, 0, 10 << 20, "disk (MB)"},
		{a.PHPMaxChildren, 1, 500, "PHP alt süreç sayısı"},
	}
	for _, c := range checks {
		if c.v < c.min || c.v > c.max {
			return fmt.Errorf("%s %d ile %d arasında olmalı", c.name, c.min, c.max)
		}
	}
	return nil
}

func (a PackageArgs) toStore() *store.Package {
	shell := a.Shell
	if shell == "" {
		shell = "nologin"
	}
	return &store.Package{Name: a.Name, MaxSites: a.MaxSites, MaxAliases: a.MaxAliases, MaxDBs: a.MaxDBs,
		DiskMB: a.DiskMB, PHPMaxChildren: a.PHPMaxChildren, Shell: shell}
}

type nameArgs struct {
	Name string `json:"name"`
}

func init() {
	register("package.list", opSpec{h: func(ctx context.Context, s *Service, c *Call, _ json.RawMessage) (any, int64, error) {
		pk, err := s.State.ListPackages(ctx)
		return pk, 0, err
	}})

	register("package.get", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		a, err := decode[nameArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		p, err := s.State.GetPackage(ctx, a.Name)
		return p, 0, notFoundOr(err, "paket")
	}})

	register("package.create", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		if err := requireAdmin(c); err != nil {
			return nil, 0, err
		}
		a, err := decode[PackageArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		if err := a.validate(); err != nil {
			return nil, 0, invalid(err)
		}
		p := a.toStore()
		if err := s.State.CreatePackage(ctx, p); err != nil {
			s.audit(ctx, c, "package.create", a.Name, err)
			return nil, 0, proto.Errf(proto.CodeConflict, "%s", err.Error())
		}
		s.audit(ctx, c, "package.create", a.Name, nil)
		return p, 0, nil
	}})

	register("package.update", opSpec{h: opPackageUpdate})

	register("package.delete", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		if err := requireAdmin(c); err != nil {
			return nil, 0, err
		}
		a, err := decode[nameArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		if a.Name == "default" {
			return nil, 0, proto.Errf(proto.CodeInvalid, "varsayılan paket silinemez")
		}
		err = s.State.DeletePackage(ctx, a.Name)
		s.audit(ctx, c, "package.delete", a.Name, err)
		if err != nil {
			if e := notFoundOr(err, "paket"); e != err {
				return nil, 0, e
			}
			return nil, 0, proto.Errf(proto.CodeConflict, "%s", err.Error())
		}
		return map[string]bool{"deleted": true}, 0, nil
	}})
}

// opPackageUpdate changes a package and re-applies it to every user on it
// (PHP pool size and login shell), all inside one job.
func opPackageUpdate(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
	if err := requireAdmin(c); err != nil {
		return nil, 0, err
	}
	a, err := decode[PackageArgs](raw)
	if err != nil {
		return nil, 0, err
	}
	if err := a.validate(); err != nil {
		return nil, 0, invalid(err)
	}
	old, err := s.State.GetPackage(ctx, a.Name)
	if err != nil {
		return nil, 0, notFoundOr(err, "paket")
	}
	next := a.toStore()
	next.ID = old.ID

	users, err := s.State.ListUsers(ctx)
	if err != nil {
		return nil, 0, err
	}

	steps := []jobs.Step{{
		Name:  "paket kaydını güncelle",
		Apply: func(ctx context.Context) error { return s.State.UpdatePackage(ctx, next) },
		Undo:  func(ctx context.Context) error { return s.State.UpdatePackage(ctx, old) },
	}}
	reload := false
	var locks []string
	for _, u := range users {
		if u.PackageID == nil || *u.PackageID != old.ID || u.Role != "user" || u.Status != "active" {
			continue
		}
		u := u
		reload = true
		locks = append(locks, "user:"+u.Name)
		steps = append(steps, s.poolSteps(u.Name, u.ID, u.PHPVersion, next.PHPMaxChildren, old.PHPMaxChildren, false)...)
		if next.Shell != old.Shell {
			newShell, _ := validate.Shell(next.Shell)
			oldShell, _ := validate.Shell(old.Shell)
			steps = append(steps, jobs.Step{
				Name:  "kabuğu ayarla: " + u.Name,
				Apply: func(ctx context.Context) error { return s.Sys.SetShell(ctx, u.Name, newShell) },
				Undo:  func(ctx context.Context) error { return s.Sys.SetShell(ctx, u.Name, oldShell) },
			})
		}
	}
	if reload {
		steps = append(steps, s.fpmTestReloadStep(s.Cfg.PHPVersion))
	}

	jobID, err := s.runJob(ctx, c, jobs.Job{Kind: "package.update", Target: a.Name, LockKey: "package:" + a.Name, Locks: locks, Steps: steps})
	if err != nil {
		return nil, jobID, err
	}
	p, err := s.State.GetPackage(ctx, a.Name)
	return p, jobID, err
}
