// Package agentclient is creator's provisioner, over NATS.
//
// It implements purchase.Provisioner against agent/v1. Like payclient it is a
// translation layer and nothing more: creator's plain strings become the
// contract's request shapes, and the agent's observed words become
// instance.Observed. It keeps no state — the agent is the source of truth
// about what runs, and a client-side cache of that would be a second truth.
//
// Every command is addressed to one server (svc.v1.agent.<server>.*), so a
// request cannot land on a machine that was not chosen for it, and every
// command carries a key the agent deduplicates on. That is what makes
// re-sending after a crash safe (CB-03, agent/v1).
package agentclient

import (
	"context"
	"encoding/json"
	"fmt"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
)

// Client talks to the agents.
type Client struct {
	conn   *natsx.Conn
	caller agentv1.Caller
}

// New builds a client. The service key is required, for the same reason as
// in payclient: without it every NATS client could start containers.
func New(conn *natsx.Conn, serviceID, serviceKey string) (*Client, error) {
	caller := agentv1.Caller{ServiceID: serviceID, ServiceKey: serviceKey}
	if err := caller.Validate(); err != nil {
		return nil, fmt.Errorf("agentclient: %w", err)
	}
	if conn == nil {
		return nil, fmt.Errorf("agentclient: a connection is required")
	}
	return &Client{conn: conn, caller: caller}, nil
}

var _ purchase.Provisioner = (*Client)(nil)

// Provision asks the chosen server for an instance.
func (c *Client) Provision(ctx context.Context, key string, req purchase.ProvisionRequest) error {
	wire := agentv1.ProvisionRequest{
		Caller:        c.caller,
		Key:           key,
		Instance:      req.InstanceID,
		Server:        req.ServerID,
		ArtifactRef:   req.ArtifactRef,
		Owner:         req.Owner,
		Product:       req.Product,
		Version:       req.Version,
		Subscription:  req.Subscription,
		Settings:      req.Settings,
		Free:          req.Free,
		PlatformSlots: req.PlatformSlots,
		Title:         req.Title,
		MemoryMB:      req.MemoryMB,
		PublicURL:     req.PublicURL,
		Egress:        req.Egress,
	}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: provision: %w", err)
	}
	_, err := natsx.Request[agentv1.ProvisionRequest, agentv1.ProvisionReply](
		ctx, c.conn, agentv1.Subject(req.ServerID, agentv1.CmdProvision), wire)
	if err != nil {
		return fmt.Errorf("agentclient: provision %s on %s: %w", req.InstanceID, req.ServerID, err)
	}
	return nil
}

// Teardown asks a server to remove an instance.
func (c *Client) Teardown(ctx context.Context, key, serverID, instanceID string) error {
	if serverID == "" {
		return fmt.Errorf("agentclient: teardown %s: no server is known for it", instanceID)
	}
	wire := agentv1.TeardownRequest{Caller: c.caller, Key: key, Instance: instanceID}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: teardown: %w", err)
	}
	_, err := natsx.Request[agentv1.TeardownRequest, agentv1.TeardownReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdTeardown), wire)
	if err != nil {
		return fmt.Errorf("agentclient: teardown %s on %s: %w", instanceID, serverID, err)
	}
	return nil
}

// Reconfigure tells a server an instance's public URL changed; the agent
// restarts the container with the new PRODUCT_PUBLIC_URL. The key is the
// caller's: one key per change, so a retry restarts nothing twice. An empty
// publicURL removes the setting.
func (c *Client) Reconfigure(ctx context.Context, key, serverID, instanceID, publicURL string) error {
	if serverID == "" {
		return fmt.Errorf("agentclient: reconfigure %s: no server is known for it", instanceID)
	}
	wire := agentv1.ReconfigureRequest{Caller: c.caller, Key: key, Instance: instanceID, PublicURL: publicURL}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: reconfigure: %w", err)
	}
	_, err := natsx.Request[agentv1.ReconfigureRequest, agentv1.ReconfigureReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdReconfigure), wire)
	if err != nil {
		return fmt.Errorf("agentclient: reconfigure %s on %s: %w", instanceID, serverID, err)
	}
	return nil
}

// Status asks a server what an instance is doing.
//
// A server that is not answering is an error, not "unknown": the saga treats
// unknown as "send the request again", and a request re-sent into a silent
// server is not what anyone wants. An agent that answers not_found is
// unknown, which is the contract's meaning of it.
func (c *Client) Status(ctx context.Context, serverID, instanceID string) (purchase.Status, error) {
	if serverID == "" {
		return purchase.Status{}, fmt.Errorf("agentclient: status %s: no server is known for it", instanceID)
	}
	wire := agentv1.StatusRequest{Caller: c.caller, Instance: instanceID}
	if err := wire.Validate(); err != nil {
		return purchase.Status{}, fmt.Errorf("agentclient: status: %w", err)
	}
	reply, err := natsx.Request[agentv1.StatusRequest, agentv1.StatusReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdStatus), wire)
	if err != nil {
		if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
			return purchase.Status{Observed: instance.ObservedUnknown}, nil
		}
		return purchase.Status{}, fmt.Errorf("agentclient: status %s on %s: %w", instanceID, serverID, err)
	}
	return purchase.Status{
		Observed:   observed(reply.Observed),
		Reason:     reply.Reason,
		AdminURL:   reply.AdminURL,
		ObservedAt: reply.ObservedAt,

		PublicUpstream: reply.PublicUpstream,
	}, nil
}

