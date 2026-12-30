package agentv1

import "fmt"

// CmdRestart stops and starts an instance's own container: same image, same
// environment, same data. Additive: an agent that predates it does not answer.
const CmdRestart = "restart"

// RestartRequest asks for one instance to be restarted.
type RestartRequest struct {
	Caller Caller `json:"caller"`
	// Key makes a re-send harmless while the restart is running.
	Key      string `json:"key"`
	Instance string `json:"instance"`
}

// Validate checks the request.
func (r RestartRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("agentv1: key is required")
	case r.Instance == "":
		return fmt.Errorf("agentv1: instance is required")
	}
	return nil
}

// RestartReply says the restart was accepted.
type RestartReply struct {
	Instance string   `json:"instance"`
	Observed Observed `json:"observed"`
}
