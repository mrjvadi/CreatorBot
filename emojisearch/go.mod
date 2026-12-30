module github.com/mrjvadi/emojisearch

go 1.24.0

require (
	github.com/mrjvadi/platform-contracts v0.0.0
	github.com/mrjvadi/platform-sdk-go v0.0.0
	github.com/nats-io/nats-server/v2 v2.10.22
)

require (
	github.com/klauspost/compress v1.17.11 // indirect
	github.com/minio/highwayhash v1.0.3 // indirect
	github.com/nats-io/jwt/v2 v2.5.8 // indirect
	github.com/nats-io/nats.go v1.37.0 // indirect
	github.com/nats-io/nkeys v0.4.7 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	golang.org/x/crypto v0.31.0 // indirect
	golang.org/x/sys v0.33.0 // indirect
	golang.org/x/time v0.7.0 // indirect
)

replace (
	github.com/mrjvadi/platform-contracts => ../platform-contracts
	github.com/mrjvadi/platform-sdk-go => ../platform-sdk-go
)
