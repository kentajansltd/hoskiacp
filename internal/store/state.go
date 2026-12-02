package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrNotFound is returned when a record does not exist.
var ErrNotFound = errors.New("kayıt bulunamadı")

// State is the agent's view of state.db. Only the agent writes to it.
type State struct {
	DB *sql.DB
}

// OpenState opens (and migrates) state.db.
func OpenState(path string) (*State, error) {
	db, err := OpenSQLite(path, stateMigrations, "migrations")
	if err != nil {
		return nil, err
	}
	return &State{DB: db}, nil
}

func (s *State) Close() error { return s.DB.Close() }

// Package is a quota template.
type Package struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	MaxSites       int    `json:"max_sites"`
	MaxAliases     int    `json:"max_aliases"`
	MaxDBs         int    `json:"max_dbs"`
	DiskMB         int    `json:"disk_mb"`
	PHPMaxChildren int    `json:"php_max_children"`
	Shell          string `json:"shell"`
	UserCount      int    `json:"user_count"`
}

// User is a panel user. Admins have no Linux user and no package.
type User struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	LinuxUID     *int   `json:"linux_uid"`
	Email        string `json:"email"`
	Role         string `json:"role"`
	PackageID    *int64 `json:"package_id"`
	PackageName  string `json:"package"`
	PasswordHash string `json:"-"`
	Suspended    bool   `json:"suspended"`
	PHPVersion   string `json:"php_version"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
}

// Job is one run of the job engine.
type Job struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	Actor      string    `json:"actor"`
	Target     string    `json:"target"`
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	StartedAt  string    `json:"started_at"`
	FinishedAt string    `json:"finished_at,omitempty"`
	Steps      []JobStep `json:"steps,omitempty"`
}

// JobStep is one step inside a job.
type JobStep struct {
	Seq    int    `json:"seq"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// AuditEntry is one append-only audit record.
type AuditEntry struct {
	ID           int64  `json:"id"`
	At           string `json:"at"`
	Actor        string `json:"actor"`
	Impersonator string `json:"impersonator,omitempty"`
	Action       string `json:"action"`
	Target       string `json:"target"`
	Result       string `json:"result"`
	IP           string `json:"ip,omitempty"`
}

// ---- packages ----

const packageCols = `p.id, p.name, p.max_sites, p.max_aliases, p.max_dbs, p.disk_mb, p.php_max_children, p.shell,
	(SELECT COUNT(*) FROM users u WHERE u.package_id = p.id)`

func scanPackage(sc interface{ Scan(...any) error }) (*Package, error) {
	var p Package
	err := sc.Scan(&p.ID, &p.Name, &p.MaxSites, &p.MaxAliases, &p.MaxDBs, &p.DiskMB, &p.PHPMaxChildren, &p.Shell, &p.UserCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (s *State) ListPackages(ctx context.Context) ([]Package, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+packageCols+` FROM packages p ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Package{}
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func (s *State) GetPackage(ctx context.Context, name string) (*Package, error) {
	return scanPackage(s.DB.QueryRowContext(ctx, `SELECT `+packageCols+` FROM packages p WHERE p.name = ?`, name))
}

func (s *State) GetPackageByID(ctx context.Context, id int64) (*Package, error) {
	return scanPackage(s.DB.QueryRowContext(ctx, `SELECT `+packageCols+` FROM packages p WHERE p.id = ?`, id))
}

func (s *State) CreatePackage(ctx context.Context, p *Package) error {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO packages (name, max_sites, max_aliases, max_dbs, disk_mb, php_max_children, shell)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, p.Name, p.MaxSites, p.MaxAliases, p.MaxDBs, p.DiskMB, p.PHPMaxChildren, p.Shell)
	if err != nil {
		if isUnique(err) {
			return fmt.Errorf("%q adında bir paket zaten var", p.Name)
		}
		return err
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

func (s *State) UpdatePackage(ctx context.Context, p *Package) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE packages SET max_sites=?, max_aliases=?, max_dbs=?, disk_mb=?, php_max_children=?, shell=? WHERE name=?`,
		p.MaxSites, p.MaxAliases, p.MaxDBs, p.DiskMB, p.PHPMaxChildren, p.Shell, p.Name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *State) DeletePackage(ctx context.Context, name string) error {
	p, err := s.GetPackage(ctx, name)
	if err != nil {
		return err
	}
	if p.UserCount > 0 {
		return fmt.Errorf("paket %d kullanıcı tarafından kullanılıyor", p.UserCount)
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM packages WHERE id = ?`, p.ID)
	return err
}

// ---- users ----

const userCols = `u.id, u.name, u.linux_uid, u.email, u.role, u.package_id, COALESCE(p.name,''), u.password_hash,
	u.suspended, u.php_version, u.status, u.created_at`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	var u User
	var uid sql.NullInt64
	var pkg sql.NullInt64
	err := sc.Scan(&u.ID, &u.Name, &uid, &u.Email, &u.Role, &pkg, &u.PackageName, &u.PasswordHash,
		&u.Suspended, &u.PHPVersion, &u.Status, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if uid.Valid {
		v := int(uid.Int64)
		u.LinuxUID = &v
	}
	if pkg.Valid {
		v := pkg.Int64
		u.PackageID = &v
	}
	return &u, nil
}

func (s *State) GetUser(ctx context.Context, name string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users u LEFT JOIN packages p ON p.id = u.package_id WHERE u.name = ?`, name))
}

func (s *State) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users u LEFT JOIN packages p ON p.id = u.package_id ORDER BY u.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

func (s *State) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role='admin' AND status='active'`).Scan(&n)
	return n, err
}

func (s *State) InsertUser(ctx context.Context, u *User) error {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO users (name, email, role, package_id, password_hash, php_version, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, u.Name, u.Email, u.Role, u.PackageID, u.PasswordHash, u.PHPVersion, u.Status)
	if err != nil {
		if isUnique(err) {
			return fmt.Errorf("%q adında bir kullanıcı zaten var", u.Name)
		}
		return err
	}
	u.ID, _ = res.LastInsertId()
	return nil
}

func (s *State) DeleteUserRow(ctx context.Context, name string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE name = ?`, name)
	return err
}

