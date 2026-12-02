// hoskia is the root command line tool. It talks to the same agent socket as
// the web UI and can do everything the UI can, plus first-time setup.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/kentajansltd/hoskiacp/internal/agent/client"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
	"github.com/kentajansltd/hoskiacp/internal/config"
	"github.com/kentajansltd/hoskiacp/internal/store"
)

const usage = `Kullanım: hoskia [--socket YOL] [--json] <komut> [argümanlar]

Komutlar:
  ping
  admin create   --name AD --email E [--password-stdin]
  user list
  user create    --name AD --email E [--package P] [--password-stdin]
  user delete    AD
  user password  AD [--password-stdin]
  user package   AD PAKET
  site list      [--user AD]
  site create    --user AD --domain ALAN [--alias a.com,b.com] [--no-www]
  site delete    ALAN
  site alias add    ALAN TAKMA_AD
  site alias remove ALAN TAKMA_AD
  package list
  package create --name AD [--sites N --aliases N --dbs N --disk-mb N --php-children N --shell nologin|bash|sh]
  package update --name AD [aynı bayraklar; verilmeyenler mevcut değeri korur]
  package delete AD
  job list [--limit N]
  job get ID
  audit [--limit N]
  raw OP [JSON]   (otomasyon için doğrudan ajan çağrısı)
`

var (
	cli     *client.Client
	jsonOut bool
)

func main() {
	global := flag.NewFlagSet("hoskia", flag.ExitOnError)
	socket := global.String("socket", "", "agent socket (default from config)")
	global.BoolVar(&jsonOut, "json", false, "print raw JSON")
	global.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	global.Parse(os.Args[1:])

	cfg, err := config.Load(config.DefaultPath)
	if err != nil {
		die(err)
	}
	if *socket != "" {
		cfg.AgentSocket = *socket
	}
	cli = client.New(cfg.AgentSocket)

	args := global.Args()
	if len(args) == 0 {
		global.Usage()
		os.Exit(2)
	}
	if err := dispatch(args); err != nil {
		die(err)
	}
}

func die(err error) {
	var pe *proto.Error
	if errors.As(err, &pe) {
		fmt.Fprintf(os.Stderr, "hata (%s): %s\n", pe.Code, pe.Message)
	} else {
		fmt.Fprintf(os.Stderr, "hata: %v\n", err)
	}
	os.Exit(1)
}

func call(op string, args any, out any) (int64, error) {
	return cli.Call(context.Background(), proto.Request{Op: op, Args: client.Args(args)}, out)
}

func dispatch(args []string) error {
	cmd := args[0]
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	switch cmd {
	case "ping":
		var out map[string]any
		if _, err := call("system.ping", nil, &out); err != nil {
			return err
		}
		return printOut(out, func() { fmt.Println("ajan çalışıyor") })
	case "admin":
		if sub == "create" {
			return adminCreate(args[2:])
		}
	case "user":
		switch sub {
		case "list":
			return userList()
		case "create":
			return userCreate(args[2:])
		case "delete":
			return needN(args, 3, func() error { return jobCall("user.delete", map[string]string{"name": args[2]}) })
		case "password":
			return userPassword(args[2:])
		case "package":
			return needN(args, 4, func() error {
				return jobCall("user.set_package", map[string]string{"name": args[2], "package": args[3]})
			})
		}
	case "site":
		switch sub {
		case "list":
			return siteList(args[2:])
		case "create":
			return siteCreate(args[2:])
		case "delete":
			return needN(args, 3, func() error { return jobCall("site.delete", map[string]string{"domain": args[2]}) })
		case "alias":
			return needN(args, 5, func() error {
				switch args[2] {
				case "add":
					return jobCall("site.alias_add", map[string]string{"domain": args[3], "alias": args[4]})
				case "remove":
					return jobCall("site.alias_remove", map[string]string{"domain": args[3], "alias": args[4]})
				}
				fmt.Fprint(os.Stderr, usage)
				os.Exit(2)
				return nil
			})
		}
	case "package":
		switch sub {
		case "list":
			return packageList()
		case "create", "update":
			return packageSave(sub, args[2:])
		case "delete":
			return needN(args, 3, func() error { return jobCall("package.delete", map[string]string{"name": args[2]}) })
		}
	case "job":
		switch sub {
		case "list":
			return jobList(args[2:])
		case "get":
			return needN(args, 3, func() error { return jobGet(args[2]) })
		}
	case "audit":
		return auditList(args[1:])
	case "raw":
		return needN(args, 2, func() error {
			raw := json.RawMessage("{}")
			if len(args) > 2 {
				raw = json.RawMessage(args[2])
			}
			resp, err := cli.Do(context.Background(), proto.Request{Op: args[1], Args: raw})
			if err != nil {
				return err
			}
			b, _ := json.MarshalIndent(resp, "", "  ")
			fmt.Println(string(b))
			if !resp.OK {
				os.Exit(1)
			}
			return nil
		})
	}
	fmt.Fprint(os.Stderr, usage)
	os.Exit(2)
	return nil
}

