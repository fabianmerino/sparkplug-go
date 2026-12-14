package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/fabianmerino/sparkplug-go/core/config"
	"github.com/fabianmerino/sparkplug-go/host/adapters/secondary/consolestore"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	hostconfig "github.com/fabianmerino/sparkplug-go/host/config"
	"golang.org/x/term"
)

const userUsage = `Manage web console users (the host must be stopped: the database is locked while it runs).

  sparkplug-host user list
  sparkplug-host user add <username> [--role viewer|operator|admin] [--password-stdin]
  sparkplug-host user passwd <username> [--password-stdin]
  sparkplug-host user role <username> <viewer|operator|admin>
  sparkplug-host user enable|disable <username>
  sparkplug-host user delete <username>

Without --password-stdin the password is asked twice on the terminal.`

// openUserService opens the console database configured for this host.
func openUserService() (*auth.Service, audit.Store, func(), error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, nil, nil, err
	}
	hc, err := hostconfig.Load(cfg)
	if err != nil {
		return nil, nil, nil, err
	}
	if cfg.Storage.Type == "memory" {
		return nil, nil, nil, errors.New("storage.type is memory: users only exist while the host runs; use auth.admin_password")
	}
	store, err := consolestore.Open(hc.Console.Path, hc.Console.AuditMaxLen)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%w (is sparkplug-host running? stop it or use the web console)", err)
	}
	return auth.NewService(store, auth.Options{}), store, func() { _ = store.Close() }, nil
}

func readPassword(in io.Reader, out io.Writer, fromStdin bool) (string, error) {
	if fromStdin {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", errors.New("no terminal: pass the password with --password-stdin")
	}
	fmt.Fprint(out, "Password: ")
	p1, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(out)
	if err != nil {
		return "", err
	}
	fmt.Fprint(out, "Repeat password: ")
	p2, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(out)
	if err != nil {
		return "", err
	}
	if string(p1) != string(p2) {
		return "", errors.New("passwords do not match")
	}
	return string(p1), nil
}

func runUserCommand(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, userUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	fset := flag.NewFlagSet("user "+sub, flag.ContinueOnError)
	fset.SetOutput(out)
	role := fset.String("role", "viewer", "role of the new user")
	pwStdin := fset.Bool("password-stdin", false, "read the password from the first line of stdin")
	// Accept flags before or after the positional arguments.
	var positional []string
	for len(rest) > 0 {
		if err := fset.Parse(rest); err != nil {
			return err
		}
		rest = fset.Args()
		if len(rest) > 0 {
			positional = append(positional, rest[0])
			rest = rest[1:]
		}
	}
	need := func(n int) error {
		if len(positional) != n {
			return fmt.Errorf("user %s: wrong number of arguments\n\n%s", sub, userUsage)
		}
		return nil
	}

	svc, auditStore, closeFn, err := openUserService()
	if err != nil {
		return err
	}
	defer closeFn()
	record := func(action, target string, err error) {
		e := &audit.Entry{Username: "cli", Source: "cli", Action: action, Target: target, Success: err == nil}
		if err != nil {
			e.Error = err.Error()
		}
		_ = auditStore.Append(e)
	}

	switch sub {
	case "list", "ls":
		users, err := svc.ListUsers()
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "USERNAME\tROLE\tSTATUS\tCREATED")
		for _, u := range users {
			status := "enabled"
			if u.Disabled {
				status = "disabled"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", u.Username, u.Role, status, u.CreatedAt.Format("2006-01-02 15:04"))
		}
		return tw.Flush()
	case "add", "create":
		if err := need(1); err != nil {
			return err
		}
		r, err := auth.ParseRole(*role)
		if err != nil {
			return err
		}
		pw, err := readPassword(in, out, *pwStdin)
		if err != nil {
			return err
		}
		_, err = svc.CreateUser(positional[0], pw, r)
		record(audit.ActionUserCreate, positional[0], err)
		if err == nil {
			fmt.Fprintf(out, "user %s created with role %s\n", positional[0], r)
		}
		return err
	case "passwd", "password":
		if err := need(1); err != nil {
			return err
		}
		pw, err := readPassword(in, out, *pwStdin)
		if err != nil {
			return err
		}
		_, err = svc.UpdateUser(positional[0], auth.UserUpdate{Password: &pw})
		record(audit.ActionUserUpdate, positional[0], err)
		if err == nil {
			fmt.Fprintf(out, "password of %s changed; its sessions were closed\n", positional[0])
		}
		return err
	case "role":
		if err := need(2); err != nil {
			return err
		}
		r, err := auth.ParseRole(positional[1])
		if err != nil {
			return err
		}
		_, err = svc.UpdateUser(positional[0], auth.UserUpdate{Role: &r})
		record(audit.ActionUserUpdate, positional[0], err)
		if err == nil {
			fmt.Fprintf(out, "%s is now %s\n", positional[0], r)
		}
		return err
	case "enable", "disable":
		if err := need(1); err != nil {
			return err
		}
		disabled := sub == "disable"
		_, err := svc.UpdateUser(positional[0], auth.UserUpdate{Disabled: &disabled})
		record(audit.ActionUserUpdate, positional[0], err)
		if err == nil {
			fmt.Fprintf(out, "%s %sd\n", positional[0], sub)
		}
		return err
	case "delete", "rm":
		if err := need(1); err != nil {
			return err
		}
		err := svc.DeleteUser(positional[0])
		record(audit.ActionUserDelete, positional[0], err)
		if err == nil {
			fmt.Fprintf(out, "user %s deleted\n", positional[0])
		}
		return err
	default:
		return fmt.Errorf("unknown user command %q\n\n%s", sub, userUsage)
	}
}
