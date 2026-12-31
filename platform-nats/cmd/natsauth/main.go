// Command natsauth generates the NATS server's authorization config and each
// role's credentials from the role table in platform-nats.
//
//	natsauth gen -dir ./nats -servers dev1,dev2 [-instances inst_1,inst_2] [-dev]
//
// It prints public keys and file paths only. Seeds stay in the files.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	natsroles "github.com/mrjvadi/platform-nats"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "gen" {
		fmt.Fprintln(os.Stderr, "usage: natsauth gen -dir <out> -servers a,b [-instances i1,i2] [-dev]")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("gen", flag.ExitOnError)
	dir := fs.String("dir", "", "output directory (required)")
	servers := fs.String("servers", "", "comma-separated agent server ids")
	instances := fs.String("instances", "", "comma-separated rented instance ids, one role and signing key each")
	dev := fs.Bool("dev", false, "also create dev-only roles (e2e, shared product template); never in production")
	_ = fs.Parse(os.Args[2:])
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "natsauth: -dir is required")
		os.Exit(2)
	}

	split := func(v string) []string {
		var out []string
		for _, s := range strings.Split(v, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	g, err := natsroles.GenerateInstances(*dir, split(*servers), split(*instances), *dev)
	if err != nil {
		fmt.Fprintln(os.Stderr, "natsauth:", err)
		os.Exit(1)
	}

	names := make([]string, 0, len(g.PublicKeys))
	for n := range g.PublicKeys {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("%-16s %s\n", n, g.PublicKeys[n])
	}
	fmt.Println("new seeds:", strings.Join(g.Created, ", "))
	fmt.Println("server config:", g.ServerConf)
	fmt.Println("auth config:  ", g.AuthConf)
	fmt.Println("env files in: ", *dir+"/env")
	fmt.Println("public key registry:", g.RegistryFile)
}
