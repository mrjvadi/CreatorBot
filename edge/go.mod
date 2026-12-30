module github.com/mrjvadi/edge

go 1.24.0

require (
	golang.org/x/crypto v0.37.0
	golang.org/x/time v0.7.0
	github.com/caddyserver/certmagic v0.24.0
	github.com/libdns/cloudflare v0.2.2
	github.com/mrjvadi/platform-contracts v0.0.0
	github.com/mrjvadi/platform-sdk-go v0.0.0-00010101000000-000000000000
	go.uber.org/zap v1.27.0
	golang.zx2c4.com/wireguard v0.0.0-20261024220952-b3bc704ef0ee
)

require (
	github.com/caddyserver/zerossl v0.1.3 // indirect
	github.com/google/btree v1.1.2 // indirect
	github.com/klauspost/compress v1.17.2 // indirect
	github.com/klauspost/cpuid/v2 v2.2.10 // indirect
	github.com/libdns/libdns v1.1.0 // indirect
	github.com/mholt/acmez/v3 v3.1.2 // indirect
	github.com/miekg/dns v1.1.63 // indirect
	github.com/nats-io/nats.go v1.37.0 // indirect
	github.com/nats-io/nkeys v0.4.7 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/zeebo/blake3 v0.2.4 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	go.uber.org/zap/exp v0.3.0 // indirect
	golang.org/x/mod v0.24.0 // indirect
	golang.org/x/net v0.39.0 // indirect
	golang.org/x/sync v0.13.0 // indirect
	golang.org/x/sys v0.33.0 // indirect
	golang.org/x/text v0.24.0 // indirect
	golang.org/x/tools v0.31.0 // indirect
	golang.zx2c4.com/wintun v0.0.0-20230126152724-0fa3db229ce2 // indirect
	gvisor.dev/gvisor v0.0.0-20250503011706-39ed1f5ac29c // indirect
)

replace (
	github.com/mrjvadi/platform-contracts => ../platform-contracts
	github.com/mrjvadi/platform-sdk-go => ../platform-sdk-go
)
