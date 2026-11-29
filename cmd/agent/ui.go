package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/janpuc/agent/internal/registry"
	"github.com/janpuc/agent/internal/ui"
)

// uiEntry runs the browser cockpit. Fixtures on loopback are the default and the screenshot
// source, with or without --fixtures. Live mode serves real data behind a peer-authenticated
// Unix socket and only ever starts from an explicit --live.
func uiEntry(args []string) error {
	command := flag.NewFlagSet("agent ui", flag.ContinueOnError)
	fixtures := command.Bool("fixtures", false, "serve the frozen synthetic workspace on loopback (the default)")
	port := command.Int("port", 8791, "loopback port")
	live := command.Bool("live", false, "serve live cockpit data (requires --canonical-host and --trusted-user)")
	socket := command.String("socket", "", "Unix socket path for live mode (default ~/.local/state/agents/ui/cockpit.sock)")
	uiStateDir := command.String("ui-state-dir", "", "UI state directory for audit log (default ~/.local/state/agents/ui)")
	canonicalHost := command.String("canonical-host", "", "public host name as browsers see it, with :port unless it is 443 (e.g. aether.example.ts.net or aether.example.ts.net:9443)")
	trustedUser := command.String("trusted-user", os.Getenv("AGENT_UI_TRUSTED_USER"), "Tailscale user login")
	trustedPeerUID := command.Int("trusted-peer-uid", 0, "trusted Unix peer UID for SO_PEERCRED (default 0: root)")
	stateDir := command.String("state-dir", "", "throwaway home directory for rehearsal (default real home)")
	trustOwnGroup := trustOwnGroupFlag(command)

	command.Usage = func() {
		fmt.Fprintln(command.Output(), "usage: agent ui [--fixtures] [--port 8791]")
		fmt.Fprintln(command.Output(), "       agent ui --live --canonical-host <host:port> --trusted-user <login> [--socket <path>] [--state-dir <dir>] [--ui-state-dir <dir>]")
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
		fmt.Fprintln(command.Output(), "usage: agent ui --live --canonical-host <host:port> --trusted-user <login>")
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
			UIStateDir:     *uiStateDir,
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

// trustOwnGroupFlag declares the private-group trust decision. Live state refuses
// group-writable ancestors by default. A home made under a user-private-group umask has 0775
// directories such as ~/.local, and only the operator can know nobody else is in that group.
func trustOwnGroupFlag(flags *flag.FlagSet) *bool {
	return flags.Bool("trust-own-group", false,
		"accept state-directory ancestors writable by your own primary group (only when that group is private to you)")
}