func needN(args []string, n int, f func() error) error {
	if len(args) < n {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	return f()
}

func printOut(v any, human func()) error {
	if jsonOut {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	human()
	return nil
}

func jobCall(op string, args any) error {
	var out json.RawMessage
	jobID, err := call(op, args, &out)
	if err != nil {
		if jobID != 0 {
			fmt.Fprintf(os.Stderr, "ayrıntı: hoskia job get %d\n", jobID)
		}
		return err
	}
	return printOut(out, func() {
		if jobID != 0 {
			fmt.Printf("tamam (iş #%d)\n", jobID)
		} else {
			fmt.Println("tamam")
		}
	})
}

func readPassword(fromStdin bool, prompt string) (string, error) {
	if fromStdin {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("şifre için terminal yok; --password-stdin kullanın")
	}
	fmt.Fprint(os.Stderr, prompt)
	a, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Tekrar: ")
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("şifreler eşleşmiyor")
	}
	return string(a), nil
}

func adminCreate(args []string) error {
	fs := flag.NewFlagSet("admin create", flag.ExitOnError)
	name := fs.String("name", "admin", "admin name")
	email := fs.String("email", "", "e-mail")
	stdin := fs.Bool("password-stdin", false, "read password from stdin")
	fs.Parse(args)
	pw, err := readPassword(*stdin, "Yönetici şifresi: ")
	if err != nil {
		return err
	}
	return jobCall("admin.create", map[string]string{"name": *name, "email": *email, "password": pw})
}

func userCreate(args []string) error {
	fs := flag.NewFlagSet("user create", flag.ExitOnError)
	name := fs.String("name", "", "user name")
	email := fs.String("email", "", "e-mail")
	pkg := fs.String("package", "default", "package")
	stdin := fs.Bool("password-stdin", false, "read password from stdin")
	fs.Parse(args)
	pw, err := readPassword(*stdin, "Panel şifresi: ")
	if err != nil {
		return err
	}
	return jobCall("user.create", map[string]string{"name": *name, "email": *email, "package": *pkg, "password": pw})
}

func userPassword(args []string) error {
	if len(args) < 1 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	fs := flag.NewFlagSet("user password", flag.ExitOnError)
	stdin := fs.Bool("password-stdin", false, "read password from stdin")
	fs.Parse(args[1:])
	pw, err := readPassword(*stdin, "Yeni panel şifresi: ")
	if err != nil {
		return err
	}
	return jobCall("user.set_password", map[string]string{"name": args[0], "password": pw})
}

func userList() error {
	var users []store.User
	if _, err := call("user.list", nil, &users); err != nil {
		return err
	}
	return printOut(users, func() {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "AD\tROL\tPAKET\tUID\tDURUM\tE-POSTA")
		for _, u := range users {
			uid := "-"
			if u.LinuxUID != nil {
				uid = fmt.Sprint(*u.LinuxUID)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", u.Name, u.Role, dash(u.PackageName), uid, u.Status, u.Email)
		}
		tw.Flush()
	})
}

func siteList(args []string) error {
	fs := flag.NewFlagSet("site list", flag.ExitOnError)
	user := fs.String("user", "", "only this user's sites")
	fs.Parse(args)
	var sites []store.Site
	if _, err := call("site.list", map[string]string{"user": *user}, &sites); err != nil {
		return err
	}
	return printOut(sites, func() {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ALAN ADI\tKULLANICI\tDURUM\tTAKMA ADLAR")
		for _, s := range sites {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Domain, s.User, s.Status, dash(strings.Join(s.Aliases, ", ")))
		}
		tw.Flush()
	})
}

func siteCreate(args []string) error {
	fs := flag.NewFlagSet("site create", flag.ExitOnError)
	user := fs.String("user", "", "owner")
	domain := fs.String("domain", "", "domain")
	aliases := fs.String("alias", "", "comma separated aliases")
	noWWW := fs.Bool("no-www", false, "do not add www.<domain>")
	fs.Parse(args)
	var list []string
	for _, a := range strings.Split(*aliases, ",") {
		if a = strings.TrimSpace(a); a != "" {
			list = append(list, a)
		}
	}
	return jobCall("site.create", map[string]any{"user": *user, "domain": *domain, "aliases": list, "no_www": *noWWW})
}

