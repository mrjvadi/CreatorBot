package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/agent"
	"github.com/mrjvadi/tgagent/internal/connect"
	"github.com/mrjvadi/tgagent/internal/guard"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/mcpserver"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/toolerr"
	"github.com/mrjvadi/tgagent/internal/vault"
)

func cmdMCP(ctx context.Context, args []string) error {
	acct, _, err := accountArg("mcp", args)
	if err != nil {
		return err
	}
	// stdout belongs to the MCP protocol: everything else goes to stderr.
	return withRunner(ctx, acct, func(ctx context.Context, a runner) error {
		fmt.Fprintln(os.Stderr, "tgagent: mcp server ready on stdio")
		err := mcpserver.New(a, connect.Version).Run(ctx, &mcp.StdioTransport{})
		if ctx.Err() != nil {
			return nil
		}
		return err
	})
}

func cmdCall(ctx context.Context, args []string) int {
	acct, args, err := accountArg("call", args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tgagent:", err)
		return 2
	}
	if len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(os.Stderr, "usage: tgagent call [--account NAME] TOOL ['{\"json\":\"args\"}']")
		return 2
	}
	raw := json.RawMessage(`{}`)
	if len(args) == 2 {
		raw = json.RawMessage(args[1])
	}
	code := 0
	err = withRunner(ctx, acct, func(ctx context.Context, a runner) error {
		out, terr := a.Call(ctx, args[0], raw)
		if terr != nil {
			printJSON(map[string]any{"error": terr})
			code = 1
			return nil
		}
		printJSON(out)
		return nil
	})
	if err != nil {
		printJSON(map[string]any{"error": toolerr.Error{Code: "startup", Message: err.Error()}})
		return 1
	}
	return code
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func cmdTools() error {
	a := agent.New(agent.Config{Guard: guard.New(0), Audit: nil})
	for _, t := range a.Tools() {
		kind := "read "
		if t.Write {
			kind = "WRITE"
		}
		desc := t.Description
		if i := strings.Index(desc, ". "); i > 0 {
			desc = desc[:i+1]
		}
		fmt.Printf("%-22s %s %s\n", t.Name, kind, desc)
	}
	return nil
}

// accountArg parses --account NAME from args and returns the rest.
func accountArg(cmd string, args []string) (string, []string, error) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	acct := fs.String("account", "", "account name (default: TGAGENT_ACCOUNT, or the only account)")
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	return *acct, fs.Args(), nil
}

func cmdStatus(args []string) error {
	acct, _, err := accountArg("status", args)
	if err != nil {
		return err
	}
	s, err := accounts.NewStore()
	if err != nil {
		return err
	}
	st := map[string]any{"home": s.Root.Dir, "proxy_env": os.Getenv("TGAGENT_PROXY") != ""}
	if _, err := os.Stat(s.Root.Dir); err != nil {
		st["accounts"] = []any{}
		st["note"] = "no data directory yet; run `tgagent login --account NAME`"
		printJSON(st)
		return nil
	}
	if err := s.Root.CheckDir(); err != nil {
		return err
	}
	names, err := s.List()
	if err != nil {
		return err
	}
	if acct == "" {
		acct = os.Getenv("TGAGENT_ACCOUNT")
	}
	list := []map[string]any{}
	for _, n := range names {
		if acct != "" && n != acct {
			continue
		}
		h, _ := s.Home(n)
		a := map[string]any{"name": n, "logged_in": vault.Exists(h)}
		if cfg, err := accounts.LoadConfig(h); err == nil {
			a["display"], a["proxy_set"] = cfg.Display, cfg.Proxy != ""
		}
		if vault.Exists(h) {
			if uid, err := vault.ReadOwner(h); err == nil {
				a["user_id"] = uid
			}
			if key, err := vault.LoadKey(h, false); err != nil {
				a["session_readable"] = false
			} else if _, err := vault.NewStore(h, key); err != nil {
				a["session_readable"] = false
			} else {
				a["session_readable"] = true
			}
			a["key_source"] = vault.KeySource()
		}
		if pol, err := policy.Load(h); err != nil {
			a["policy_error"] = err.Error()
		} else {
			allow := []string{"me"}
			if pol.WriteAllow != nil {
				allow = *pol.WriteAllow
			}
			a["write_allow"], a["callers"], a["max_new_recipients_per_day"] = allow, pol.Callers, pol.MaxRecipients()
		}
		if l, err := h.Lock(); errors.Is(err, home.ErrLocked) {
			a["in_use_by_another_process"] = true
		} else if err == nil {
			l.Close()
			a["in_use_by_another_process"] = false
		}
		list = append(list, a)
	}
	st["accounts"] = list
	printJSON(st)
	return nil
}
