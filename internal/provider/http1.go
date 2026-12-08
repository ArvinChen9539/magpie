package provider

func (p Provider) copilotHTTP1() bool {
	return p.ID == "copilot" && p.Account != nil && p.Account.Agent == "copilot"
}

// TakesHTTP1 is whether the provider may select HTTP/1.1 at its own
// endpoint: a provider the user added, Remote magpie or built-in Copilot.
// Certificate verification still applies.
func (p Provider) TakesHTTP1() bool {
	return p.copilotHTTP1() || p.Account == nil && (p.Preset == "" || p.IsRemoteMagpie()) && !p.IsVertex() && hasEndpoint(p) && !subscriptionID(p.ID)
}
