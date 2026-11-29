package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/ui"
)

// uiEntry runs the browser preview. Fixtures on loopback are the default and the screenshot
// source, with or without --fixtures. Live mode serves real data behind a peer-authenticated
// Unix socket and only ever starts from an explicit --live.
func uiEntry(args []string) error {
	// Subcommands that don't start a server.
	if len(args) > 1 {
		switch args[1] {
		case "pair":
			return uiPair(args[2:])
		case "revoke":
			return uiRevoke(args[2:])
		case "devices":
			return uiDevices(args[2:])
		}
	}
	command := flag.NewFlagSet("agent ui", flag.ContinueOnError)
	fixtures := command.Bool("fixtures", false, "serve the frozen synthetic workspace on loopback (the default)")
	port := command.Int("port", 8791, "loopback port")
	live := command.Bool("live", false, "serve live cockpit data (requires --canonical-host and --trusted-user)")
	socket := command.String("socket", "", "Unix socket path for live mode (default ~/.local/state/agents/ui/cockpit.sock)")
	canonicalHost := command.String("canonical-host", "", "public host name as browsers see it, with :port unless it is 443 (e.g. aether.example.ts.net or aether.example.ts.net:9443)")
	trustedUser := command.String("trusted-user", os.Getenv("AGENT_UI_TRUSTED_USER"), "Tailscale user login email")
	trustedPeerUID := command.Int("trusted-peer-uid", 0, "trusted Unix peer UID for SO_PEERCRED (default 0: root)")
	stateDir := command.String("state-dir", "", "throwaway state directory for rehearsal (default real home)")
	trustOwnGroup := trustOwnGroupFlag(command)

	command.Usage = func() {
		fmt.Fprintln(command.Output(), "usage: agent ui [--fixtures] [--port 8791]")
		fmt.Fprintln(command.Output(), "       agent ui --live --canonical-host <host:port> --trusted-user <email> [--socket <path>] [--state-dir <dir>]")
		fmt.Fprintln(command.Output(), "To build the embedded web assets:", ui.BuildHint)
	}
	if err := command.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if command.NArg() != 0 {
		fmt.Fprintln(command.Output(), "usage: agent ui [--fixtures] [--port 8791]")
		fmt.Fprintln(command.Output(), "usage: agent ui --live --canonical-host <host:port> --trusted-user <email>")
		return fmt.Errorf("unexpected arguments: %v", command.Args())
	}
	if *live && *fixtures {
		return fmt.Errorf("--live and --fixtures are exclusive")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *live {
		ui.SetTrustOwnGroup(*trustOwnGroup)
		if *canonicalHost == "" || *trustedUser == "" {
			return fmt.Errorf("--live requires --canonical-host and --trusted-user (or AGENT_UI_TRUSTED_USER)")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		if *stateDir != "" {
			home = *stateDir
		}
		reg, err := registry.Load(home)
		if err != nil {
			return fmt.Errorf("loading registry: %w", err)
		}
		host, err := registry.HostName()
		if err != nil {
			return fmt.Errorf("host name: %w", err)
		}
		root, err := reg.Root(home, host)
		if err != nil {
			return fmt.Errorf("root path: %w", err)
		}
		return ui.ServeLive(ctx, ui.LiveConfig{
			CanonicalHost:  *canonicalHost,
			TrustedUser:    *trustedUser,
			SocketPath:     *socket,
			Home:           home,
			Registry:       reg,
			Name:           host,
			Root:           root,
			TrustedPeerUID: *trustedPeerUID,
		})
	}

	if *port < 1 || *port > 65535 {
		return fmt.Errorf("port %d is outside 1-65535", *port)
	}
	return ui.Serve(ctx, ui.Config{Port: *port})
}

func uiPair(args []string) error {
	label := ""
	flags := flag.NewFlagSet("agent ui pair", flag.ContinueOnError)
	flags.StringVar(&label, "label", "", "device label")
	trust := trustOwnGroupFlag(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	ui.SetTrustOwnGroup(*trust)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	code, expires, err := ui.CreatePairingCode(home, label, time.Now)
	ui.AuditCLI(home, "pair_code", "", err == nil)
	if err != nil {
		return err
	}
	return emit(pairing{Code: code, Expires: expires.UTC().Format(time.RFC3339)}, func() {
		fmt.Printf("Pairing code: %s\n", code)
		fmt.Printf("Expires at:   %s (10m, single use)\n", expires.Local().Format("2006-01-02 15:04:05 MST"))
	})
}

func uiRevoke(args []string) error {
	flags := flag.NewFlagSet("agent ui revoke", flag.ContinueOnError)
	trust := trustOwnGroupFlag(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("Usage: agent ui revoke [--trust-own-group] <id|all>")
	}
	ui.SetTrustOwnGroup(*trust)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	count, err := ui.RevokeDevice(home, flags.Arg(0), time.Now)
	ui.AuditCLI(home, "revoke", flags.Arg(0), err == nil)
	if err != nil {
		return err
	}
	return emit(revoked{Revoked: count}, func() { fmt.Printf("Revoked %d device(s)\n", count) })
}

func uiDevices(args []string) error {
	flags := flag.NewFlagSet("agent ui devices", flag.ContinueOnError)
	trust := trustOwnGroupFlag(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	ui.SetTrustOwnGroup(*trust)
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	devices, err := ui.ListDevices(home)
	if err != nil {
		return err
	}
	// The JSON form names the fields it shows, so a token hash can never reach it.
	shown := deviceList{Devices: []device{}}
	for _, d := range devices {
		shown.Devices = append(shown.Devices, device{ID: d.ID, Label: d.Label, Created: d.CreatedAt, Expires: d.ExpiresAt})
	}
	return emit(shown, func() {
		if len(devices) == 0 {
			fmt.Println("No paired devices")
			return
		}
		for _, d := range devices {
			fmt.Printf("%s  %s  created=%s\n", d.ID, d.Label, d.CreatedAt)
		}
	})
}

// pairing is a new single use pairing code and when it expires.
type pairing struct {
	Code    string `json:"code"`
	Expires string `json:"expires"`
}

type revoked struct {
	Revoked int `json:"revoked"`
}

type deviceList struct {
	Devices []device `json:"devices"`
}

type device struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Created string `json:"created"`
	Expires string `json:"expires"`
}

// trustOwnGroupFlag declares the private-group trust decision. Live state refuses
// group-writable ancestors by default. A home made under a user-private-group umask has 0775
// directories such as ~/.local, and only the operator can know nobody else is in that group.
func trustOwnGroupFlag(flags *flag.FlagSet) *bool {
	return flags.Bool("trust-own-group", false,
		"accept state-directory ancestors writable by your own primary group (only when that group is private to you)")
}
