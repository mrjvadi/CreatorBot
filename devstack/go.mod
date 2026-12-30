module github.com/mrjvadi/devstack

go 1.24.0

replace (
	github.com/mrjvadi/platform-contracts => ../platform-contracts
	github.com/mrjvadi/platform-sdk-go => ../platform-sdk-go
)

require (
	github.com/jackc/pgx/v5 v5.7.2
	github.com/mrjvadi/platform-contracts v0.0.0
	github.com/mrjvadi/platform-sdk-go v0.0.0
)

require golang.org/x/net v0.38.0

require (
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/klauspost/compress v1.17.2 // indirect
	github.com/mrjvadi/products/kit v0.0.0
	github.com/nats-io/nats.go v1.37.0
	github.com/nats-io/nkeys v0.4.7 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	golang.org/x/crypto v0.36.0 // indirect
	golang.org/x/sys v0.33.0 // indirect
	golang.org/x/text v0.29.0 // indirect
)

replace github.com/mrjvadi/products/kit => ../products/kit
