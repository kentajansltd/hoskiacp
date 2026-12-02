package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/net/idna"
)

// Site is one web site (nginx vhost) of a user.
type Site struct {
	ID      int64    `json:"id"`
	UserID  int64    `json:"-"`
	User    string   `json:"user"`
	Domain  string   `json:"domain"`
	Display string   `json:"display"` // Unicode form for the UI
	Aliases []string `json:"aliases"`
	// AliasesDisplay holds the Unicode forms, in the order of Aliases.
	AliasesDisplay []string `json:"aliases_display"`
	IP             string   `json:"ip"`
	SSLStatus      string   `json:"ssl_status"`
	ForceHTTPS     bool     `json:"force_https"`
	HSTS           bool     `json:"hsts"`
	Suspended      bool     `json:"suspended"`
	Status         string   `json:"status"`
	CreatedAt      string   `json:"created_at"`
}

// LimitError reports that a package limit would be exceeded.
type LimitError struct{ Msg string }

func (e *LimitError) Error() string { return e.Msg }

// TakenError reports that a domain is already used on this server.
type TakenError struct{ Msg string }

func (e *TakenError) Error() string { return e.Msg }

const siteCols = `s.id, s.user_id, u.name, s.domain, s.ip, s.ssl_status, s.force_https, s.hsts, s.suspended, s.status, s.created_at`

func scanSite(sc interface{ Scan(...any) error }) (*Site, error) {
	var s Site
	err := sc.Scan(&s.ID, &s.UserID, &s.User, &s.Domain, &s.IP, &s.SSLStatus, &s.ForceHTTPS, &s.HSTS, &s.Suspended, &s.Status, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.Aliases = []string{}
	s.AliasesDisplay = []string{}
	s.Display = displayDomain(s.Domain)
	return &s, nil
}

// GetSite returns a site with its aliases.
func (st *State) GetSite(ctx context.Context, domain string) (*Site, error) {
	s, err := scanSite(st.DB.QueryRowContext(ctx, `SELECT `+siteCols+` FROM sites s JOIN users u ON u.id = s.user_id WHERE s.domain = ?`, domain))
	if err != nil {
		return nil, err
	}
	if err := st.loadAliases(ctx, []*Site{s}); err != nil {
		return nil, err
	}
	return s, nil
}

// ListSites lists all sites, or only those of user when it is not empty.
func (st *State) ListSites(ctx context.Context, user string) ([]Site, error) {
	q := `SELECT ` + siteCols + ` FROM sites s JOIN users u ON u.id = s.user_id`
	var args []any
	if user != "" {
		q += ` WHERE u.name = ?`
		args = append(args, user)
	}
	rows, err := st.DB.QueryContext(ctx, q+` ORDER BY s.domain`, args...)
	if err != nil {
		return nil, err
	}
	var ptrs []*Site
	for rows.Next() {
		s, err := scanSite(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		ptrs = append(ptrs, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := st.loadAliases(ctx, ptrs); err != nil {
		return nil, err
	}
	out := make([]Site, 0, len(ptrs))
	for _, p := range ptrs {
		out = append(out, *p)
	}
	return out, nil
}

func (st *State) loadAliases(ctx context.Context, sites []*Site) error {
	if len(sites) == 0 {
		return nil
	}
	byID := map[int64]*Site{}
	ph := make([]string, 0, len(sites))
	args := make([]any, 0, len(sites))
	for _, s := range sites {
		byID[s.ID] = s
		ph = append(ph, "?")
		args = append(args, s.ID)
	}
	rows, err := st.DB.QueryContext(ctx, `SELECT site_id, domain FROM site_aliases WHERE site_id IN (`+strings.Join(ph, ",")+`) ORDER BY id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var d string
		if err := rows.Scan(&id, &d); err != nil {
			return err
		}
		byID[id].Aliases = append(byID[id].Aliases, d)
		byID[id].AliasesDisplay = append(byID[id].AliasesDisplay, displayDomain(d))
	}
	return rows.Err()
}

// CountSites returns how many sites a user has.
func (st *State) CountSites(ctx context.Context, userID int64) (int, error) {
	var n int
	err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// checkDomainsTx makes sure none of the names is in use and that no parent
// of them belongs to another user.
func checkDomainsTx(ctx context.Context, tx *sql.Tx, userID int64, names []string, parents func(string) []string) error {
	for _, d := range names {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM sites WHERE domain = ?) + (SELECT COUNT(*) FROM site_aliases WHERE domain = ?)`, d, d).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return &TakenError{fmt.Sprintf("%s bu sunucuda zaten kullanılıyor", d)}
		}
		for _, p := range parents(d) {
			var owner int64
			err := tx.QueryRowContext(ctx, `SELECT user_id FROM sites WHERE domain = ?
				UNION ALL SELECT s.user_id FROM site_aliases a JOIN sites s ON s.id = a.site_id WHERE a.domain = ? LIMIT 1`, p, p).Scan(&owner)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if owner != userID {
				return &TakenError{fmt.Sprintf("%s başka bir kullanıcıya ait; alt alan adı eklenemez", p)}
			}
		}
	}
	return nil
}

// CheckNewSite runs the checks InsertSite runs, without writing, so the
// agent can refuse early with a clear error before it starts a job.
func (st *State) CheckNewSite(ctx context.Context, s *Site, maxSites, maxAliases int, parents func(string) []string) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return checkNewSiteTx(ctx, tx, s, maxSites, maxAliases, parents)
}

func checkNewSiteTx(ctx context.Context, tx *sql.Tx, s *Site, maxSites, maxAliases int, parents func(string) []string) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sites WHERE user_id = ?`, s.UserID).Scan(&n); err != nil {
		return err
	}
	if n >= maxSites {
		return &LimitError{fmt.Sprintf("paket sınırı: en çok %d site", maxSites)}
	}
	if len(s.Aliases) > maxAliases {
		return &LimitError{fmt.Sprintf("paket sınırı: site başına en çok %d takma ad", maxAliases)}
	}
	return checkDomainsTx(ctx, tx, s.UserID, append([]string{s.Domain}, s.Aliases...), parents)
}

// InsertSite adds a site and its aliases in one transaction, after checking
// the package limits and server-wide uniqueness inside that transaction (so
// two parallel requests cannot both pass the check).
func (st *State) InsertSite(ctx context.Context, s *Site, maxSites, maxAliases int, parents func(string) []string) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkNewSiteTx(ctx, tx, s, maxSites, maxAliases, parents); err != nil {
		return err
	}
	if s.IP == "" {
		s.IP = "*"
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO sites (user_id, domain, ip, status) VALUES (?, ?, ?, ?)`, s.UserID, s.Domain, s.IP, s.Status)
	if err != nil {
		return takenOr(err, s.Domain)
	}
	s.ID, _ = res.LastInsertId()
	for _, a := range s.Aliases {
		if _, err := tx.ExecContext(ctx, `INSERT INTO site_aliases (site_id, domain) VALUES (?, ?)`, s.ID, a); err != nil {
			return takenOr(err, a)
		}
	}
	return tx.Commit()
}

