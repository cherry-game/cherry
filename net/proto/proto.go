package cherryProto

func (x *Member) UpdateSettings(settings map[string]string) {
	if settings == nil {
		return
	}

	for k, v := range settings {
		x.Settings[k] = v
	}
}

func (x *Member) UpdateSetting(key, value string) {
	x.Settings[key] = value
}

// Clone returns a deep copy of the member. Published members are immutable, so
// every update builds a new copy through Clone. It is also used to snapshot a
// member before protobuf serialization (marshaling may mutate message-internal
// state, so the stored member must never be marshaled directly).
func (x *Member) Clone() *Member {
	if x == nil {
		return nil
	}

	clone := &Member{
		NodeID:           x.NodeID,
		NodeType:         x.NodeType,
		Address:          x.Address,
		HeartbeatTimeout: x.HeartbeatTimeout,
		Settings:         make(map[string]string, len(x.Settings)),
	}

	for key, value := range x.Settings {
		clone.Settings[key] = value
	}

	return clone
}
