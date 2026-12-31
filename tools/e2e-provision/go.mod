module github.com/mrjvadi/creatorbot/tools/e2e-provision

go 1.25.0

require github.com/mrjvadi/creatorbot/shared v0.0.0

require (
	github.com/jinzhu/inflection v1.0.0 // indirect
	github.com/jinzhu/now v1.1.5 // indirect
	github.com/klauspost/compress v1.19.1 // indirect
	github.com/mrjvadi/platform-contracts v0.0.0 // indirect
	github.com/mrjvadi/platform-sdk-go v0.0.0 // indirect
	github.com/nats-io/nats.go v1.37.0 // indirect
	github.com/nats-io/nkeys v0.4.7 // indirect
	github.com/nats-io/nuid v1.0.1 // indirect
	golang.org/x/crypto v0.54.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.40.0 // indirect
	gorm.io/gorm v1.25.10 // indirect
)

replace github.com/mrjvadi/creatorbot/shared => ../../shared

replace github.com/mrjvadi/platform-contracts => ../../platform-contracts

replace github.com/mrjvadi/platform-sdk-go => ../../platform-sdk-go