// CheckAlias runs InsertAlias's name checks without writing.
func (st *State) CheckAlias(ctx context.Context, site *Site, alias string, parents func(string) []string) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return checkDomainsTx(ctx, tx, site.UserID, []string{alias}, parents)
}

// InsertAlias adds one alias to a site, with the same checks as InsertSite.
func (st *State) InsertAlias(ctx context.Context, site *Site, alias string, maxAliases int, parents func(string) []string) error {
	tx, err := st.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_aliases WHERE site_id = ?`, site.ID).Scan(&n); err != nil {
		return err
	}
	if n >= maxAliases {
		return &LimitError{fmt.Sprintf("paket sınırı: site başına en çok %d takma ad", maxAliases)}
	}
	if err := checkDomainsTx(ctx, tx, site.UserID, []string{alias}, parents); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO site_aliases (site_id, domain) VALUES (?, ?)`, site.ID, alias); err != nil {
		return takenOr(err, alias)
	}
	return tx.Commit()
}

func (st *State) DeleteAlias(ctx context.Context, siteID int64, alias string) error {
	res, err := st.DB.ExecContext(ctx, `DELETE FROM site_aliases WHERE site_id = ? AND domain = ?`, siteID, alias)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RestoreAlias puts back an alias removed by DeleteAlias (job undo).
func (st *State) RestoreAlias(ctx context.Context, siteID int64, alias string) error {
	_, err := st.DB.ExecContext(ctx, `INSERT INTO site_aliases (site_id, domain) VALUES (?, ?)`, siteID, alias)
	return err
}

func (st *State) SetSiteStatus(ctx context.Context, domain, status string) error {
	_, err := st.DB.ExecContext(ctx, `UPDATE sites SET status = ? WHERE domain = ?`, status, domain)
	return err
}

// DeleteSiteRow removes a site; its aliases go with it.
func (st *State) DeleteSiteRow(ctx context.Context, domain string) error {
	_, err := st.DB.ExecContext(ctx, `DELETE FROM sites WHERE domain = ?`, domain)
	return err
}

func takenOr(err error, d string) error {
	if isUnique(err) {
		return &TakenError{fmt.Sprintf("%s bu sunucuda zaten kullanılıyor", d)}
	}
	return err
}

// displayDomain turns punycode labels back into Unicode ("xn--...").
func displayDomain(d string) string {
	if !strings.Contains(d, "xn--") {
		return d
	}
	if u, err := idna.Lookup.ToUnicode(d); err == nil {
		return u
	}
	return d
}