// observed maps the wire word onto creator's. The words are the same by
// design; anything else is unknown rather than a guess.
func observed(o agentv1.Observed) instance.Observed {
	switch o {
	case agentv1.ObservedProvisioning:
		return instance.ObservedProvisioning
	case agentv1.ObservedRunning:
		return instance.ObservedRunning
	case agentv1.ObservedStopped:
		return instance.ObservedStopped
	case agentv1.ObservedFailed:
		return instance.ObservedFailed
	case agentv1.ObservedGone:
		return instance.ObservedGone
	default:
		return instance.ObservedUnknown
	}
}

// Upgrade asks a server to move an instance to another image. The key is the
// rollout item's ("up:<item>"): sending the same key again is how a crash
// between claiming an item and sending is repaired, and the agent answers it
// with Duplicate. The reply only says the upgrade was recorded; the result
// arrives in the heartbeat.
func (c *Client) Upgrade(ctx context.Context, serverID, key, instanceID, artifactRef, version string, memoryMB int64) error {
	if serverID == "" {
		return fmt.Errorf("agentclient: upgrade %s: no server is known for it", instanceID)
	}
	wire := agentv1.UpgradeRequest{Caller: c.caller, Key: key, Instance: instanceID,
		ArtifactRef: artifactRef, Version: version, MemoryMB: memoryMB}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: upgrade: %w", err)
	}
	_, err := natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdUpgrade), wire)
	if err != nil {
		return fmt.Errorf("agentclient: upgrade %s on %s: %w", instanceID, serverID, err)
	}
	return nil
}

// UpgradeSettings asks a server to run an instance under other settings
// (PRODUCT_SETTINGS: today the Telegram bot token) from the image that
// already runs. The key is the change's ("ts:<id>"). The reply only says the
// change was recorded; the result arrives in the heartbeat. settings is a
// secret: it is sent and not kept, and no error returned carries it.
func (c *Client) UpgradeSettings(ctx context.Context, serverID, key, instanceID, artifactRef, version string, settings json.RawMessage) (agentv1.UpgradeReply, error) {
	if serverID == "" {
		return agentv1.UpgradeReply{}, fmt.Errorf("agentclient: settings change %s: no server is known for it", instanceID)
	}
	wire := agentv1.UpgradeRequest{Caller: c.caller, Key: key, Instance: instanceID,
		ArtifactRef: artifactRef, Version: version, Settings: settings}
	if err := wire.Validate(); err != nil {
		return agentv1.UpgradeReply{}, fmt.Errorf("agentclient: settings change: not a valid request")
	}
	reply, err := natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdUpgrade), wire)
	if err != nil {
		return agentv1.UpgradeReply{}, fmt.Errorf("agentclient: settings change %s on %s: %w", instanceID, serverID, err)
	}
	return reply, nil
}

// Job asks a server to run a product's schema migration from the release's
// image (agent/v1 JobMigrate). The key is creator's, per (release, server,
// attempt); the result arrives in the heartbeat.
func (c *Client) Job(ctx context.Context, serverID, key, product, version, artifactRef string) error {
	if serverID == "" {
		return fmt.Errorf("agentclient: job %s: no server is given", key)
	}
	wire := agentv1.JobRequest{Caller: c.caller, Key: key, Kind: agentv1.JobMigrate,
		Product: product, Version: version, ArtifactRef: artifactRef}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: job: %w", err)
	}
	_, err := natsx.Request[agentv1.JobRequest, agentv1.JobReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdJob), wire)
	if err != nil {
		return fmt.Errorf("agentclient: job %s on %s: %w", key, serverID, err)
	}
	return nil
}

// UpgradeStatus asks a server for an instance's latest upgrade. nil means the
// agent has none for it. A server that does not answer is an error.
func (c *Client) UpgradeStatus(ctx context.Context, serverID, instanceID string) (*agentv1.UpgradeStatus, error) {
	if serverID == "" {
		return nil, fmt.Errorf("agentclient: upgrade status %s: no server is known for it", instanceID)
	}
	wire := agentv1.StatusRequest{Caller: c.caller, Instance: instanceID}
	if err := wire.Validate(); err != nil {
		return nil, fmt.Errorf("agentclient: upgrade status: %w", err)
	}
	reply, err := natsx.Request[agentv1.StatusRequest, agentv1.StatusReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdStatus), wire)
	if err != nil {
		if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("agentclient: upgrade status %s on %s: %w", instanceID, serverID, err)
	}
	return reply.Upgrade, nil
}

// ReconfigureEgress changes how an instance reaches the outside. publicURL is
// its present public address, which the change leaves as it is.
func (c *Client) ReconfigureEgress(ctx context.Context, key, serverID, instanceID, publicURL string, e agentv1.Egress) error {
	wire := agentv1.ReconfigureRequest{Caller: c.caller, Key: key, Instance: instanceID, PublicURL: publicURL, Egress: &e}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: egress: %w", err)
	}
	_, err := natsx.Request[agentv1.ReconfigureRequest, agentv1.ReconfigureReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdReconfigure), wire)
	if err != nil {
		return fmt.Errorf("agentclient: egress of %s on %s: %w", instanceID, serverID, err)
	}
	return nil
}