func packageList() error {
	var pk []store.Package
	if _, err := call("package.list", nil, &pk); err != nil {
		return err
	}
	return printOut(pk, func() {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "AD\tSİTE\tTAKMA AD\tVT\tDİSK MB\tPHP ALT SÜREÇ\tKABUK\tKULLANICI")
		for _, p := range pk {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%s\t%d\n", p.Name, p.MaxSites, p.MaxAliases, p.MaxDBs, p.DiskMB, p.PHPMaxChildren, p.Shell, p.UserCount)
		}
		tw.Flush()
	})
}

func packageSave(mode string, args []string) error {
	fs := flag.NewFlagSet("package "+mode, flag.ExitOnError)
	name := fs.String("name", "", "package name")
	sites := fs.Int("sites", -1, "max sites")
	aliases := fs.Int("aliases", -1, "max aliases")
	dbs := fs.Int("dbs", -1, "max databases")
	disk := fs.Int("disk-mb", -1, "disk quota MB")
	children := fs.Int("php-children", -1, "PHP-FPM max children")
	shell := fs.String("shell", "", "nologin|bash|sh")
	fs.Parse(args)

	p := store.Package{Name: *name, MaxSites: 1, MaxAliases: 5, MaxDBs: 1, DiskMB: 1024, PHPMaxChildren: 5, Shell: "nologin"}
	if mode == "update" {
		if _, err := call("package.get", map[string]string{"name": *name}, &p); err != nil {
			return err
		}
	}
	set := func(dst *int, v int) {
		if v >= 0 {
			*dst = v
		}
	}
	set(&p.MaxSites, *sites)
	set(&p.MaxAliases, *aliases)
	set(&p.MaxDBs, *dbs)
	set(&p.DiskMB, *disk)
	set(&p.PHPMaxChildren, *children)
	if *shell != "" {
		p.Shell = *shell
	}
	return jobCall("package."+mode, map[string]any{
		"name": p.Name, "max_sites": p.MaxSites, "max_aliases": p.MaxAliases, "max_dbs": p.MaxDBs,
		"disk_mb": p.DiskMB, "php_max_children": p.PHPMaxChildren, "shell": p.Shell,
	})
}

func jobList(args []string) error {
	fs := flag.NewFlagSet("job list", flag.ExitOnError)
	limit := fs.Int("limit", 30, "rows")
	fs.Parse(args)
	var jobs []store.Job
	if _, err := call("job.list", map[string]int{"limit": *limit}, &jobs); err != nil {
		return err
	}
	return printOut(jobs, func() {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tTÜR\tHEDEF\tAKTÖR\tDURUM\tBAŞLANGIÇ\tHATA")
		for _, j := range jobs {
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", j.ID, j.Kind, j.Target, j.Actor, j.Status, j.StartedAt, j.Error)
		}
		tw.Flush()
	})
}

func jobGet(id string) error {
	var n int64
	if _, err := fmt.Sscan(id, &n); err != nil {
		return fmt.Errorf("geçersiz iş numarası %q", id)
	}
	var j store.Job
	if _, err := call("job.get", map[string]int64{"id": n}, &j); err != nil {
		return err
	}
	return printOut(j, func() {
		fmt.Printf("İş #%d  %s  %s  (%s)\n", j.ID, j.Kind, j.Target, j.Status)
		if j.Error != "" {
			fmt.Printf("Hata: %s\n", j.Error)
		}
		for _, s := range j.Steps {
			line := fmt.Sprintf("  %2d. %-40s %s", s.Seq+1, s.Name, s.Status)
			if s.Error != "" {
				line += "  " + s.Error
			}
			fmt.Println(line)
		}
	})
}

func auditList(args []string) error {
	fs := flag.NewFlagSet("audit", flag.ExitOnError)
	limit := fs.Int("limit", 50, "rows")
	fs.Parse(args)
	var entries []store.AuditEntry
	if _, err := call("audit.list", map[string]int{"limit": *limit}, &entries); err != nil {
		return err
	}
	return printOut(entries, func() {
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ZAMAN\tAKTÖR\tİŞLEM\tHEDEF\tSONUÇ\tIP")
		for _, e := range entries {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", e.At, e.Actor, e.Action, e.Target, e.Result, dash(e.IP))
		}
		tw.Flush()
	})
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
