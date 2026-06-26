package graph

// AllowedWriteChats is the set of chat IDs the CLI may write to.
// Hand-edited — do not derive from user input.
var AllowedWriteChats = map[string]bool{}

// IsWriteAllowed reports whether the CLI is permitted to send messages to chatID.
func IsWriteAllowed(chatID string) bool { return AllowedWriteChats[chatID] }