func (s *State) SetUserStatus(ctx context.Context, name, status string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET status = ? WHERE name = ?`, status, name)
	return err
}

func (s *State) SetUserLinuxUID(ctx context.Context, name string, uid *int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET linux_uid = ? WHERE name = ?`, uid, name)
	return err
}

func (s *State) SetUserPassword(ctx context.Context, name, hash string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE name = ?`, hash, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *State) SetUserSuspended(ctx context.Context, name string, v bool) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET suspended = ? WHERE name = ?`, v, name)
	return err
}

func (s *State) SetUserPackage(ctx context.Context, name string, pkgID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET package_id = ? WHERE name = ?`, pkgID, name)
	return err
}

// ---- php pools ----

func (s *State) UpsertPHPPool(ctx context.Context, userID int64, version, socket string, maxChildren int) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO php_pools (user_id, php_version, socket_path, max_children) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET php_version=excluded.php_version, socket_path=excluded.socket_path, max_children=excluded.max_children`,
		userID, version, socket, maxChildren)
	return err
}

func (s *State) DeletePHPPool(ctx context.Context, userID int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM php_pools WHERE user_id = ?`, userID)
	return err
}

// ---- jobs ----

func (s *State) StartJob(ctx context.Context, kind, actor, target string) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO jobs (kind, actor, target, status) VALUES (?, ?, ?, 'running')`, kind, actor, target)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *State) FinishJob(ctx context.Context, id int64, status, errMsg string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status = ?, error = NULLIF(?, ''), finished_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE id = ?`, status, errMsg, id)
	return err
}

func (s *State) SetStep(ctx context.Context, jobID int64, seq int, name, status, errMsg string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO job_steps (job_id, seq, name, status, error) VALUES (?, ?, ?, ?, NULLIF(?, ''))
		ON CONFLICT(job_id, seq) DO UPDATE SET status = excluded.status, error = excluded.error`, jobID, seq, name, status, errMsg)
	return err
}

// MarkInterruptedJobs flags jobs left "running" by a crashed agent and
// returns them so the agent can log them for the operator.
func (s *State) MarkInterruptedJobs(ctx context.Context) ([]Job, error) {
	jobs, err := s.listJobs(ctx, `WHERE status = 'running'`, 1000)
	if err != nil {
		return nil, err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE jobs SET status = 'interrupted', error = 'ajan iş sırasında durdu', finished_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE status = 'running'`)
	return jobs, err
}

func (s *State) ListJobs(ctx context.Context, limit int) ([]Job, error) {
	return s.listJobs(ctx, "", limit)
}

func (s *State) GetJob(ctx context.Context, id int64) (*Job, error) {
	jobs, err := s.listJobs(ctx, `WHERE id = ?`, 1, id)
	if err != nil {
		return nil, err
	}
	if len(jobs) == 0 {
		return nil, ErrNotFound
	}
	j := &jobs[0]
	rows, err := s.DB.QueryContext(ctx, `SELECT seq, name, status, COALESCE(error,'') FROM job_steps WHERE job_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var st JobStep
		if err := rows.Scan(&st.Seq, &st.Name, &st.Status, &st.Error); err != nil {
			return nil, err
		}
		j.Steps = append(j.Steps, st)
	}
	return j, rows.Err()
}

func (s *State) listJobs(ctx context.Context, where string, limit int, args ...any) ([]Job, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, kind, actor, target, status, COALESCE(error,''), started_at, COALESCE(finished_at,'')
		FROM jobs `+where+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var j Job
		if err := rows.Scan(&j.ID, &j.Kind, &j.Actor, &j.Target, &j.Status, &j.Error, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ---- audit ----

func (s *State) Audit(ctx context.Context, e AuditEntry) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO audit_log (actor, impersonator, action, target, result, ip) VALUES (?, NULLIF(?, ''), ?, ?, ?, NULLIF(?, ''))`,
		e.Actor, e.Impersonator, e.Action, e.Target, e.Result, e.IP)
	return err
}

func (s *State) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, at, actor, COALESCE(impersonator,''), action, target, result, COALESCE(ip,'')
		FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Impersonator, &e.Action, &e.Target, &e.Result, &e.IP); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
