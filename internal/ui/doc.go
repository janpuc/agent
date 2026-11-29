// Package ui serves the cockpit browser app. Fixture mode serves a frozen synthetic workspace
// on loopback. Live mode serves this host's data behind a Unix socket that accepts only root or
// the configured peer uid, which is tailscaled running Tailscale Serve.
//
// # Access model
//
// A live request passes three checks: the Tailscale Serve identity headers must name the one
// trusted user, a mutation must carry the exact origin and action header, and every API route
// except pairing needs a paired device cookie. Pairing a device with a single-use code from
// agent ui pair grants it host-wide read access: every project registered on this host, with
// its chat, tasks, notes, attention, Today and usage. Projects of other hosts are never served.
//
// Devices have no per-project scopes. There is one user and every device is theirs, so a
// device sees what that user sees here. Per-device project grants are deferred until devices
// need different access. Revoking a device, or all of them, is the only way to narrow access.
//
// State lives in ~/.local/state/agents/ui, owner-only and reached by descriptor. Ancestors
// writable by group are refused unless agent ui is given --trust-own-group, which states that
// the user's primary group is private.
package ui
