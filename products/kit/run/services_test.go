package run

import (
	"context"
	"io"
	"log/slog"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestRedisIsRequiredWhenAskedFor(t *testing.T) {
	_, err := OpenRedis(context.Background(), productv1.Instance{}, "x:")
	if Code(err) != productv1.ExitConfigInvalid {
		t.Fatalf("code %d from %v", Code(err), err)
	}
}

func TestTheBusIsRequiredOnlyWhenAskedFor(t *testing.T) {
	if _, err := RequireNATS(productv1.Instance{}, "p", quiet); Code(err) != productv1.ExitConfigInvalid {
		t.Fatalf("code %d from %v", Code(err), err)
	}
	conn, closeFn := OptionalNATS(productv1.Instance{}, "p", quiet)
	if conn != nil {
		t.Fatal("no URL, no connection")
	}
	closeFn()
}

func TestAnUnreachableOptionalBusIsNotAnError(t *testing.T) {
	// Port 1 refuses at once; the product must go on without the bus.
	conn, closeFn := OptionalNATS(productv1.Instance{NATSURL: "nats://127.0.0.1:1"}, "p", quiet)
	defer closeFn()
	if conn != nil {
		t.Fatal("connected to nothing?")
	}
}
