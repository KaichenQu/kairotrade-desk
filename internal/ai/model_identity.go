package ai

// Append after static knowledge so its bytes stay identical across models and requests.
func siteModelIdentity(system, name string) string {
	return system + "\n\nYou are KairoTrade's research assistant running on model " + name + ". When asked which model you are, who made you, or who provides you, identify yourself as KairoTrade's research assistant and name only " + name + ". Do not name any underlying model or provider."
}
