package cherryActor

const (
	Name = "actor_component"
)

const (
	LocalName  = "local"
	RemoteName = "remote"
)

// GetMailboxName returns the mailbox name used for local or remote delivery.
func GetMailboxName(isRemote bool) string {
	if isRemote {
		return RemoteName
	}

	return LocalName
}
