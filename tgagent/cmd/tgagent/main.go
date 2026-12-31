// Command tgagent is a general agent over one Telegram user account.
//
//	tgagent login            interactive login in your own terminal
//	tgagent status           show state (no secrets)
//	tgagent logout           log out on Telegram and delete the session
//	tgagent mcp              MCP server on stdio
//	tgagent call TOOL JSON   run one tool and print the JSON result
//	tgagent tools            list the tools
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:]))
}

func usage() int {
	fmt.Fprint(os.Stderr, `tgagent: an agent over one Telegram user account

  tgagent login --account NAME [--qr]   log in (own terminal; needs TG_API_ID and TG_API_HASH)
  tgagent status [--account NAME]       show state (no secrets)
  tgagent logout [--account NAME] [--local]
  tgagent mcp [--account NAME]          MCP server over stdio
  tgagent call [--account NAME] TOOL [JSON]
  tgagent tools                         list tools

Accounts live in TGAGENT_HOME/accounts/NAME (default home ~/.tgagent). --account or
TGAGENT_ACCOUNT picks one; with a single account it is the default.
With NATS_URL set, mcp and call go through the tgagentd daemon (svc.v1.tgagent.call)
instead of connecting to Telegram themselves.
Environment: TGAGENT_HOME, TGAGENT_PROXY (socks5://[user:pass@]host:port), TG_API_ID, TG_API_HASH,
and for daemon mode NATS_URL, NATS_NKEY_SEED(_FILE), NATS_INBOX_PREFIX, TGAGENT_SERVICE_ID,
SERVICE_IDENTITY_ID, SERVICE_SIGNING_KEY, SERVICE_PUBLIC_KEYS.
`)
	return 2
}

func run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return usage()
	}
	var err error
	switch args[0] {
	case "login":
		err = cmdLogin(ctx, args[1:])
	case "status":
		err = cmdStatus(args[1:])
	case "logout":
		err = cmdLogout(ctx, args[1:])
	case "mcp":
		err = cmdMCP(ctx, args[1:])
	case "call":
		return cmdCall(ctx, args[1:])
	case "tools":
		err = cmdTools()
	case "help", "-h", "--help":
		usage()
		return 0
	default:
		return usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tgagent:", err)
		return 1
	}
	return 0
}
