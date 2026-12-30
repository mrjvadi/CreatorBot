package agentclient

import (
	"context"
	"fmt"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Restart asks a server to stop and start one instance's container.
func (c *Client) Restart(ctx context.Context, key, serverID, instanceID string) error {
	wire := agentv1.RestartRequest{Caller: c.caller, Key: key, Instance: instanceID}
	if err := wire.Validate(); err != nil {
		return fmt.Errorf("agentclient: restart: %w", err)
	}
	_, err := natsx.Request[agentv1.RestartRequest, agentv1.RestartReply](
		ctx, c.conn, agentv1.Subject(serverID, agentv1.CmdRestart), wire)
	if err != nil {
		return fmt.Errorf("agentclient: restart %s on %s: %w", instanceID, serverID, err)
	}
	return nil
}
