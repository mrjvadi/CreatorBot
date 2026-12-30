package daemon

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func mcpTransports() (mcp.Transport, mcp.Transport) {
	a, b := mcp.NewInMemoryTransports()
	return a, b
}

func newMCPClient() *mcp.Client {
	return mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil)
}

func callParams(name string, args map[string]any) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: name, Arguments: args}
}

func resultText(r *mcp.CallToolResult) string {
	if len(r.Content) == 0 {
		return ""
	}
	return r.Content[0].(*mcp.TextContent).Text
}
