package agent

import (
	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// networkOf is the network a container with these labels joins: an instance
// with an egress mark has no route out of its own.
func (a *Agent) networkOf(labels map[string]string) string {
	if labels[LabelEgress] != "" {
		return a.cfg.RestrictedNetwork
	}
	return a.cfg.Network
}

// setEgressEnv puts the two proxy addresses in env, or removes them when the
// instance connects directly.
func setEgressEnv(env map[string]string, e *agentv1.Egress) {
	delete(env, productv1.EnvOutgoingURL)
	delete(env, productv1.EnvTelegramProxyURL)
	if e.Mark() != "" {
		env[productv1.EnvOutgoingURL] = e.ProxyURL
		env[productv1.EnvTelegramProxyURL] = e.TelegramProxyURL
	}
}

// withEgress returns env and labels changed to egress e; nil keeps both.
func withEgress(env []string, labels map[string]string, e *agentv1.Egress) ([]string, map[string]string) {
	if e == nil {
		return env, labels
	}
	merged := envMap(env)
	setEgressEnv(merged, e)
	out := make(map[string]string, len(labels)+1)
	for k, v := range labels {
		out[k] = v
	}
	delete(out, LabelEgress)
	if mark := e.Mark(); mark != "" {
		out[LabelEgress] = mark
	}
	return sortedEnv(merged), out
}
